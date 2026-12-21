package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/payload"
)

const (
	configurationMarker   = "# Created by daim setup.\n"
	configurationLockName = ".daim-config.lock"
)

type initialConfiguration struct {
	Data        string
	Sources     []selectedCheckout
	Destination configurationDestination
}

type selectedCheckout struct {
	Source     config.Source
	Repository string
	Explicit   bool
}

type configurationPlan struct {
	Path          string
	Status        string
	Create        *initialConfiguration
	Err           error
	Published     bool
	Notes         []string
	Skipped       []config.Source
	CachedBundles []config.Source
	// Unconfigured means configuration is absent and the distribution has no
	// default sources, so setup explains how to configure a personal bundle.
	Unconfigured  bool
	SearchSummary string
	discovery     *discovery
	baseWarnings  []string
}

// These declarations omit runtime paths and zero-value configuration fields.
type initialSource struct {
	Name     string   `yaml:"name"`
	Audience string   `yaml:"audience"`
	Role     string   `yaml:"role"`
	Checkout string   `yaml:"checkout,omitempty"`
	Repo     string   `yaml:"repo,omitempty"`
	Content  string   `yaml:"content,omitempty"`
	Subpath  string   `yaml:"subpath,omitempty"`
	Include  []string `yaml:"include,omitempty"`
	Exclude  []string `yaml:"exclude,omitempty"`
}

type initialConfig struct {
	Checkouts map[string]string `yaml:"checkouts,omitempty"`
	Sources   []initialSource   `yaml:"sources"`
}

var errConfigurationOverlap = errors.New("recall configuration overlaps setup-managed paths")
var errDefaultSourceUnavailable = errors.New("one or more default recall sources could not be acquired or read")
var errAmbiguousCheckouts = errors.New("ambiguous checkouts")

// checkoutSelectionErrors joins messages without adding line breaks and retains
// their causes for errors.Is and errors.As.
type checkoutSelectionErrors []error

func (errs checkoutSelectionErrors) Error() string {
	messages := make([]string, len(errs))
	for i, err := range errs {
		messages[i] = err.Error()
	}
	return strings.Join(messages, "; ")
}

func (errs checkoutSelectionErrors) Unwrap() []error { return errs }

// Destination checks gate activation only on overlap. Publication reports other
// destination errors after activation commits.
func (p *Plan) checkConfigurationOverlap() error {
	if p.configuration.Create != nil {
		if err := p.checkConfigurationLocation(p.configuration.Path); errors.Is(err, errConfigurationOverlap) {
			return err
		}
	}
	return nil
}

func (p *Plan) checkConfigurationLocation(path string) error {
	name := filepath.Base(path)
	if strings.EqualFold(name, configurationLockName) || configurationTemporaryName(strings.ToLower(name)) {
		return fmt.Errorf("recall configuration filename %q is reserved for setup", name)
	}
	parent, err := resolvedConfigurationParent(path)
	if err != nil {
		return err
	}
	resolved := filepath.Join(parent, filepath.Base(path))
	locations := []string{path, resolved}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		locations = append(locations, target)
	}
	state, err := resolvedLocation(p.paths.state)
	if err != nil {
		return err
	}
	sourceRoot, sourceDescription := "", ""
	checkout := p.opts.Checkout
	if p.source.Kind == "checkout" {
		checkout = p.source.Root
	}
	if checkout != "" {
		sourceRoot = filepath.Join(checkout, "skills")
		sourceDescription = "development checkout skill directory"
	} else if prefix := p.configurationPackagePrefix(); prefix != "" {
		sourceRoot = filepath.Join(prefix, filepath.Dir(payload.ManifestPath))
		sourceDescription = "package payload"
	}
	if sourceRoot != "" {
		sourceRoot, err = resolvedLocation(sourceRoot)
		if err != nil {
			return err
		}
	}
	for _, location := range locations {
		if sourceRoot != "" && (insideLocation(location, sourceRoot) || insideLocation(sourceRoot, location)) {
			return fmt.Errorf("%w: recall configuration must be outside the %s: %s", errConfigurationOverlap, sourceDescription, path)
		}
		if insideLocation(location, state) || insideLocation(state, location) {
			return fmt.Errorf("%w: recall configuration must be outside setup state: %s", errConfigurationOverlap, path)
		}
		for _, root := range []string{agentRoot(p.paths.home, "codex"), agentRoot(p.paths.home, "claude"), filepath.Join(p.paths.home, ".codex", "skills")} {
			roots := []string{root}
			if resolved, err := resolvedLocation(root); err == nil {
				roots = append(roots, resolved)
			}
			for _, root := range roots {
				if insideLocation(location, root) || insideLocation(root, location) {
					return fmt.Errorf("%w: recall configuration must be outside agent skill directories: %s", errConfigurationOverlap, path)
				}
			}
		}
	}
	return nil
}

