package setup

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/payload"
)

type Options struct {
	Home        string
	Prefix      string
	Checkout    string
	Executable  string
	WorkingDir  string
	ConfigPath  string
	SearchRoots []string
	Bindings    map[string]string
	Identity    payload.Identity
	Remove      bool
	Migrate     bool
	// Profile supplies the organization's default and suggested sources. The
	// command passes the profile built into the binary.
	Profile distribution.Setup
}

type action struct {
	kind     string
	link     Link
	path     string
	backup   string
	expected *identity
}

// Plan is a read-only preview. Apply rebuilds activation under its lock and
// validates the selected recall checkouts before publishing configuration.
type Plan struct {
	Problems          []string
	Warnings          []string
	Inactive          bool
	opts              Options
	paths             paths
	before            *Record
	pending           *journal
	finished          *journal
	progress          journal
	after             Record
	actions           []action
	resolved          string
	pathBin           string
	source            activationSource
	agents            []string
	inferred          bool
	projectRoots      map[string][]string
	hooks             setupHooks
	changed           bool
	uncertain         bool
	configuration     configurationPlan
	activationApplied bool
}

type setupHooks struct {
	checkpoint    func(string) error
	syncDirectory func(string) error
	beforeVerify  func()
	acquire       acquireFunc
}

func normalized(names []string) []string {
	result := append([]string{}, names...)
	slices.Sort(result)
	return slices.Compact(result)
}

// Preview reads package and user state without creating directories, locks,
// backups, or records. Removal does not read the package or recall config.
func Preview(opts Options) (*Plan, error) {
	p, err := preview(opts, "")
	if err != nil {
		return nil, err
	}
	if !opts.Remove && p.pending == nil && p.finished == nil {
		if err := p.planConfiguration(); err != nil {
			if errors.Is(err, errConfigurationOverlap) {
				return nil, err
			}
			p.configuration.Err = err
			p.configuration.Status = "blocked"
			p.Warnings = append(p.Warnings, "recall configuration: "+err.Error())
		}
	} else if !opts.Remove {
		p.Warnings = append(p.Warnings, "recall configuration initialization waits until activation recovery completes; run setup again afterward")
	}
	return p, nil
}

func preview(opts Options, id string) (*Plan, error) {
	return previewWithHooks(opts, id, setupHooks{})
}

