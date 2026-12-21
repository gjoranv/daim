// Package config loads daim's user configuration. All site-specific settings
// (source list, cache and log locations) live in this file, outside the daim
// repository, so the tooling stays free of personal or site-specific content.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultPath is the config location used when $DAIM_CONFIG is unset.
const DefaultPath = "~/.config/daim/config.yaml"

// DefaultCacheDir is the cache location used when the configuration sets no
// cache_dir. Setup acquires into it before writing a configuration without one.
const DefaultCacheDir = "~/.cache/daim"

// ValidAudiences and ValidRoles are the source metadata vocabulary. Audience
// says who may read a source; role says what the source represents. Ranking is
// derived from both fields by PreferenceRank, never configured as a scalar.
var ValidAudiences = []string{"operator", "team", "world"}
var ValidRoles = []string{"bundle", "docs", "plans", "records", "staging"}

// PreferenceRank reproduces the phase-1 ordering that predated the independent
// audience and role axes: personal bundle, common bundle, repo docs/records,
// plans, staging inbox. Lower values are preferred. Unknown combinations rank
// last, which protects entries constructed outside config validation.
func PreferenceRank(audience, role string) int {
	switch role {
	case "bundle":
		switch audience {
		case "operator":
			return 0
		case "team":
			return 1
		case "world":
			return 2
		}
	case "docs", "records":
		return 2
	case "plans":
		return 3
	case "staging":
		if audience == "operator" {
			return 4
		}
	}
	return 5
}

// ReviewedDefault reports the review status a reader should expect of an entry
// from this class of source, which is a different question from the status the
// entry actually has. The actual status is decided by the entry's own `verified`
// declaration and, failing that, its source's configured `reviewed` (see
// entry.ParseMarkdown); nothing here overrides either. This is the baseline a
// display uses to tell an ordinary entry from a notable one, so an entry whose
// status is what its class implies needs no annotation and one that deviates gets
// exactly one.
//
// The table is the classes' own definitions:
//
//   - bundle is curated living knowledge, but only once curated. A team or world
//     bundle holds what passed a promotion gate; an operator bundle is the
//     working layer that feeds it, where autonomous writes land unreviewed until
//     promoted. So the pair matters here, and audience decides it.
//   - docs and records are committed, reviewed artifacts: repository
//     documentation, and history of what was decided.
//   - plans are mutable narratives. A body or comment may be an open question,
//     an agent update, or working notes, so authorship and lifecycle never
//     imply review.
//   - staging is material awaiting curation, which is the definition of
//     unreviewed.
//
// An unknown combination defaults to unreviewed: curation is not something to
// assume of a class daim does not recognize.
func ReviewedDefault(audience, role string) bool {
	switch role {
	case "bundle":
		return audience == "team" || audience == "world"
	case "docs", "records":
		return true
	}
	return false
}

// Config is the top-level user configuration.
type Config struct {
	// CacheDir holds derived, disposable local state (e.g. the plan-issue
	// mirror). Never committed; safe to delete.
	CacheDir string `yaml:"cache_dir"`
	// QueryLog is the path to the append-only JSONL query log.
	QueryLog string `yaml:"query_log"`
	// EphemeralLinks optionally declares the link shapes of surfaces that expire:
	// CI runs, dashboard states, trackers that purge. Provenance has to stay
	// readable longer than the entry lives, so `daim lint` warns when a
	// `sources[].resource` matches one of these. Which surfaces those are is
	// deployment-specific, so the list lives in config rather
	// than in daim, and an empty list means link durability goes unchecked. Each
	// pattern matches as a case-insensitive substring of the link. `*` matches
	// zero or more characters; other glob and regular-expression syntax is
	// literal.
	EphemeralLinks []string `yaml:"ephemeral_links"`
	// Sources are the memory sources queried, in config order.
	Sources []Source `yaml:"sources"`
	// Checkouts binds stable source aliases to this machine's local checkout
	// directories. Source definitions can refer to an alias without embedding a
	// user-specific checkout layout.
	Checkouts map[string]string `yaml:"checkouts"`
}