func (p *Plan) configurationPackagePrefix() string {
	if p.source.Kind == "package" {
		return p.source.Root
	}
	if p.opts.Prefix != "" {
		return p.opts.Prefix
	}
	if p.opts.Checkout == "" {
		// Configuration-only setup can recognize the running Homebrew layout
		// without verifying a payload or requiring activation's PATH check.
		prefix, _ := inferPackage(p.opts.Executable)
		return prefix
	}
	return ""
}

func configurationTemporaryName(name string) bool {
	number, ok := strings.CutPrefix(name, ".daim-config-")
	if !ok {
		return false
	}
	number, ok = strings.CutSuffix(number, ".tmp")
	return ok && number != "" && strings.Trim(number, "0123456789") == ""
}

func (p *Plan) planConfiguration() error {
	path := p.configuration.Path
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			target, statErr := os.Stat(path)
			if statErr == nil && target.Mode().IsRegular() {
				var existing *config.Config
				existing, err = config.Load(path)
				if err == nil {
					p.configuration.CachedBundles = cachedSharedBundles(existing.Sources)
				}
			} else {
				err = fmt.Errorf("not a readable regular configuration file: %v", statErr)
			}
		} else {
			err = fmt.Errorf("not a regular configuration file")
		}
		if err != nil {
			p.Warnings = append(p.Warnings, fmt.Sprintf("preserve existing recall configuration %s: %v; repair it manually", path, err))
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot inspect recall configuration %s: %w; preserve it and repair access", path, err)
	}
	if err := p.checkConfigurationLocation(path); err != nil {
		return err
	}
	if len(p.opts.Profile.Defaults) == 0 {
		// Without organization defaults there is nothing to discover, ask
		// about, or acquire.
		p.configuration.Status = "absent; this distribution has no default sources"
		p.configuration.Unconfigured = true
		return nil
	}
	p.configuration.Status = "absent; no usable local default sources"
	d := discoverCheckouts(p.opts)
	p.configuration.discovery = d
	p.configuration.baseWarnings = slices.Clone(p.Warnings)
	data, selected, err := p.selectInitialSources(d)
	if err != nil || len(selected) == 0 {
		return err
	}
	destination, err := inspectConfigurationDestination(path)
	if err != nil {
		return err
	}
	p.configuration.Create = &initialConfiguration{Data: data, Sources: selected, Destination: destination}
	return nil
}

func (p *Plan) selectInitialSources(d *discovery) (string, []selectedCheckout, error) {
	p.configuration.SearchSummary = d.searchedLocations()
	if d.incomplete {
		p.configuration.SearchSummary += "; " + strings.Join(d.notes, "; ")
	}
	p.Warnings = append(slices.Clone(p.configuration.baseWarnings), d.notes...)
	var selected []selectedCheckout
	var selectionNotes []string
	var selectionErrors checkoutSelectionErrors
	cached := false
	for _, approved := range p.opts.Profile.Defaults {
		sc, alias := approved.Source, approved.CheckoutBinding
		choice, err := d.selectSource(approved, p.opts.Bindings[alias])
		if err != nil {
			selectionErrors = append(selectionErrors, err)
			continue
		}
		if choice.note != "" {
			selectionNotes = append(selectionNotes, choice.note)
		}
		repository := sc.Repo
		if choice.root != "" {
			sc = localSource(sc, alias, choice.root)
		} else {
			cached = true
		}
		selected = append(selected, selectedCheckout{Source: sc, Repository: repository, Explicit: p.opts.Bindings[alias] != ""})
	}
	if len(selectionErrors) != 0 {
		return "", nil, selectionErrors
	}
	p.Warnings = append(p.Warnings, selectionNotes...)
	if len(selected) == 0 {
		return "", nil, nil
	}
	data, selected, err := initialConfigurationData(selected)
	if err != nil {
		return "", nil, err
	}
	p.configuration.Status = "create"
	if cached {
		p.configuration.Status = "acquire missing defaults before creation"
	}
	return data, selected, nil
}