func previewWithHooks(opts Options, id string, hooks setupHooks) (*Plan, error) {
	if err := validateOptions(opts); err != nil {
		return nil, err
	}
	p := &Plan{opts: opts, paths: userPaths(opts.Home), hooks: hooks}
	p.configuration = configurationPlan{Path: opts.ConfigPath, Status: "unchanged"}
	if p.configuration.Path == "" {
		p.configuration.Path = filepath.Join(opts.Home, strings.TrimPrefix(config.DefaultPath, "~/"))
	}
	if err := directoryWithoutSymlinks(p.paths.backups, opts.Home); err != nil {
		return nil, err
	}
	var err error
	p.before, err = p.paths.readRecord()
	if err != nil {
		return nil, err
	}
	p.pending, err = p.paths.readJournal()
	if err != nil {
		return nil, err
	}
	if p.pending != nil && p.pending.Ready && reflect.DeepEqual(p.before, p.pending.After) {
		p.finished, p.pending = p.pending, nil
		p.Warnings = append(p.Warnings, "clean up committed operation "+p.finished.ID)
	}
	if p.pending != nil {
		if !reflect.DeepEqual(p.before, p.pending.Before) {
			return nil, manualRecovery(p.paths, "ownership record changed outside the unfinished operation")
		}
		selected := p.pending.Selection
		if opts.Remove && !selected.Remove {
			p.progress = journal{SchemaVersion: journalSchema, SetupRevision: revision, ID: p.pending.ID,
				Selection: selection{Remove: true}, Before: p.before, CancelledActivation: cloneJournal(p.pending)}
		} else {
			if opts.Remove != selected.Remove {
				return nil, fmt.Errorf("unfinished removal in %s; resume with %s", p.paths.pending, recoveryCommand(p.pending))
			}
			p.agents, p.source, p.inferred = slices.Clone(selected.Agents), selected.Source, selected.Inferred
			if !opts.Remove && (opts.Prefix != "" || opts.Checkout != "") {
				explicit, err := selectedSource(opts)
				if err != nil {
					return nil, fmt.Errorf("cannot resolve requested recovery source: %w; cancel with daim setup --remove", err)
				}
				if explicit != p.source {
					return nil, fmt.Errorf("unfinished setup in %s: resume source=%+v before switching sources", p.paths.pending, p.source)
				}
			}
			p.progress = *cloneJournal(p.pending)
			p.progress.SchemaVersion = journalSchema
		}
		if p.progress.CancelledActivation != nil {
			p.Warnings = append(p.Warnings, "cancel pending activation; preserve backups and remove proven owned links")
		} else {
			p.Warnings = append(p.Warnings, "resume unfinished operation "+p.pending.ID)
		}
	} else {
		if opts.Remove {
			if p.before == nil {
				p.Inactive = true
				p.Warnings = append(p.Warnings, "nothing to remove; no ownership record or pending operation")
				return p, nil
			}
			if p.before != nil {
				for _, link := range p.before.Links {
					p.agents = append(p.agents, link.Agent)
				}
				p.agents = normalized(p.agents)
			}
		} else {
			p.agents, p.Warnings = discoverAgents(opts.Home)
			if len(p.agents) == 0 && !hasRetiredLinks(p.before) {
				p.Inactive = true
				return p, nil
			}
			if len(p.agents) != 0 || hasRetiredLinks(p.before) {
				p.inferred = opts.Prefix == "" && opts.Checkout == ""
				p.source, err = selectedSource(opts)
				if err != nil {
					return nil, err
				}
			}
		}
		if id == "" {
			id, err = newOperationID()
			if err != nil {
				return nil, err
			}
		}
		selected := selection{Agents: p.agents, Remove: opts.Remove, Source: p.source, Inferred: p.inferred}
		p.progress = journal{SchemaVersion: journalSchema, SetupRevision: revision, ID: id, Selection: selected, Before: p.before}
	}
	if err := p.checkStorage(); err != nil {
		return nil, err
	}
	if !opts.Remove {
		resolved, err := filepath.EvalSymlinks(opts.Executable)
		if err != nil {
			return nil, fmt.Errorf("resolve running executable: %w", err)
		}
		opts.Executable, p.opts.Executable = resolved, resolved
	}
	if p.inferred {
		prefix, err := inferPackage(opts.Executable)
		if err != nil {
			return nil, p.activationError(err)
		}
		if prefix != p.source.Root {
			return nil, p.activationError(fmt.Errorf("inferred prefix changed from journaled source %s", p.source.Root))
		}
	}
	owned := map[string]Link{}
	if p.before != nil {
		for _, link := range p.before.Links {
			owned[link.Destination] = link
		}
	}
	if err := p.recoverOwnership(owned); err != nil {
		return nil, err
	}
	if p.progress.CancelledActivation != nil {
		if err := p.checkCancellation(owned); err != nil {
			return nil, err
		}
		for _, link := range owned {
			p.agents = append(p.agents, link.Agent)
		}
		p.agents = normalized(p.agents)
		p.progress.Selection.Agents = p.agents
	}
	p.after = Record{SchemaVersion: revision, SetupRevision: revision,
		LastSetupVersion: opts.Identity.Version, LastSetupCommit: opts.Identity.Commit, Links: []Link{}}
	for _, link := range owned {
		p.after.Links = append(p.after.Links, link)
	}
	slices.SortFunc(p.after.Links, func(a, b Link) int { return strings.Compare(a.Destination, b.Destination) })
	if opts.Remove {
		p.planRemoval(owned, nil)
	} else if p.source.valid() {
		if _, err := os.Stat(p.source.Root); err != nil {
			return nil, p.activationError(fmt.Errorf("activation source %s is unavailable: %w", p.source.Root, err))
		}
		var available []string
		if p.source.Kind == "package" {
			if p.hooks.beforeVerify != nil {
				p.hooks.beforeVerify()
			}
			pkg, err := payload.Verify(p.source.Root, opts.Executable, opts.Identity)
			if err != nil {
				return nil, p.activationError(err)
			}
			if p.inferred && !equivalentDirs(pkg.ResolvedPrefix, filepath.Dir(filepath.Dir(opts.Executable))) {
				return nil, p.activationError(fmt.Errorf("verified package no longer resolves to the running executable's keg; run setup again"))
			}
			p.resolved, available = pkg.ResolvedPrefix, pkg.Manifest.Skills
		} else {
			available, err = validateCheckout(p.source.Root)
			if err != nil {
				return nil, p.activationError(err)
			}
			p.resolved = p.source.Root
		}
		skills := slices.Clone(available)
		if p.pending != nil {
			skills = p.pending.Skills
		}
		for _, skill := range skills {
			if !slices.Contains(available, skill) {
				return nil, p.activationError(fmt.Errorf("unsupported skill %q in the selected source", skill))
			}
		}
		p.progress.Skills = skills
		if err := p.planActivation(skills, owned); err != nil {
			return nil, err
		}
		p.planRemoval(owned, skills)
	}
	p.checkPATH()
	slices.SortFunc(p.after.Links, func(a, b Link) int { return strings.Compare(a.Destination, b.Destination) })
	for _, item := range p.actions {
		if item.kind == "link" {
			p.progress.Creates = appendUniqueLink(p.progress.Creates, item.link)
		}
	}
	return p, nil
}

