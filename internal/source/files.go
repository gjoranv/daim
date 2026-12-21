package source

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

// structuralExcludes are OKF/daim files that are never entries. daim knows
// these inherently because OKF is the adopted format; anything else to exclude
// (e.g. CLAUDE*.md, MEMORY.md) is configured per source.
var structuralExcludes = []string{"index.md", "log.md"}

// filesSource is a generic tree of markdown entry files. Everything specific
// to a deployment (paths, include/exclude globs, attribution strategy) comes
// from config.
type filesSource struct {
	cfg config.Source
	// snapshot is the published generation a cached source reads through
	// its verified handle, nil for local trees.
	snapshot *cache.Snapshot
}

func newFilesSource(sc config.Source) *filesSource {
	return &filesSource{cfg: sc}
}

// newCachedFilesSource reads a repository snapshot through the same confined
// reader as a local tree, at the generation published when it is built, so
// entry IDs match a local checkout of the same scope.
func newCachedFilesSource(sc config.Source, cacheDir string) Source {
	snapshot, err := cachedGeneration(cacheDir, sc)
	if err != nil {
		return &unavailableSource{cfg: sc, err: err}
	}
	sc.Path = snapshot.Dir
	return &filesSource{cfg: sc, snapshot: snapshot}
}

func (s *filesSource) Name() string { return s.cfg.Name }

// root pairs a scanned directory with its derived project label.
type root struct {
	dir     string
	walkDir string
	project string
	info    os.FileInfo
}

// roots resolves the source into one or more root directories, each carrying a
// project label derived by the configured attribution strategy.
func (s *filesSource) roots() ([]root, error) {
	if s.snapshot != nil {
		// A snapshot's root is its verified handle, never its path again, so a
		// replaced path cannot redirect the read.
		if err := s.snapshot.Verify(); err != nil {
			return nil, damagedCache(s.cfg.Name, s.cfg.Path, err)
		}
		info, err := s.snapshot.Root.Stat(".")
		if err != nil {
			return nil, damagedCache(s.cfg.Name, s.cfg.Path, err)
		}
		return []root{{dir: s.cfg.Path, walkDir: s.cfg.Path, project: s.project(s.cfg.Path), info: info}}, nil
	}
	if s.cfg.Path != "" {
		r, isFile, err := s.resolveRoot(s.cfg.Path)
		if err != nil {
			return nil, err
		}
		if isFile {
			return nil, s.unavailable(s.cfg.Path, "error", "path is not a directory", nil)
		}
		return []root{r}, nil
	}
	matches, err := expandGlob(s.cfg.Glob)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, s.unavailable(s.cfg.Glob, "error", "cannot expand glob", err)
		}
		matches = nil
	}
	var out []root
	for _, m := range matches {
		r, isFile, err := s.resolveRoot(m)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if _, statErr := os.Lstat(m); errors.Is(statErr, os.ErrNotExist) {
					continue
				}
			}
			return nil, err
		}
		if isFile {
			continue
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, s.unavailable(s.cfg.Glob, "missing", "glob matched no directories", nil)
	}
	dedupeLabels(s.cfg.Name, out)
	return out, nil
}

// expandGlob expands a filepath-style glob without suppressing directory read
// errors. filepath.Glob intentionally treats those errors as absent matches,
// which would let a source scan only part of its configured corpus.
func expandGlob(pattern string) ([]string, error) {
	volume := filepath.VolumeName(pattern)
	path := strings.TrimPrefix(pattern, volume)
	base := volume + "."
	if filepath.IsAbs(path) {
		base = volume + string(filepath.Separator)
		path = strings.TrimPrefix(path, string(filepath.Separator))
	}

	paths := []string{base}
	for _, component := range strings.Split(path, string(filepath.Separator)) {
		if component == "" || component == "." {
			continue
		}
		if !strings.ContainsAny(component, "*?[\\") {
			for i := range paths {
				paths[i] = filepath.Join(paths[i], component)
			}
			continue
		}

		var matches []string
		for _, dir := range paths {
			entries, err := os.ReadDir(dir)
			if err != nil {
				// A prior wildcard can match a file, or a directory which lacks
				// the next literal component. Those branches simply do not match
				// the complete glob. Permission and other I/O errors still make
				// the source unavailable rather than returning a partial corpus.
				if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
					continue
				}
				return nil, err
			}
			for _, entry := range entries {
				matched, err := filepath.Match(component, entry.Name())
				if err != nil {
					return nil, err
				}
				if matched {
					matches = append(matches, filepath.Join(dir, entry.Name()))
				}
			}
		}
		paths = matches
	}
	return paths, nil
}

