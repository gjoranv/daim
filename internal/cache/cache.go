// Package cache stores complete, validated generations of remotely acquired
// source content. Each cached source owns one directory. Replacing its state
// file publishes a generation, so a reader that loads the state once never sees
// a mix of generations, and a failed refresh leaves the last published one in
// place. Fetching belongs to the providers; this package only stores.
package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/config"
)

const (
	// RefreshInterval measures successful complete refreshes, not attempts.
	RefreshInterval = time.Hour
	// retentionWindow keeps a superseded generation readable after a newer one
	// is published, unless the generation cap requires removing it earlier.
	retentionWindow = time.Hour
	// maxGenerations caps published generations per source, including the
	// current one. It takes precedence over retentionWindow.
	maxGenerations = 10

	// formatVersion 2 records each generation's file list. A cache in an
	// earlier format no longer verifies and is replaced by the next sync.
	formatVersion  = 2
	stateName      = "state.json"
	lockName       = "lock"
	generationsDir = "generations"
	workName       = "work"
	stateTempGlob  = ".state-*.tmp"
)

var (
	// ErrMissing means the source has no successful synchronization.
	ErrMissing = errors.New("cache has not been synchronized")
	// ErrIdentity means the published content was acquired for a different
	// declaration, so it may not match the configured scope.
	ErrIdentity = errors.New("cache was synchronized for a different source declaration")
	// ErrBusy means another sync currently holds the source's lock.
	ErrBusy = errors.New("another sync is refreshing this source")
)

type Provider string

const (
	RepositoryFiles Provider = "repository-files"
	Issues          Provider = "issues"
)

// Identity is the part of a declaration that determines cached content. A
// published generation is only valid for the identity it was acquired with.
type Identity struct {
	Provider Provider `json:"provider"`
	Repo     string   `json:"repo"`
	Subpath  string   `json:"subpath,omitempty"`
	Include  []string `json:"include,omitempty"`
	Exclude  []string `json:"exclude,omitempty"`
	State    string   `json:"state,omitempty"`
}

// IdentityFor derives the cache identity of a cached declaration. The
// repository uses its canonical form, so respelling a declaration does not
// discard content; issue IDs keep the configured spelling at read time.
func IdentityFor(sc config.Source) Identity {
	repo := sc.Repo
	if parsed, err := config.ParseRepository(sc.Repo); err == nil {
		repo = parsed.Canonical()
	}
	if sc.IsRepositoryFiles() {
		return Identity{Provider: RepositoryFiles, Repo: repo, Subpath: sc.Subpath, Include: sc.Include, Exclude: sc.Exclude}
	}
	return Identity{Provider: Issues, Repo: repo, State: sc.State}
}

// Equal treats absent and empty filter lists as the same declaration.
func (a Identity) Equal(b Identity) bool {
	return a.Provider == b.Provider && a.Repo == b.Repo && a.Subpath == b.Subpath && a.State == b.State &&
		slices.Equal(a.Include, b.Include) && slices.Equal(a.Exclude, b.Exclude)
}

// Superseded records when a generation stopped being current, which starts its
// retention window.
type Superseded struct {
	Generation   string    `json:"generation"`
	SupersededAt time.Time `json:"superseded_at"`
}

// State is the published record of a source's cache.
type State struct {
	Format     int      `json:"format"`
	Identity   Identity `json:"identity"`
	Generation string   `json:"generation"`
	// Commit and Tree identify repository content; ListingHash identifies an
	// issue listing. Unchanged content refreshes without a new generation.
	Commit      string `json:"commit,omitempty"`
	Tree        string `json:"tree,omitempty"`
	ListingHash string `json:"listing_hash,omitempty"`
	// Count is the number of materialized files or issues, and Files their
	// sorted relative paths; publication records both from the generation.
	Count       int          `json:"count"`
	Files       []string     `json:"files"`
	RefreshedAt time.Time    `json:"refreshed_at"`
	Superseded  []Superseded `json:"superseded,omitempty"`
}

// Fresh reports whether a sync may skip this source without --force.
func (s *State) Fresh(id Identity, now time.Time) bool {
	return s.Identity.Equal(id) && now.Sub(s.RefreshedAt) < RefreshInterval
}

// Store is one source's cache directory.
type Store struct {
	cacheDir, name string
}