func validateOptions(opts Options) error {
	if !filepath.IsAbs(opts.Home) || filepath.Clean(opts.Home) != opts.Home {
		return fmt.Errorf("setup requires an absolute, clean home directory")
	}
	if opts.Identity.Version == "" || opts.Identity.Commit == "" {
		return fmt.Errorf("running binary build metadata is required")
	}
	if opts.Prefix != "" && opts.Checkout != "" {
		return fmt.Errorf("--package and --checkout cannot be combined")
	}
	if opts.ConfigPath != "" && !filepath.IsAbs(opts.ConfigPath) {
		return fmt.Errorf("configuration path must be absolute")
	}
	checkoutNames := opts.Profile.CheckoutNames()
	for name := range opts.Bindings {
		if len(checkoutNames) == 0 {
			return fmt.Errorf("unknown checkout binding %q; this distribution has no default sources to bind", name)
		}
		if !slices.Contains(checkoutNames, name) {
			return fmt.Errorf("unknown checkout binding %q; use %s", name, strings.Join(checkoutNames, " or "))
		}
		if !filepath.IsAbs(opts.Bindings[name]) {
			return fmt.Errorf("checkout binding %q must be absolute", name)
		}
	}
	for _, root := range opts.SearchRoots {
		if !filepath.IsAbs(root) {
			return fmt.Errorf("checkout search root must be absolute")
		}
	}
	if opts.Remove && (len(opts.SearchRoots) != 0 || len(opts.Bindings) != 0) {
		return fmt.Errorf("--search-root and --bind-checkout apply to activation, not --remove")
	}
	if opts.Remove && (opts.Prefix != "" || opts.Checkout != "" || opts.Migrate) {
		return fmt.Errorf("--package, --checkout, and --migrate apply to activation, not --remove")
	}
	return nil
}

func hasRetiredLinks(record *Record) bool {
	supported := payload.SupportedSkills()
	if record != nil {
		for _, link := range record.Links {
			if !slices.Contains(supported, link.Skill) {
				return true
			}
		}
	}
	return false
}