// applyConfiguration publishes independently after activation has committed.
// Configuration-only setup uses this lock without creating activation state.
func (p *Plan) applyConfiguration(ctx context.Context, progress io.Writer) error {
	c := &p.configuration
	if c.Err != nil {
		return c.Err
	}
	if c.Create == nil {
		return nil
	}
	if err := p.validateConfigurationDestination(); err != nil {
		return err
	}
	if err := p.interrupt("before-config-directory-create"); err != nil {
		return err
	}
	dir, err := c.Create.Destination.open()
	if err != nil {
		return err
	}
	defer dir.Close()
	parent, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	lock, err := lockConfiguration(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := p.cleanConfigurationTemporaries(dir); err != nil {
		return err
	}
	if preserved, err := p.preserveConcurrentConfiguration(dir); preserved || err != nil {
		return err
	}
	var usable []selectedCheckout
	for _, sc := range c.Create.Sources {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("recall configuration interrupted: %w", err)
		}
		if sc.Source.IsRepositoryFiles() {
			if p.acquireConfigurationSource(ctx, progress, sc.Source) {
				usable = append(usable, sc)
			} else {
				c.Skipped = append(c.Skipped, sc.Source)
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("recall configuration interrupted: %w", err)
			}
			continue
		}
		usable = append(usable, sc)
	}
	if preserved, err := p.preserveConcurrentConfiguration(dir); preserved || err != nil {
		return err
	}
	// Acquisition may take several seconds. Revalidate the frozen local
	// selections afterward, immediately before preparing publication.
	for _, sc := range usable {
		if sc.Source.IsRepositoryFiles() {
			continue
		}
		note, err := validateSelectedCheckout(sc.Source, sc.Repository, sc.Explicit)
		if err != nil {
			return err
		}
		if note != "" && !slices.Contains(p.Warnings, note) {
			c.Notes = append(c.Notes, note)
		}
	}
	if len(usable) == 0 {
		c.Create = nil
		c.Status = "absent; no usable default sources"
		c.Notes = append(c.Notes, "No usable recall sources; configuration remains absent. Repair access and run daim setup again.")
		return errDefaultSourceUnavailable
	}
	c.Create.Data, c.Create.Sources, err = initialConfigurationData(usable)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("recall configuration interrupted: %w", err)
	}
	if err := p.publishConfiguration(dir, parent); err != nil {
		if c.Published && len(c.Skipped) != 0 {
			return errors.Join(errDefaultSourceUnavailable, err)
		}
		return err
	}
	if c.Published && len(c.Skipped) != 0 {
		return errDefaultSourceUnavailable
	}
	return nil
}

func (p *Plan) publishConfiguration(dir *os.Root, parent *os.File) (failure error) {
	c := &p.configuration
	file, err := createConfigurationTemporary(dir)
	if err != nil {
		return err
	}
	defer func() {
		var crash simulatedCrash
		if !errors.As(failure, &crash) {
			dir.Remove(filepath.Base(file.Name()))
		}
	}()
	if _, err := file.WriteString(c.Create.Data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := p.interrupt("before-config-publish"); err != nil {
		return err
	}
	if preserved, err := p.preserveConcurrentConfiguration(dir); preserved || err != nil {
		return err
	}
	if err := renameExclusiveIn(parent, filepath.Base(file.Name()), filepath.Base(c.Path)); err != nil {
		return fmt.Errorf("configuration appeared or could not be created at %s; existing content preserved: %w", c.Path, err)
	}
	c.Published = true
	var created []config.Source
	for _, selected := range c.Create.Sources {
		created = append(created, selected.Source)
	}
	c.CachedBundles = cachedSharedBundles(created)
	if err := p.interrupt("after-config-publish"); err != nil {
		return err
	}
	if p.hooks.syncDirectory != nil {
		if err := p.hooks.syncDirectory(filepath.Clean(parent.Name())); err != nil {
			return err
		}
	}
	return parent.Sync()
}

func (p *Plan) preserveConcurrentConfiguration(dir *os.Root) (bool, error) {
	if _, err := dir.Lstat(filepath.Base(p.configuration.Path)); err == nil {
		p.configuration.Notes = append(p.configuration.Notes, "preserve concurrently created recall configuration "+p.configuration.Path)
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return false, nil
}

// Cleanup requires both a numeric temporary name and setup's content marker.
// Regular-file and identity checks preserve links and replacement objects.
func (p *Plan) cleanConfigurationTemporaries(parent *os.Root) error {
	dir, err := parent.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !configurationTemporaryName(entry.Name()) {
			continue
		}
		if err := p.interrupt("before-config-temp-info"); err != nil {
			return err
		}
		info, err := parent.Lstat(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			continue
		}
		name := entry.Name()
		if err := p.interrupt("before-config-temp-open"); err != nil {
			return err
		}
		file, err := openConfigTemporary(parent, name)
		if err != nil {
			continue
		}
		opened, statErr := file.Stat()
		// Go may wait for FIFO data despite a nonblocking open. Validate the
		// opened object before reading anything from it.
		if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
			file.Close()
			continue
		}
		if err := p.interrupt("before-config-temp-read"); err != nil {
			file.Close()
			return err
		}
		marker := make([]byte, len(configurationMarker))
		_, readErr := io.ReadFull(file, marker)
		file.Close()
		if readErr != nil || string(marker) != configurationMarker {
			continue
		}
		current, err := parent.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) {
			continue
		}
		if err := parent.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