// AvailabilityError identifies a configured source that cannot be used.
// Status is "missing" for an absent location or cache and "error" otherwise.
type AvailabilityError struct {
	Source       string
	Location     string
	Status       string
	Problem      string
	Err          error
	Checkout     string
	CheckoutRoot string
	// Hint names the repair action. Empty means the configuration needs
	// correcting, which is the repair for local sources.
	Hint string
}

func (e *AvailabilityError) Error() string {
	hint := e.Hint
	if hint == "" {
		hint = "correct or remove this source configuration"
	}
	if e.Checkout != "" {
		return fmt.Sprintf("source %q is %s through checkout %q at %q (resolved path %q): %s; %s", e.Source, e.Status, e.Checkout, e.CheckoutRoot, e.Location, e.Problem, hint)
	}
	return fmt.Sprintf("source %q is %s at %q: %s; %s", e.Source, e.Status, e.Location, e.Problem, hint)
}

func (e *AvailabilityError) Unwrap() error { return e.Err }

// AvailabilityStatus returns the display status carried by an availability
// error. Other failures are reported as errors.
func AvailabilityStatus(err error) string {
	var availability *AvailabilityError
	if errors.As(err, &availability) {
		return availability.Status
	}
	return "error"
}

func (s *filesSource) unavailable(location, status, problem string, err error) error {
	if s.snapshot != nil {
		if err != nil {
			problem = fmt.Sprintf("%s: %v", problem, err)
		}
		return damagedCache(s.cfg.Name, location, errors.New(problem))
	}
	if status == "error" && errors.Is(err, os.ErrNotExist) {
		status = "missing"
	}
	return &AvailabilityError{
		Source: s.cfg.Name, Location: location, Status: status, Problem: problem, Err: err,
		Checkout: s.cfg.Checkout, CheckoutRoot: s.cfg.CheckoutRoot,
	}
}

// resolveRoot follows a root symlink, confirms that the target is a readable
// directory, and keeps the configured path for attribution. A regular file is
// reported separately so glob sources can ignore it when they also match a
// directory.
func (s *filesSource) resolveRoot(dir string) (root, bool, error) {
	walkDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return root{}, false, s.unavailable(dir, "error", "cannot resolve root", err)
	}
	if err := s.checkCheckoutBoundary(dir, walkDir); err != nil {
		return root{}, false, err
	}
	info, err := os.Stat(walkDir)
	if err != nil {
		return root{}, false, s.unavailable(dir, "error", "cannot inspect root", err)
	}
	if !info.IsDir() {
		return root{}, true, nil
	}
	if _, err := os.ReadDir(walkDir); err != nil {
		return root{}, false, s.unavailable(dir, "error", "cannot read root", err)
	}
	return root{dir: dir, walkDir: walkDir, project: s.project(dir), info: info}, false, nil
}

// checkCheckoutBoundary confines checkout sources and rejects documentation
// subpath redirects. Config loading cannot perform this filesystem check.
func (s *filesSource) checkCheckoutBoundary(configured, resolved string) error {
	if s.cfg.CheckoutRoot == "" {
		return nil
	}
	root, err := filepath.EvalSymlinks(s.cfg.CheckoutRoot)
	if err != nil {
		return s.unavailable(configured, "error", "cannot resolve checkout root", err)
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return s.unavailable(configured, "error", "resolved subpath escapes checkout", nil)
	}
	if s.cfg.Role == "docs" && resolved != filepath.Join(root, s.cfg.Subpath) {
		return s.unavailable(configured, "error", "documentation subpath redirects its declared scope", nil)
	}
	return nil
}