// For returns the store of a named source. A name that is not a single plain
// path segment cannot address a cache directory, because it could reach
// outside the cache. A leading ~ in cacheDir is expanded, so
// config.DefaultCacheDir can be passed as it is.
func For(cacheDir, sourceName string) (Store, error) {
	if !validSegment(sourceName) {
		return Store{}, fmt.Errorf("source name %q cannot name a cache directory; use a name without path separators that does not start with a dot", sourceName)
	}
	return Store{cacheDir: config.ExpandHome(cacheDir), name: sourceName}, nil
}

// Dir is the store's location, for display and for read paths.
func (s Store) Dir() string { return filepath.Join(s.cacheDir, "sources", s.name) }

// GenerationPath is the read location of a published generation.
func (s Store) GenerationPath(generation string) string {
	return filepath.Join(s.Dir(), generationsDir, generation)
}

// open returns a handle on the store directory after verifying that each
// directory below the configured cache directory is a real directory, not a
// symlink. Every later create, rename, and removal goes through the handle,
// which cannot reach outside the store.
func (s Store) open(create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
			return nil, err
		}
	}
	dir, err := os.OpenRoot(s.cacheDir)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"sources", s.name} {
		child, err := childDir(dir, name, create)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = child
	}
	return dir, nil
}

// childDir opens a direct subdirectory, creating it when asked. A symlink or
// other non-directory is refused, and the opened directory must be the one
// that was inspected.
func childDir(parent *os.Root, name string, create bool) (*os.Root, error) {
	before, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) && create {
		if err := parent.Mkdir(name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		before, err = parent.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("cache path %s is not a directory", filepath.Join(parent.Name(), name))
	}
	child, err := openDirectory(parent, name)
	if err != nil {
		return nil, err
	}
	after, err := child.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		child.Close()
		return nil, fmt.Errorf("cache path %s changed while opening it", filepath.Join(parent.Name(), name))
	}
	return child, nil
}

// openDirectory opens a child directory without blocking. Root opens the last
// component of a path like any file, so a FIFO swapped in after the caller's
// check would block until a writer appears; as an intermediate component
// followed by "." it is opened with O_DIRECTORY and a FIFO fails at once.
func openDirectory(parent *os.Root, name string) (*os.Root, error) {
	return parent.OpenRoot(name + "/.")
}

// Load reads the published state. ErrMissing means there is none; any other
// error means the state cannot be trusted.
func (s Store) Load() (*State, error) {
	root, err := s.open(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, fmt.Errorf("open cache: %w", err)
	}
	defer root.Close()
	return load(root)
}

func load(root *os.Root) (*State, error) {
	data, err := root.ReadFile(stateName)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, fmt.Errorf("read cache state: %w", err)
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("parse cache state: %w", err)
	}
	if state.Format != formatVersion {
		return nil, fmt.Errorf("unsupported cache format %d", state.Format)
	}
	if !validSegment(state.Generation) {
		return nil, fmt.Errorf("cache state names invalid generation %q", state.Generation)
	}
	if err := validFileList(state.Files, state.Count); err != nil {
		return nil, err
	}
	return &state, nil
}

// validFileList accepts only a sorted list of distinct, clean relative paths
// that matches the recorded count, so a damaged list cannot make an
// incomplete generation pass verification.
func validFileList(files []string, count int) error {
	if len(files) != count {
		return fmt.Errorf("cache state lists %d files but recorded %d", len(files), count)
	}
	for i, file := range files {
		if file == "" || path.IsAbs(file) || path.Clean(file) != file || file == ".." || strings.HasPrefix(file, "../") {
			return fmt.Errorf("cache state lists an invalid path %q", file)
		}
		if i > 0 && files[i-1] >= file {
			return fmt.Errorf("cache state file list is not sorted and distinct at %q", file)
		}
	}
	return nil
}

// Snapshot is a published generation pinned for one command. Root is a
// handle on the verified generation directory; reading through it, rather
// than through Dir, keeps a later replacement of the path from redirecting
// reads. Dir is for display and for paths given to skills.
type Snapshot struct {
	State *State
	Dir   string
	Root  *os.Root
}

// Verify checks that the generation still holds exactly the regular files it
// was published with, under the same paths, and that each can be opened, so a
// removed, renamed, unreadable, or injected file reads as a damaged cache
// rather than as missing content.
func (s *Snapshot) Verify() error {
	var files []string
	if err := listFiles(s.Root, "", &files); err != nil {
		return err
	}
	sort.Strings(files)
	if slices.Equal(files, s.State.Files) {
		return nil
	}
	for _, path := range s.State.Files {
		if !slices.Contains(files, path) {
			return fmt.Errorf("published generation is missing %q", path)
		}
	}
	for _, path := range files {
		if !slices.Contains(s.State.Files, path) {
			return fmt.Errorf("published generation has an unexpected file %q", path)
		}
	}
	return errors.New("published generation does not hold the files it was published with")
}