// Source describes one queryable memory source.
type Source struct {
	// Name is a short, unique identifier used as the id prefix for file
	// sources and in provenance output.
	Name string `yaml:"name"`
	// LegacyKind exists only to reject the removed scanner-mechanics field with a
	// targeted migration error. A source's location now selects its mechanics:
	// path, glob, or checkout selects a file tree, and repo selects a plan
	// mirror.
	// A pointer distinguishes an explicitly empty legacy field from its absence.
	LegacyKind *string `yaml:"kind"`
	// Audience names who may read the source. Role names what the source
	// represents. They are independent semantic labels carried by every hit.
	Audience string `yaml:"audience"`
	Role     string `yaml:"role"`
	// LegacyLayer exists only to produce a targeted migration error. The old
	// field is never accepted as source metadata.
	LegacyLayer string `yaml:"layer"`
	// Reviewed optionally overrides the review status inferred from Audience and
	// Role for entries that do not declare `reviewed` in frontmatter. Nil means
	// to use the class default.
	Reviewed *bool `yaml:"reviewed"`
	// Catalogs opts a managed bundle into generated per-directory index.md
	// catalog tables. Empty means daim never writes catalogs for this source.
	Catalogs string `yaml:"catalogs"`

	// --- file-tree location ---

	// Path is the effective single root directory of markdown entry files. A
	// checkout-backed source receives its resolved path during normalization.
	Path string `yaml:"path"`
	// Glob expands to zero or more root directories, one project per match
	// (e.g. ~/.claude/projects/*/memory). Mutually exclusive with Path.
	Glob string `yaml:"glob"`
	// Checkout selects one machine-local binding from Config.Checkouts. It is a
	// file-tree location shape, mutually exclusive with Path, Glob, and Repo.
	Checkout string `yaml:"checkout"`
	// Subpath is an optional clean, repository-relative path inside a checkout
	// or cached file source. Omitting it selects the repository root.
	Subpath string `yaml:"subpath"`
	// CheckoutRoot is the expanded local binding used at runtime to verify that
	// resolving Path did not follow a symlink outside the checkout.
	CheckoutRoot string `yaml:"-"`
	// Include restricts which files are entries. Defaults to all *.md. Each
	// pattern is a base-name glob, or a path glob (matched against the path
	// relative to the source root, ** spanning any depth) when it contains a
	// slash.
	Include []string `yaml:"include"`
	// Exclude drops files, in addition to daim's built-in exclusion of OKF
	// structural files (index.md, log.md) and dot-directories. Patterns match
	// as for Include (base-name glob, or path glob when they contain a slash).
	Exclude []string `yaml:"exclude"`
	// Attribution selects how a project label is derived per root:
	// "basename" (default) uses the root directory name; "claude-project"
	// resolves a symlinked memory dir to its target basename, falling back to
	// de-sanitizing the local Claude project directory name.
	Attribution string `yaml:"attribution"`

	// --- cached repository location ---

	// Repo identifies a GitHub repository as [github.com/]owner/name. Its
	// configured spelling is retained for existing issue IDs and cache paths.
	Repo string `yaml:"repo"`
	// Content selects cached files or issues. Omission retains issue mirrors.
	Content string `yaml:"content"`
	// State filters mirrored issues: open, closed, or all (default all).
	State string `yaml:"state"`
}

// EffectiveReviewed reports the default review status that applies to entries
// from this source when they have no entry-level review declaration.
func (s Source) EffectiveReviewed() bool {
	if s.Reviewed != nil {
		return *s.Reviewed
	}
	return ReviewedDefault(s.Audience, s.Role)
}