func (p *Plan) recoverOwnership(owned map[string]Link) error {
	evidence := p.evidence()
	for i, move := range evidence.Backups {
		source, err := snapshot(move.Source)
		if err != nil {
			return err
		}
		target, err := snapshot(move.Destination)
		if err != nil {
			return err
		}
		if slices.Contains(p.progress.CancelledMoves, move.Destination) {
			if target != nil {
				return manualRecovery(p.paths, "cancelled backup destination became occupied: "+move.Destination)
			}
			continue
		}
		if reflect.DeepEqual(target, &move.Original) && !reflect.DeepEqual(source, &move.Original) {
			evidence.Backups[i].Done = true
			p.Warnings = append(p.Warnings, "recovered completed backup "+move.Destination)
			continue
		}
		if target == nil && reflect.DeepEqual(source, &move.Original) {
			if p.progress.CancelledActivation != nil {
				p.progress.CancelledMoves = append(p.progress.CancelledMoves, move.Destination)
			}
			continue
		}
		return manualRecovery(p.paths, fmt.Sprintf("cannot reconcile backup %s -> %s; preserve both paths", move.Source, move.Destination))
	}
	for _, item := range evidence.Created {
		got, err := snapshot(item.Link.Destination)
		if err != nil {
			return err
		}
		if reflect.DeepEqual(got, &item.Identity) {
			owned[item.Link.Destination] = item.Link
		} else if p.opts.Remove && got != nil {
			p.Warnings = append(p.Warnings, "preserve changed uncommitted destination "+item.Link.Destination)
		}
	}
	return nil
}

func (p *Plan) planActivation(skills []string, owned map[string]Link) error {
	for _, agent := range p.agents {
		for _, skill := range skills {
			link := Link{Agent: agent, Skill: skill, Destination: filepath.Join(agentRoot(p.opts.Home, agent), skill),
				Target: p.source.target(skill), Source: p.source}
			got, err := snapshot(link.Destination)
			if err != nil {
				return err
			}
			old, recorded := owned[link.Destination]
			matches := got != nil && os.FileMode(got.Mode)&os.ModeSymlink != 0
			if matches && recorded && got.Target == old.Target && got.Target == link.Target && old.Source == link.Source {
				p.actions = append(p.actions, action{kind: "keep", link: link, path: link.Destination, expected: got})
			} else {
				if got != nil {
					if recorded && matches && got.Target == old.Target {
						// Changing an activation source is an explicit migration too.
						p.Warnings = append(p.Warnings, "activation source changes for "+link.Destination)
					}
					p.addBackup(link.Destination, got)
				}
				p.actions = append(p.actions, action{kind: "link", link: link, path: link.Destination})
			}
			p.setLink(link)
			if agent == "codex" {
				legacyRoot := filepath.Join(p.opts.Home, ".codex", "skills")
				if !equivalentDirs(legacyRoot, agentRoot(p.opts.Home, agent)) {
					legacy := filepath.Join(legacyRoot, skill)
					item, err := snapshot(legacy)
					if err != nil {
						return err
					}
					if item != nil {
						p.addBackup(legacy, item)
					}
				}
			}
			p.checkProjectDuplicates(agent, skill)
		}
	}
	return nil
}

func (p *Plan) planRemoval(owned map[string]Link, supported []string) {
	var links []Link
	for _, link := range owned {
		links = append(links, link)
	}
	slices.SortFunc(links, func(a, b Link) int { return strings.Compare(a.Destination, b.Destination) })
	for _, link := range links {
		if !p.opts.Remove && slices.Contains(supported, link.Skill) {
			continue
		}
		if p.opts.Remove {
			p.progress.Skills = append(p.progress.Skills, link.Skill)
		}
		got, err := snapshot(link.Destination)
		if err != nil {
			p.Problems = append(p.Problems, err.Error())
			continue
		}
		if got == nil {
			p.actions = append(p.actions, action{kind: "forget missing", link: link, path: link.Destination})
		} else if os.FileMode(got.Mode)&os.ModeSymlink != 0 && got.Target == link.Target {
			p.actions = append(p.actions, action{kind: "remove", link: link, path: link.Destination, expected: got})
		} else {
			p.Warnings = append(p.Warnings, "preserve changed destination "+link.Destination)
			p.actions = append(p.actions, action{kind: "preserve", link: link, path: link.Destination, expected: got})
			continue
		}
		p.after.Links = slices.DeleteFunc(p.after.Links, func(item Link) bool { return item.Destination == link.Destination })
	}
	if p.opts.Remove {
		p.progress.Skills = normalized(p.progress.Skills)
	}
}

