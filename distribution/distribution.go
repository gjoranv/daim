// Package distribution holds the organization data that a daim distribution
// builds into its binary: the recall sources that setup may write into an
// absent configuration, the optional sources it suggests afterwards, links to
// the distribution's own guidance, and how its Homebrew formula downloads
// release archives.
//
// The data lives in defaults.yaml beside this file. Each distribution owns its
// copy of that file; the schema, loading, and validation here are shared, so an
// organization changes its defaults without changing Go code.
package distribution

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/source"
)

// SchemaVersion is the only defaults.yaml format this build reads.
const SchemaVersion = 1

//go:embed defaults.yaml
var embedded []byte

// Profile is a validated organization profile.
type Profile struct {
	Setup   Setup
	Formula Formula
}

// Setup is the part of a profile that daim setup uses.
type Setup struct {
	// Defaults are the sources setup may write into an absent configuration,
	// in the order it writes them.
	Defaults []Default
	// Suggestions are printed after setup and never written.
	Suggestions []Suggestion
	Guides      Guides
}

// Default is one source that setup may configure, with the checkout binding
// name it uses for a local checkout of that repository.
type Default struct {
	CheckoutBinding string
	Source          config.Source
}

// Suggestion is an optional source that setup describes but never configures.
type Suggestion struct {
	Purpose string
	Source  config.Source
}

// Guides are optional links to the distribution's own documentation. An empty
// link means setup prints generic guidance instead.
type Guides struct {
	OptionalSources string
	PersonalBundle  string
	EditableBundle  string
}

// Formula is how the distribution's Homebrew formula downloads its release
// archives. The zero value downloads them without authentication, which suits
// a public repository. A private repository needs a tap that provides a
// download strategy able to authenticate: the formula loads the strategy's
// file with require_relative and names its class for every archive.
type Formula struct {
	// RequireRelative is the strategy's file relative to the formula file,
	// such as ../lib/download_strategy.
	RequireRelative string
	// DownloadStrategy is the strategy's Ruby class name.
	DownloadStrategy string
}