// Load reads the config from $DAIM_CONFIG, the given path, or the default
// location, expanding ~ in all paths.
func Load(path string) (*Config, error) {
	if path == "" {
		path = os.Getenv("DAIM_CONFIG")
	}
	if path == "" {
		path = DefaultPath
	}
	path = ExpandHome(path)

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

// Parse validates a configuration before it is published to disk.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil && err != io.EOF {
		message := strings.ReplaceAll(err.Error(), " not found in type config.Source", " is not a recognized source field")
		message = strings.ReplaceAll(message, " not found in type config.Config", " is not a recognized top-level field")
		return nil, fmt.Errorf("parse config: %s", message)
	}
	if err := rejectFurtherDocuments(decoder); err != nil {
		return nil, err
	}
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// rejectFurtherDocuments fails when a "---" separator is followed by content,
// which the decoder would otherwise ignore together with its sources and
// unknown keys. Empty documents, such as a trailing separator or comments,
// are allowed.
func rejectFurtherDocuments(decoder *yaml.Decoder) error {
	for {
		var document yaml.Node
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("parse config: %w", err)
		}
		if len(document.Content) != 1 || document.Content[0].Tag != "!!null" || document.Content[0].Value != "" {
			return errors.New("parse config: the configuration must be a single YAML document; remove the content after \"---\" or merge it into the first document")
		}
	}
}