// listFiles collects the regular files below a verified directory handle. It
// descends only through child directories opened by childDir, so neither a
// replaced directory nor a replaced file can redirect or stall the walk.
func listFiles(dir *os.Root, rel string, files *[]string) error {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, d := range entries {
		path := d.Name()
		if rel != "" {
			path = rel + "/" + d.Name()
		}
		switch {
		case d.IsDir():
			child, err := childDir(dir, d.Name(), false)
			if err != nil {
				return err
			}
			err = listFiles(child, path, files)
			child.Close()
			if err != nil {
				return err
			}
		case !d.Type().IsRegular():
			return fmt.Errorf("published generation has an unexpected entry %q", path)
		default:
			if err := openListedFile(dir, d); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			*files = append(*files, path)
		}
	}
	return nil
}

// openListedFile proves that a listed file can still be read. The open does
// not block or follow a link, and the opened object must be the regular file
// that was listed, so a replacement cannot stall or satisfy verification.
func openListedFile(dir *os.Root, d fs.DirEntry) error {
	listed, err := d.Info()
	if err != nil {
		return err
	}
	file, err := dir.OpenFile(d.Name(), os.O_RDONLY|nonblockOpenFlag|syscallNoFollow, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(listed, opened) {
		return fmt.Errorf("published file %q changed while it was verified", d.Name())
	}
	return nil
}

// Open pins and verifies the published generation for one command. It returns
// ErrMissing, ErrIdentity, or an error describing an unusable cache. The
// caller owns the returned handle.
func (s Store) Open(id Identity) (*Snapshot, error) {
	root, err := s.open(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, fmt.Errorf("open cache: %w", err)
	}
	defer root.Close()
	state, err := load(root)
	if err != nil {
		return nil, err
	}
	if !state.Identity.Equal(id) {
		return nil, ErrIdentity
	}
	generations, err := childDir(root, generationsDir, false)
	if err != nil {
		return nil, fmt.Errorf("published generation: %w", err)
	}
	defer generations.Close()
	generation, err := childDir(generations, state.Generation, false)
	if err != nil {
		return nil, fmt.Errorf("published generation: %w", err)
	}
	snapshot := &Snapshot{State: state, Dir: s.GenerationPath(state.Generation), Root: generation}
	if err := snapshot.Verify(); err != nil {
		generation.Close()
		return nil, err
	}
	return snapshot, nil
}

// Current verifies the published generation and returns its state and path.
func (s Store) Current(id Identity) (*State, string, error) {
	snapshot, err := s.Open(id)
	if err != nil {
		return nil, "", err
	}
	snapshot.Root.Close()
	return snapshot.State, snapshot.Dir, nil
}

// Usable reports whether the store holds a verified generation for the
// identity, which refreshes rely on before reusing it.
func (s Store) Usable(id Identity) bool {
	_, _, err := s.Current(id)
	return err == nil
}

// Writer holds a source's lock. Only a writer creates, publishes, or removes
// generations, so cleanup never races another sync.
type Writer struct {
	store       Store
	root        *os.Root
	generations *os.Root
	lock        *os.File
}

// Lock acquires the source's lock without waiting. It returns ErrBusy when
// another sync holds it.
func (s Store) Lock() (*Writer, error) {
	root, err := s.open(true)
	if err != nil {
		return nil, err
	}
	lock, err := root.OpenFile(lockName, os.O_CREATE|os.O_RDWR|syscallNoFollow, 0o600)
	if err == nil {
		err = lockFile(lock)
	}
	if err != nil {
		if lock != nil {
			lock.Close()
		}
		root.Close()
		return nil, err
	}
	generations, err := childDir(root, generationsDir, true)
	if err != nil {
		lock.Close()
		root.Close()
		return nil, err
	}
	return &Writer{store: s, root: root, generations: generations, lock: lock}, nil
}

// Close removes the transport working directory and releases the lock.
func (w *Writer) Close() error {
	w.root.RemoveAll(workName)
	w.generations.Close()
	w.root.Close()
	return w.lock.Close()
}

// WorkDir returns an empty directory for a provider's transport data. Only
// the lock holder uses it, so leftover content is from an interrupted sync. It
// is separate from generations, never exposed to readers, and removed by Close.
func (w *Writer) WorkDir() (string, error) {
	if err := w.root.RemoveAll(workName); err != nil {
		return "", err
	}
	if err := w.root.Mkdir(workName, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(w.store.Dir(), workName), nil
}

// NewGeneration creates an empty, unpublished generation. Discard it when the
// refresh fails before publication; an abandoned one is removed by a later
// publication.
func (w *Writer) NewGeneration(now time.Time) (*Generation, error) {
	id := now.UTC().Format("20060102T150405Z") + "-" + randomSuffix()
	if err := w.generations.Mkdir(id, 0o755); err != nil {
		return nil, err
	}
	root, err := childDir(w.generations, id, false)
	if err != nil {
		return nil, err
	}
	return &Generation{id: id, root: root, parent: w.generations, names: map[string]string{}, dirs: []string{"."}}, nil
}

// Publish makes a complete generation current and takes ownership of it. A
// failure before the state is replaced discards the generation; once the state
// names it, nothing discards it. The previous generation starts its retention
// window, and cleanup then enforces the retention rules. Cleanup is best
// effort: a failed removal is retried by the next publication.
func (w *Writer) Publish(g *Generation, next State, now time.Time) error {
	if err := g.seal(); err != nil {
		g.Discard()
		return err
	}
	var superseded []Superseded
	if previous, err := load(w.root); err == nil {
		superseded = previous.Superseded
		if previous.Generation != g.id {
			superseded = append(superseded, Superseded{Generation: previous.Generation, SupersededAt: now})
		}
	}
	next.Generation = g.id
	next.Files = g.written()
	next.Count = len(next.Files)
	next.RefreshedAt = now
	next.Superseded = retain(superseded, now)
	replaced, err := w.writeState(next)
	if !replaced {
		g.Discard()
		return err
	}
	g.root.Close()
	if err != nil {
		return fmt.Errorf("generation %s is published, but flushing the cache state failed: %w", g.id, err)
	}
	w.cleanup(next)
	return nil
}

// Refresh records a complete refresh whose content matched the published
// generation. It advances freshness without creating a generation.
func (w *Writer) Refresh(next State, now time.Time) error {
	next.RefreshedAt = now
	_, err := w.writeState(next)
	return err
}

// retain applies the time window and then the generation cap, which leaves
// room for the current generation.
func retain(superseded []Superseded, now time.Time) []Superseded {
	var kept []Superseded
	for _, s := range superseded {
		if now.Sub(s.SupersededAt) < retentionWindow {
			kept = append(kept, s)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].SupersededAt.Before(kept[j].SupersededAt) })
	if excess := len(kept) - (maxGenerations - 1); excess > 0 {
		kept = kept[excess:]
	}
	return kept
}

// cleanup removes every generation the state no longer references, including
// abandoned unpublished ones, and stray temporary state files.
func (w *Writer) cleanup(state State) {
	keep := map[string]bool{state.Generation: true}
	for _, s := range state.Superseded {
		keep[s.Generation] = true
	}
	entries, err := fs.ReadDir(w.generations.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			w.generations.RemoveAll(e.Name())
		}
	}
	if stale, err := fs.Glob(w.root.FS(), stateTempGlob); err == nil {
		for _, name := range stale {
			w.root.Remove(name)
		}
	}
}

// writeState replaces the state file atomically. replaced reports whether the
// new state became visible; an error after that only concerns durability.
func (w *Writer) writeState(state State) (replaced bool, err error) {
	state.Format = formatVersion
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return false, err
	}
	temp := strings.Replace(stateTempGlob, "*", randomSuffix(), 1)
	file, err := w.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscallNoFollow, 0o644)
	if err != nil {
		return false, err
	}
	defer w.root.Remove(temp)
	if _, err := file.Write(append(data, '\n')); err != nil {
		file.Close()
		return false, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return false, err
	}
	if err := file.Close(); err != nil {
		return false, err
	}
	if err := w.root.Rename(temp, stateName); err != nil {
		return false, err
	}
	return true, syncDirectory(w.root, ".")
}

// validSegment accepts a single plain path segment, so neither configuration
// nor corrupt state can direct cache access outside its directory.
func validSegment(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/\\\x00") && !strings.HasPrefix(name, ".")
}

// syncDirectory flushes a directory inside a root. Tests replace it to
// simulate a flush failure after publication.
var syncDirectory = func(root *os.Root, name string) error {
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