// RequiresConfirmation distinguishes additive setup from destructive changes.
func (p *Plan) RequiresConfirmation() bool {
	if p.Inactive {
		return false
	}
	if p.opts.Remove || len(p.progress.Backups) != 0 {
		return true
	}
	for _, item := range p.actions {
		if item.kind == "remove" || item.kind == "forget missing" {
			return true
		}
	}
	return false
}

func (p *Plan) setLink(link Link) {
	p.after.Links = slices.DeleteFunc(p.after.Links, func(item Link) bool { return item.Destination == link.Destination })
	p.after.Links = append(p.after.Links, link)
}

func (p *Plan) addBackup(source string, got *identity) {
	if err := p.checkBackupSource(source, got); err != nil {
		p.Problems = append(p.Problems, err.Error())
		return
	}
	if !p.opts.Migrate && p.pending == nil {
		p.Problems = append(p.Problems, fmt.Sprintf("conflict at %s (%s); use --migrate to preview a backup", source, describe(got)))
		return
	}
	if os.FileMode(got.Mode)&(os.ModeType) != 0 && os.FileMode(got.Mode)&(os.ModeDir|os.ModeSymlink) == 0 {
		p.Problems = append(p.Problems, "unsupported special file at "+source)
		return
	}
	ancestor := p.paths.backups
	for {
		info, err := os.Stat(ancestor)
		if err == nil {
			dev, _, err := fileID(info)
			if err != nil || dev != got.Device {
				p.Problems = append(p.Problems, "cross-filesystem backup refused for "+source+"; migrate manually before setup")
				return
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			p.Problems = append(p.Problems, err.Error())
			return
		}
		ancestor = filepath.Dir(ancestor)
	}
	for _, move := range p.progress.Backups {
		if move.Source == source && move.Original == *got {
			p.actions = append(p.actions, action{kind: "backup", path: source, backup: move.Destination, expected: got})
			return
		}
	}
	if !p.opts.Migrate {
		p.Problems = append(p.Problems, "unrecorded destination "+source+" during recovery; use --migrate or recover manually")
		return
	}
	destination := filepath.Join(p.paths.backups, p.progress.ID, fmt.Sprintf("%03d-%s", len(p.progress.Backups)+1, filepath.Base(source)))
	if existing, err := snapshot(destination); err != nil || existing != nil {
		p.Problems = append(p.Problems, "backup destination is unavailable: "+destination)
		return
	}
	p.progress.Backups = append(p.progress.Backups, backup{Source: source, Destination: destination, Original: *got})
	p.actions = append(p.actions, action{kind: "backup", path: source, backup: destination, expected: got})
}

func (p *Plan) checkPATH() {
	var err error
	p.pathBin, err = exec.LookPath("daim")
	if err == nil && sameBinary(p.opts.Executable, p.pathBin) {
		return
	}
	message := "PATH does not select this daim executable; put this binary or a byte-identical copy first on PATH"
	if p.opts.Remove {
		p.Warnings = append(p.Warnings, message)
	} else {
		p.Problems = append(p.Problems, message)
	}
}

func sameBinary(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	if err != nil {
		return false
	}
	if os.SameFile(first, second) {
		return true
	}
	hash := func(name string) (string, error) {
		file, err := os.Open(name)
		if err != nil {
			return "", err
		}
		defer file.Close()
		digest := sha256.New()
		_, err = io.Copy(digest, file)
		return hex.EncodeToString(digest.Sum(nil)), err
	}
	x, err := hash(a)
	if err != nil {
		return false
	}
	y, err := hash(b)
	return err == nil && x == y
}

func (p *Plan) Print(out io.Writer) {
	fmt.Fprintf(out, "Recall configuration: %s (%s)\n", p.configuration.Path, p.configuration.Status)
	if p.configuration.Create != nil {
		fmt.Fprintln(out, p.configuration.Create.Data)
		for _, selected := range p.configuration.Create.Sources {
			if sc := selected.Source; sc.IsRepositoryFiles() {
				fmt.Fprintf(out, "Acquire snapshot when applied: %s (%s, subpath %q)\n", sc.Name, sc.Repo, sc.Subpath)
			}
		}
	}
	fmt.Fprintf(out, "Running binary: %s (%s, %s)\nPATH binary: %s\n", p.opts.Executable, p.opts.Identity.Version, p.opts.Identity.Commit, p.pathBin)
	if !p.opts.Remove && p.source.valid() {
		if p.source.Kind == "package" {
			fmt.Fprintf(out, "Package: %s\nResolved package: %s\n", p.source.Root, p.resolved)
		} else {
			fmt.Fprintf(out, "Development checkout: %s\nResolved checkout: %s\nMutable skills: edits are live; rebuild/install the CLI after code changes.\n", p.source.Root, p.resolved)
		}
	}
	fmt.Fprintf(out, "Ownership record: %s\nSupported record schema/setup revision: %d/%d\n", p.paths.record, revision, revision)
	if p.before != nil {
		fmt.Fprintf(out, "Recorded schema/setup revision: %d/%d\nLast successful setup: %s (%s)\n", p.before.SchemaVersion, p.before.SetupRevision, p.before.LastSetupVersion, p.before.LastSetupCommit)
	}
	fmt.Fprintf(out, "Recovery journal: %s\nSetup lock: %s\n", p.paths.pending, p.paths.lock)
	for _, item := range p.actions {
		if item.kind == "backup" {
			fmt.Fprintf(out, "backup %s -> %s\n", item.path, item.backup)
		} else {
			fmt.Fprintf(out, "%s %s -> %s\n", item.kind, item.path, item.link.Target)
		}
		if item.expected != nil && (item.kind == "preserve" || item.expected.Target != "" && item.expected.Target != item.link.Target) {
			fmt.Fprintln(out, "  observed:", describe(item.expected))
		}
	}
	for _, warning := range p.Warnings {
		fmt.Fprintln(out, "note:", warning)
	}
	for _, problem := range p.Problems {
		fmt.Fprintln(out, "conflict:", problem)
	}
	p.printOptionalSources(out)
	p.printCachedBundleGuidance(out)
	p.printPersonalBundleGuidance(out)
}

func (p *Plan) PrintCompletion(out io.Writer) {
	for _, note := range p.configuration.Notes {
		fmt.Fprintln(out, "note:", note)
	}
	if p.configuration.Published {
		fmt.Fprintln(out, "Recall configuration created:", p.configuration.Path)
		p.printCachedBundleGuidance(out)
	}
	p.printSourceRecovery(out)
	if p.configuration.Unconfigured && !p.opts.Remove {
		fmt.Fprintln(out, "Recall configuration not created: this distribution has no default sources; see the personal bundle steps above.")
	}
	if !p.activationApplied {
		return
	}
	activation := p.progress.CancelledActivation
	if activation == nil && p.opts.Remove && p.finished != nil {
		activation = p.finished.CancelledActivation
	}
	if activation == nil {
		operation := "Setup"
		if p.opts.Remove {
			operation = "Removal"
		} else if p.configuration.Err != nil {
			operation = "Skill activation"
		}
		fmt.Fprintf(out, "%s complete. Personal configuration and knowledge were preserved.\n", operation)
		return
	}
	fmt.Fprintln(out, "Cancellation complete. Personal configuration and knowledge were preserved.")
	for _, move := range activation.Backups {
		if move.Done {
			fmt.Fprintf(out, "Backup retained: %s (original path: %s; not restored)\n", move.Destination, move.Source)
		}
	}
}

func describe(item *identity) string {
	if os.FileMode(item.Mode)&os.ModeSymlink != 0 {
		return fmt.Sprintf("symlink to %q", item.Target)
	}
	if os.FileMode(item.Mode).IsDir() {
		return "directory"
	}
	return "file"
}

func newOperationID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