// CheckoutNames lists the distinct binding names of the defaults, sorted.
func (s Setup) CheckoutNames() []string {
	var names []string
	for _, d := range s.Defaults {
		names = append(names, d.CheckoutBinding)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Embedded returns the profile built into this binary. The file is validated
// by the distribution's tests, so a failure here means a broken build.
func Embedded() Profile {
	profile, err := Parse(embedded)
	if err != nil {
		panic("invalid embedded distribution/defaults.yaml: " + err.Error())
	}
	return profile
}

// The file format. Each declaration accepts only the fields that setup writes
// into a configuration, so no field can be silently dropped.
type document struct {
	SchemaVersion *int            `yaml:"schema_version"`
	Setup         setupDocument   `yaml:"setup"`
	Formula       formulaDocument `yaml:"formula"`
}

type setupDocument struct {
	Defaults    []defaultDocument    `yaml:"defaults"`
	Suggestions []suggestionDocument `yaml:"suggestions"`
	Guides      guidesDocument       `yaml:"guides"`
}

// An entry lists the source's declaration fields directly, so that it reads
// like the configuration it produces, plus the profile's own metadata.
type defaultDocument struct {
	declaration     `yaml:",inline"`
	CheckoutBinding string `yaml:"checkout_binding"`
}

type suggestionDocument struct {
	declaration `yaml:",inline"`
	Purpose     string `yaml:"purpose"`
}

type guidesDocument struct {
	OptionalSources string `yaml:"optional_sources"`
	PersonalBundle  string `yaml:"personal_bundle"`
	EditableBundle  string `yaml:"editable_bundle"`
}

type formulaDocument struct {
	RequireRelative  string `yaml:"require_relative"`
	DownloadStrategy string `yaml:"download_strategy"`
}

type declaration struct {
	Name     string   `yaml:"name"`
	Audience string   `yaml:"audience"`
	Role     string   `yaml:"role"`
	Repo     string   `yaml:"repo"`
	Content  string   `yaml:"content,omitempty"`
	Subpath  string   `yaml:"subpath,omitempty"`
	State    string   `yaml:"state,omitempty"`
	Include  []string `yaml:"include,omitempty"`
	Exclude  []string `yaml:"exclude,omitempty"`
}

// contractFiles are the bundle files that hold its routing and format rules.
var contractFiles = []string{"index.md", "routing-taxonomy.md", "daim.yaml"}

// checkoutName matches the binding names that a configuration accepts under
// checkouts and that --bind-checkout takes before its "=".
var checkoutName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// The formula writes both values into Ruby source, so they are limited to
// characters that need no quoting: path segments of letters, digits, '_',
// '-', and '.', and a constant name with optional :: namespaces.
var (
	rubyPathSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	rubyConstant    = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*(::[A-Z][A-Za-z0-9_]*)*$`)
)

// Parse decodes and validates a profile. It rejects unknown fields, unknown
// schema versions, invalid source declarations, and ambiguous names.
func Parse(data []byte) (Profile, error) {
	var doc document
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return Profile{}, errors.New("distribution defaults are empty; declare schema_version")
		}
		return Profile{}, fmt.Errorf("parse distribution defaults: %w", err)
	}
	// A further document would escape validation, so the file must hold
	// exactly one.
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return Profile{}, fmt.Errorf("parse distribution defaults: %w", err)
		}
		return Profile{}, errors.New("distribution defaults must be a single YAML document")
	}
	if doc.SchemaVersion == nil {
		return Profile{}, errors.New("distribution defaults declare no schema_version")
	}
	if *doc.SchemaVersion != SchemaVersion {
		return Profile{}, fmt.Errorf("distribution defaults use schema_version %d; this build reads %d", *doc.SchemaVersion, SchemaVersion)
	}

	var declarations []declaration
	for _, d := range doc.Setup.Defaults {
		if d.Content != "files" || d.State != "" {
			return Profile{}, fmt.Errorf("default %q must be a repository file source: repo with content: files", d.Name)
		}
		declarations = append(declarations, d.declaration)
	}
	for _, s := range doc.Setup.Suggestions {
		if strings.TrimSpace(s.Purpose) == "" {
			return Profile{}, fmt.Errorf("suggestion %q needs a purpose", s.Name)
		}
		declarations = append(declarations, s.declaration)
	}
	sources, err := validateDeclarations(declarations)
	if err != nil {
		return Profile{}, err
	}

	var profile Profile
	// A binding names one local checkout, so defaults may share it only when
	// they read the same repository.
	bindings := map[string]config.Source{}
	defaults := map[string]string{}
	for i, d := range doc.Setup.Defaults {
		sc := sources[i]
		binding := d.CheckoutBinding
		if binding == "" {
			binding = sc.Name
		}
		if !checkoutName.MatchString(binding) {
			return Profile{}, fmt.Errorf("default %q: checkout_binding %q must be ASCII letters, digits, '.', '_', or '-'", sc.Name, binding)
		}
		if other, ok := bindings[strings.ToLower(binding)]; ok && repositoryKey(other) != repositoryKey(sc) {
			return Profile{}, fmt.Errorf("checkout_binding %q is ambiguous: defaults %q and %q read different repositories", binding, other.Name, sc.Name)
		}
		bindings[strings.ToLower(binding)] = sc
		defaults[sourceKey(sc)] = sc.Name
		if sc.Role == "bundle" {
			// Capture and audit read a bundle's contract from its root, so the
			// filters of a default bundle must leave those files readable.
			scope := source.ScopeFor(sc)
			for _, name := range contractFiles {
				if !scope.Allows(name) {
					return Profile{}, fmt.Errorf("default bundle %q excludes its contract file %s", sc.Name, name)
				}
			}
		}
		profile.Setup.Defaults = append(profile.Setup.Defaults, Default{CheckoutBinding: binding, Source: sc})
	}
	for i, s := range doc.Setup.Suggestions {
		sc := sources[len(doc.Setup.Defaults)+i]
		if name, ok := defaults[sourceKey(sc)]; ok {
			return Profile{}, fmt.Errorf("suggestion %q describes the same source as default %q", sc.Name, name)
		}
		profile.Setup.Suggestions = append(profile.Setup.Suggestions, Suggestion{Purpose: s.Purpose, Source: sc})
	}
	for _, link := range []struct{ name, value string }{
		{"optional_sources", doc.Setup.Guides.OptionalSources},
		{"personal_bundle", doc.Setup.Guides.PersonalBundle},
		{"editable_bundle", doc.Setup.Guides.EditableBundle},
	} {
		if err := validateLink(link.value); err != nil {
			return Profile{}, fmt.Errorf("guide %s: %w", link.name, err)
		}
	}
	profile.Setup.Guides = Guides(doc.Setup.Guides)
	if err := validateFormula(doc.Formula); err != nil {
		return Profile{}, err
	}
	profile.Formula = Formula(doc.Formula)
	return profile, nil
}

// validateFormula accepts either no download strategy or a strategy with the
// file that defines it; one without the other would render a formula that
// Homebrew cannot load.
func validateFormula(f formulaDocument) error {
	if f.RequireRelative == "" && f.DownloadStrategy == "" {
		return nil
	}
	if f.RequireRelative == "" || f.DownloadStrategy == "" {
		return errors.New("formula: set require_relative and download_strategy together, or neither for anonymous downloads")
	}
	segments := strings.Split(f.RequireRelative, "/")
	for i, segment := range segments {
		// Directory segments may be "." or ".."; the last segment names the
		// file. Empty segments reject absolute paths and "//".
		if i < len(segments)-1 && (segment == ".." || segment == ".") {
			continue
		}
		if !rubyPathSegment.MatchString(segment) {
			return fmt.Errorf("formula: require_relative %q must be a relative path of letters, digits, '_', '-', and '.'", f.RequireRelative)
		}
	}
	if !rubyConstant.MatchString(f.DownloadStrategy) {
		return fmt.Errorf("formula: download_strategy %q must be a Ruby class name", f.DownloadStrategy)
	}
	// BEGIN and END match the constant pattern, but Ruby reads them as
	// keywords at the start of an expression, so the formula would not parse.
	// After "::" they are ordinary constant names.
	if first, _, _ := strings.Cut(f.DownloadStrategy, "::"); first == "BEGIN" || first == "END" {
		return fmt.Errorf("formula: download_strategy %q must not start with the Ruby keyword %s", f.DownloadStrategy, first)
	}
	return nil
}

// validateDeclarations runs the declarations through the configuration
// validator, which also rejects duplicate source names and names that would
// collide in the cache.
func validateDeclarations(declarations []declaration) ([]config.Source, error) {
	if len(declarations) == 0 {
		return nil, nil
	}
	for _, d := range declarations {
		if d.Repo == "" {
			return nil, fmt.Errorf("source %q must declare a repo", d.Name)
		}
	}
	data, err := yaml.Marshal(struct {
		Sources []declaration `yaml:"sources"`
	}{declarations})
	if err != nil {
		return nil, err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("distribution defaults: %w", err)
	}
	for _, sc := range cfg.Sources {
		if sc.IsRepositoryFiles() {
			if identity, err := config.ParseRepository(sc.Repo); err != nil || identity.Host != "github.com" {
				return nil, fmt.Errorf("source %q: repository files must come from github.com", sc.Name)
			}
		}
	}
	return cfg.Sources, nil
}

// repositoryKey is a declaration's case-insensitive repository identity.
func repositoryKey(sc config.Source) string {
	if identity, err := config.ParseRepository(sc.Repo); err == nil {
		return identity.Canonical()
	}
	return sc.Repo
}

// sourceKey identifies what a declaration reads and how it is classified,
// independently of its name.
func sourceKey(sc config.Source) string {
	content := sc.Content
	if content == "" {
		content = "issues"
	}
	return strings.Join([]string{repositoryKey(sc), content, sc.Subpath, sc.State, sc.Audience, sc.Role,
		strings.Join(sc.Include, "\x01"), strings.Join(sc.Exclude, "\x01")}, "\x00")
}

func validateLink(value string) error {
	if value == "" {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%q must be an absolute https URL", value)
	}
	return nil
}