func (c *Config) normalize() error {
	c.CacheDir = ExpandHome(c.CacheDir)
	c.QueryLog = ExpandHome(c.QueryLog)
	if c.CacheDir == "" {
		c.CacheDir = ExpandHome(DefaultCacheDir)
	}
	if c.QueryLog == "" {
		c.QueryLog = ExpandHome("~/.local/state/daim/queries.jsonl")
	}
	// A blank or wildcard-only pattern would match every link, turning the
	// tripwire into noise on every entry; an unfinished edit is the likely cause,
	// so it fails at load.
	for i, pattern := range c.EphemeralLinks {
		// Trimmed on the way in, not just tested: a pattern kept with its padding
		// matches no URL at all, so a stray space would disarm the check while the
		// config still read as if it were on.
		c.EphemeralLinks[i] = strings.TrimSpace(pattern)
		if c.EphemeralLinks[i] == "" {
			return fmt.Errorf("ephemeral_links[%d]: pattern is empty; remove the item or give it a link shape to match", i)
		}
		if strings.TrimSpace(strings.ReplaceAll(c.EphemeralLinks[i], "*", "")) == "" {
			return fmt.Errorf("ephemeral_links[%d]: pattern contains only wildcards; include part of the link shape to match", i)
		}
	}
	for name, root := range c.Checkouts {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("checkout name is required")
		}
		if strings.TrimSpace(name) != name {
			return fmt.Errorf("checkout %q: name has leading or trailing whitespace", name)
		}
		if strings.TrimSpace(root) == "" {
			return fmt.Errorf("checkout %q: path is required", name)
		}
		root = ExpandHome(root)
		if !filepath.IsAbs(root) {
			return fmt.Errorf("checkout %q: path %q must be absolute; use an absolute path or one starting with ~/", name, root)
		}
		c.Checkouts[name] = root
	}

	seen := map[string]bool{}
	// Cached sources store their content in a directory named after the
	// source, so two names that differ only by case would share one directory
	// on a case-insensitive filesystem.
	cachedNames := map[string]string{}
	for i := range c.Sources {
		s := &c.Sources[i]
		if s.Name == "" {
			return fmt.Errorf("source %d: name is required", i)
		}
		if err := checkName(s.Name); err != nil {
			return err
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate source name %q", s.Name)
		}
		seen[s.Name] = true
		if s.Repo != "" {
			if !cachedName.MatchString(s.Name) {
				return fmt.Errorf("source %q: a source with a repo needs a name of ASCII letters, digits, '.', '_', and '-' that does not start with '.', because the name selects its cache directory", s.Name)
			}
			folded := strings.ToLower(s.Name)
			if other, ok := cachedNames[folded]; ok {
				return fmt.Errorf("source %q: name differs from cached source %q only by case; cached sources need names that stay distinct on case-insensitive filesystems", s.Name, other)
			}
			cachedNames[folded] = s.Name
		}
		if s.LegacyLayer != "" {
			return fmt.Errorf("source %q: field \"layer\" was removed; %s", s.Name, legacyLayerHint(s.LegacyLayer))
		}
		if s.LegacyKind != nil {
			return fmt.Errorf("source %q: field \"kind\" was removed; remove it: path, glob, or checkout configures a file tree, and repo configures a plan mirror", s.Name)
		}
		if s.Audience == "" {
			return fmt.Errorf("source %q: audience is required; valid: %s", s.Name, strings.Join(ValidAudiences, ", "))
		}
		if !contains(ValidAudiences, s.Audience) {
			return fmt.Errorf("source %q: unknown audience %q; valid: %s", s.Name, s.Audience, strings.Join(ValidAudiences, ", "))
		}
		if s.Role == "" {
			return fmt.Errorf("source %q: role is required; valid: %s", s.Name, strings.Join(ValidRoles, ", "))
		}
		if !contains(ValidRoles, s.Role) {
			return fmt.Errorf("source %q: unknown role %q; valid: %s", s.Name, s.Role, strings.Join(ValidRoles, ", "))
		}
		if s.Role == "staging" && s.Audience != "operator" {
			return fmt.Errorf("source %q: role \"staging\" requires audience \"operator\"", s.Name)
		}
		hasPath := s.Path != ""
		hasGlob := s.Glob != ""
		hasRepo := s.Repo != ""
		hasCheckout := s.Checkout != ""
		if s.Content != "" && !hasRepo {
			return fmt.Errorf("source %q: content is only valid with repo", s.Name)
		}
		if s.Content != "" && s.Content != "files" && s.Content != "issues" {
			return fmt.Errorf("source %q: unknown content %q; valid: files, issues", s.Name, s.Content)
		}
		if hasRepo {
			identity, err := ParseRepository(s.Repo)
			if err != nil {
				return fmt.Errorf("source %q: %w", s.Name, err)
			}
			if s.IsRepositoryFiles() && identity.Host != "github.com" {
				return fmt.Errorf("source %q: unsupported repository host %q for content: files; supported: github.com", s.Name, identity.Host)
			}
		}
		locations := 0
		for _, set := range []bool{hasPath, hasGlob, hasRepo, hasCheckout} {
			if set {
				locations++
			}
		}
		if hasPath && hasGlob {
			return fmt.Errorf("source %q: file-tree source accepts only one of path or glob", s.Name)
		}
		if (hasPath || hasGlob) && hasRepo {
			return fmt.Errorf("source %q: path or glob cannot be combined with repo; choose one location shape", s.Name)
		}
		if locations == 0 {
			return fmt.Errorf("source %q: one location is required: path or glob for a file tree, repo for a plan mirror, or checkout for a bound file tree", s.Name)
		}
		if locations > 1 {
			return fmt.Errorf("source %q: choose exactly one location: path, glob, repo, or checkout", s.Name)
		}
		if s.Subpath != "" && !hasCheckout && !s.IsRepositoryFiles() {
			return fmt.Errorf("source %q: subpath is only valid with checkout or repo content: files", s.Name)
		}
		if hasCheckout || s.IsRepositoryFiles() {
			if err := validateSubpath(s.Subpath); err != nil {
				return fmt.Errorf("source %q: %w", s.Name, err)
			}
		}
		if hasCheckout {
			root, ok := c.Checkouts[s.Checkout]
			if !ok {
				return fmt.Errorf("source %q: unknown checkout %q", s.Name, s.Checkout)
			}
			s.CheckoutRoot = root
			s.Path = filepath.Join(root, s.Subpath)
		} else {
			s.Path = ExpandHome(s.Path)
		}
		s.Glob = ExpandHome(s.Glob)
		hasFilesLocation := hasPath || hasGlob || hasCheckout || s.IsRepositoryFiles()
		// A bundle is one directory tree, one repository: the lint escape check and
		// the generated catalogs both need that single unambiguous root, and the
		// contract a bundle carries is a property of one tree. A glob source is a
		// set of unrelated trees, which is a staging shape, not a bundle.
		if s.Role == "bundle" && (!hasPath && !hasCheckout && !s.IsRepositoryFiles() || hasGlob) {
			return fmt.Errorf("source %q: role \"bundle\" requires a single path, checkout, or repo content: files; a bundle is one directory tree, so glob is not accepted", s.Name)
		}
		if hasFilesLocation {
			if s.Glob != "" {
				if _, err := filepath.Match(s.Glob, ""); err != nil {
					return fmt.Errorf("source %q: malformed glob %q: %w", s.Name, s.Glob, err)
				}
			}
			if s.State != "" {
				return fmt.Errorf("source %q: repo and state are only valid for a plan-mirror source", s.Name)
			}
			if s.Attribution == "" {
				s.Attribution = "basename"
			}
			if !contains([]string{"basename", "claude-project"}, s.Attribution) {
				return fmt.Errorf("source %q: unknown attribution %q; valid: basename, claude-project", s.Name, s.Attribution)
			}
		} else {
			if hasPath || hasGlob || hasCheckout || s.Subpath != "" || len(s.Include) > 0 || len(s.Exclude) > 0 || s.Attribution != "" {
				return fmt.Errorf("source %q: path, glob, checkout, subpath, include, exclude, and attribution are only valid for a file-tree source", s.Name)
			}
			if s.State == "" {
				s.State = "all"
			}
			if !contains([]string{"open", "closed", "all"}, s.State) {
				return fmt.Errorf("source %q: unknown state %q; valid: open, closed, all", s.Name, s.State)
			}
		}
		if s.Catalogs != "" && s.Catalogs != "generated" {
			return fmt.Errorf("source %q: unknown catalogs mode %q; valid: generated", s.Name, s.Catalogs)
		}
		// Generated catalogs walk and rewrite one directory tree, so they remain
		// fail-closed on the location shape as well as the semantic role.
		if s.Catalogs == "generated" && ((!hasPath && !hasCheckout) || hasGlob || s.Role != "bundle") {
			return fmt.Errorf("source %q: catalogs: generated requires a single-path source with role bundle, or a checkout source with role bundle", s.Name)
		}
	}
	return nil
}