// dedupeLabels ensures each glob root has a unique project label, since the
// label is part of the entry id, which must be stable and unique. Collisions
// happen when attribution yields the same label for several roots (e.g.
// attribution: basename on ~/.claude/projects/*/memory, where every root is
// named "memory"). Rather than reject the config, warn once and disambiguate
// the colliding roots with the symlink-aware label; unique labels are left
// untouched so their ids stay stable.
func dedupeLabels(sourceName string, roots []root) {
	count := map[string]int{}
	for _, r := range roots {
		count[r.project]++
	}
	used := map[string]bool{}
	for _, r := range roots {
		if count[r.project] == 1 {
			used[r.project] = true
		}
	}
	warned := false
	for i := range roots {
		if count[roots[i].project] <= 1 {
			continue
		}
		if !warned {
			fmt.Fprintf(os.Stderr, "daim: source %q: multiple roots share the label %q; disambiguating ids (consider attribution: claude-project)\n", sourceName, roots[i].project)
			warned = true
		}
		roots[i].project = uniqueLabel(claudeProject(roots[i].dir), used)
		used[roots[i].project] = true
	}
}

func uniqueLabel(base string, used map[string]bool) string {
	label := base
	for n := 2; used[label]; n++ {
		label = fmt.Sprintf("%s-%d", base, n)
	}
	return label
}

// project derives a provenance label for a root directory. A snapshot's root
// is a generation directory, so it takes the label a checkout of the same
// scope would have: the subpath's base name, or the repository name.
func (s *filesSource) project(dir string) string {
	if s.cfg.IsRepositoryFiles() {
		if s.cfg.Subpath != "" {
			return filepath.Base(s.cfg.Subpath)
		}
		if repo, err := config.ParseRepository(s.cfg.Repo); err == nil {
			return repo.Name
		}
	}
	switch s.cfg.Attribution {
	case "claude-project":
		return claudeProject(dir)
	default: // "basename"
		return filepath.Base(dir)
	}
}

func (s *filesSource) CheckAvailability() error {
	_, err := s.roots()
	return err
}

func (s *filesSource) Scan() ([]entry.Entry, error) {
	var entries []entry.Entry
	roots, err := s.roots()
	if err != nil {
		return nil, err
	}
	for _, r := range roots {
		es, err := s.scanRoot(r)
		if err != nil {
			return nil, err
		}
		entries = append(entries, es...)
	}
	return entries, nil
}

func (s *filesSource) scanRoot(r root) ([]entry.Entry, error) {
	if s.cfg.Role == "docs" || s.cfg.IsRepositoryFiles() {
		return s.scanConfinedRoot(r)
	}
	var entries []entry.Entry
	scope := ScopeFor(s.cfg)
	// Resolve a symlinked root before walking: filepath.WalkDir does not follow
	// a symlinked root, so a migrated Claude memory dir (symlinked into the
	// memory repo) would otherwise contribute nothing. Attribution already came
	// from the original path via r.project.
	walkRoot := r.walkDir
	err := filepath.WalkDir(walkRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == walkRoot {
				return s.unavailable(r.dir, "error", "cannot walk root", err)
			}
			return nil // skip unreadable paths rather than aborting the scan
		}
		if d.IsDir() {
			// Skip dot-directories (.git, .claude, .idea, .agents, ...) by
			// default: they hold VCS, tooling, and agent-config markdown, not
			// knowledge entries. The root itself is never skipped, so a source
			// may still be pointed straight at a dot-directory.
			if path != walkRoot && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(walkRoot, path)
		if relErr != nil {
			rel = d.Name()
		}
		if !scope.EntryAllowed(rel) {
			return nil
		}
		e, err := s.load(path, rel, r.project)
		if err != nil {
			return err
		}
		entries = append(entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *filesSource) load(path, rel, project string) (entry.Entry, error) {
	// Follow supported bundle and staging links, but open without blocking so
	// a FIFO can be rejected by type before any bytes are read.
	file, err := os.OpenFile(path, os.O_RDONLY|nonblockOpenFlag, 0)
	if err != nil {
		info, _ := os.Stat(path)
		if info != nil && !info.Mode().IsRegular() {
			return entry.Entry{}, s.unavailable(path, "error", "entry is not a regular file", err)
		}
		// Preserve filename-derived entries when a regular file cannot be read.
		return s.fileEntry(nil, info, path, rel, project), nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return entry.Entry{}, s.unavailable(path, "error", "cannot inspect entry", err)
	}
	if !info.Mode().IsRegular() {
		return entry.Entry{}, s.unavailable(path, "error", "entry is not a regular file", nil)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		data = nil
	}
	return s.fileEntry(data, info, path, rel, project), nil
}

func (s *filesSource) fileEntry(data []byte, info os.FileInfo, path, rel, project string) entry.Entry {
	e := entry.ParseMarkdown(data)
	if e.Title == "" {
		e.Title = titleFromName(rel)
	}
	e.ID = s.idFor(rel, project)
	e.Audience = s.cfg.Audience
	e.Role = s.cfg.Role
	e.SourceName = s.cfg.Name
	e.Project = project
	e.Location = path
	if !e.ReviewedSet {
		e.Reviewed = s.cfg.EffectiveReviewed()
	}
	if e.Timestamp.IsZero() && info != nil {
		e.Timestamp = info.ModTime()
	}
	return e
}

// idFor builds a stable id for a file entry. Multi-root (glob) sources include
// the project label to stay unique across roots.
func (s *filesSource) idFor(rel, project string) string {
	rel = filepath.ToSlash(rel)
	if s.cfg.Glob != "" && project != "" {
		return s.cfg.Name + ":" + project + "/" + rel
	}
	return s.cfg.Name + ":" + rel
}

func (s *filesSource) Owns(id string) bool {
	return strings.HasPrefix(id, s.cfg.Name+":")
}

func (s *filesSource) Get(id string) (entry.Entry, bool, error) {
	if !s.Owns(id) {
		return entry.Entry{}, false, nil
	}
	entries, rejected, err := s.ScanForRecall()
	if err != nil {
		return entry.Entry{}, false, err
	}
	for _, err := range rejected {
		var file *RejectedFile
		if errors.As(err, &file) && file.ID == id {
			return entry.Entry{}, false, err
		}
	}
	for _, e := range entries {
		if e.ID == id {
			return e, true, nil
		}
	}
	return entry.Entry{}, false, nil
}

// patternMatch matches an include/exclude pattern against a file. A pattern
// containing a slash is a path pattern matched against rel (the path relative
// to the source root, slash-separated), with ** spanning any number of path
// segments; a pattern with no slash is a base-name glob matched against name.
func patternMatch(pattern, rel, name string) bool {
	if strings.Contains(pattern, "/") {
		return pathMatch(pattern, rel)
	}
	ok, _ := filepath.Match(pattern, name)
	return ok
}

// pathMatch reports whether the slash-separated path matches pattern. Each
// pattern segment uses filepath.Match semantics; the segment "**" matches any
// number of path segments (including zero), so "drafts/**" matches everything
// under drafts/ and "**/SKILL.md" matches that base name at any depth.
func pathMatch(pattern, name string) bool {
	return segMatch(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func segMatch(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			rest := pat[1:]
			if len(rest) == 0 {
				return true // trailing ** matches all remaining segments
			}
			for i := 0; i <= len(name); i++ {
				if segMatch(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, _ := filepath.Match(pat[0], name[0]); !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

func titleFromName(rel string) string {
	base := filepath.Base(rel)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.ReplaceAll(base, "-", " ")
	base = strings.ReplaceAll(base, "_", " ")
	return base
}