// idDelimiters are the characters daim's id grammar reserves as separators: ":"
// between a files source name and its relative path, "#" between a plan repo and
// its issue number.
const idDelimiters = ":#"

// checkName rejects a source name that would corrupt every id minted from it. A
// name is embedded verbatim in its source's ids, so one carrying a delimiter
// yields ids no consumer can split unambiguously: a source named "a:b" mints
// "a:b:c.md", which reads equally as source "a" or source "a:b".
//
// Failing at config load is the point. Config is daim's own schema and is
// validated strictly, so the error can name the source and the offending
// character; deferred to id-parse time the same defect surfaces as a
// mis-attributed entry or an unresolvable reference, far from its cause.
func checkName(name string) error {
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("source %q: name has leading or trailing whitespace", name)
	}
	if i := strings.IndexAny(name, idDelimiters); i >= 0 {
		return fmt.Errorf("source %q: name contains %q, which is reserved as an id delimiter; a source name may not contain any of %q", name, name[i:i+1], idDelimiters)
	}
	return nil
}

// cachedName limits names that select a cache directory to ASCII, so no two
// names can be equivalent under Unicode normalization or case folding, which
// some filesystems apply to directory names.
var cachedName = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

// validateSubpath accepts a repository-relative spelling that is already
// clean. It deliberately does not inspect the filesystem: whether an existing
// path or symlink is safe belongs to the source availability check at runtime.
func validateSubpath(subpath string) error {
	if subpath == "" {
		return nil
	}
	if filepath.IsAbs(subpath) {
		return fmt.Errorf("subpath %q must be relative", subpath)
	}
	clean := filepath.Clean(subpath)
	if subpath == "." || clean != subpath {
		return fmt.Errorf("subpath %q must be clean; omit it to use the checkout root", subpath)
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("subpath %q must not escape the checkout", subpath)
	}
	return nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func legacyLayerHint(layer string) string {
	switch layer {
	case "personal":
		return "replace it with audience: operator and role: bundle"
	case "common":
		return "replace it with audience: team and role: bundle"
	case "repo-docs":
		return "replace it with audience plus role: docs or role: records"
	case "plan":
		return "replace it with audience plus role: plans"
	case "inbox":
		return "replace it with audience: operator and role: staging"
	default:
		return fmt.Sprintf("replace it with audience (%s) and role (%s); old value was %q", strings.Join(ValidAudiences, ", "), strings.Join(ValidRoles, ", "), layer)
	}
}

// ExpandHome expands a leading ~ to the user's home directory. It is exported
// because every command taking a path from the user owes them the same
// expansion, config paths and `daim init`'s target directory alike.
func ExpandHome(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}
