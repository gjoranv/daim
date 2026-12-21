package cache

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/config"
)

var testStart = time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

var testIdentity = Identity{Provider: RepositoryFiles, Repo: "github.com/acme/notes", Subpath: "docs", Include: []string{"*.md"}}

type tester struct {
	t     *testing.T
	store Store
}

func newTester(t *testing.T) *tester {
	store, err := For(t.TempDir(), "notes")
	if err != nil {
		t.Fatal(err)
	}
	return &tester{t: t, store: store}
}

func (c *tester) lock() *Writer {
	c.t.Helper()
	w, err := c.store.Lock()
	if err != nil {
		c.t.Fatal(err)
	}
	return w
}

// publish writes one generation containing the given files and publishes it.
func (c *tester) publish(at time.Time, files ...string) string {
	c.t.Helper()
	w := c.lock()
	defer w.Close()
	g, err := w.NewGeneration(at)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, f := range files {
		if err := g.WriteFile(f, []byte("content of "+f)); err != nil {
			c.t.Fatal(err)
		}
	}
	if err := w.Publish(g, State{Identity: testIdentity, Count: len(files)}, at); err != nil {
		c.t.Fatal(err)
	}
	return g.ID()
}

func (c *tester) current() (*State, string) {
	c.t.Helper()
	state, dir, err := c.store.Current(testIdentity)
	if err != nil {
		c.t.Fatal(err)
	}
	return state, dir
}

func (c *tester) generations() []string {
	c.t.Helper()
	entries, err := os.ReadDir(filepath.Join(c.store.Dir(), generationsDir))
	if err != nil {
		c.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (c *tester) writeState(content string) {
	c.t.Helper()
	if err := os.MkdirAll(c.store.Dir(), 0o755); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.store.Dir(), stateName), []byte(content), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func TestPublishedGenerationIsReadable(t *testing.T) {
	c := newTester(t)
	id := c.publish(testStart, "a.md", "nested/b.md")
	state, dir := c.current()
	if state.Generation != id || !state.RefreshedAt.Equal(testStart) || state.Count != 2 ||
		!slices.Equal(state.Files, []string{"a.md", "nested/b.md"}) {
		t.Fatalf("state = %+v", state)
	}
	data, err := os.ReadFile(filepath.Join(dir, "nested", "b.md"))
	if err != nil || string(data) != "content of nested/b.md" {
		t.Fatalf("read = %q, %v", data, err)
	}
}

func TestUnsynchronizedCacheIsMissing(t *testing.T) {
	c := newTester(t)
	if _, _, err := c.store.Current(testIdentity); !errors.Is(err, ErrMissing) {
		t.Fatalf("err = %v, want ErrMissing", err)
	}
}

func TestSuccessfulEmptyGenerationIsReadable(t *testing.T) {
	c := newTester(t)
	c.publish(testStart)
	state, _ := c.current()
	if state.Count != 0 {
		t.Fatalf("count = %d", state.Count)
	}
}

func TestChangedDeclarationDoesNotReuseContent(t *testing.T) {
	c := newTester(t)
	c.publish(testStart, "a.md")
	changed := testIdentity
	changed.Exclude = []string{"README.md"}
	if _, _, err := c.store.Current(changed); !errors.Is(err, ErrIdentity) {
		t.Fatalf("err = %v, want ErrIdentity", err)
	}
}

func TestIdentityIgnoresDeclarationSpelling(t *testing.T) {
	short := IdentityFor(config.Source{Repo: "Acme/Notes", Content: "files", Subpath: "docs", Include: []string{}})
	long := IdentityFor(config.Source{Repo: "github.com/acme/notes", Content: "files", Subpath: "docs"})
	if !short.Equal(long) {
		t.Fatalf("%+v != %+v", short, long)
	}
	issues := IdentityFor(config.Source{Repo: "github.com/acme/notes", State: "all"})
	if issues.Equal(long) || issues.Provider != Issues {
		t.Fatalf("issue identity %+v", issues)
	}
}

func TestUnusableStateIsAnErrorNotMissing(t *testing.T) {
	for name, content := range map[string]string{
		"invalid JSON":       "{",
		"unknown format":     `{"format": 99, "generation": "g1"}`,
		"escaping path":      `{"format": 1, "generation": "../x"}`,
		"missing generation": `{"format": 1, "generation": "g1", "identity": {"provider": "repository-files", "repo": "github.com/acme/notes", "subpath": "docs", "include": ["*.md"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			c := newTester(t)
			c.writeState(content)
			_, _, err := c.store.Current(testIdentity)
			if err == nil || errors.Is(err, ErrMissing) || errors.Is(err, ErrIdentity) {
				t.Fatalf("err = %v, want unusable cache", err)
			}
		})
	}
}

func TestUnchangedRefreshAdvancesFreshnessOnly(t *testing.T) {
	c := newTester(t)
	id := c.publish(testStart, "a.md")
	state, _ := c.current()
	w := c.lock()
	later := testStart.Add(2 * time.Hour)
	if err := w.Refresh(*state, later); err != nil {
		t.Fatal(err)
	}
	w.Close()
	state, _ = c.current()
	if state.Generation != id || !state.RefreshedAt.Equal(later) {
		t.Fatalf("state = %+v", state)
	}
}

func TestFailedRefreshKeepsPublishedState(t *testing.T) {
	c := newTester(t)
	id := c.publish(testStart, "a.md")
	w := c.lock()
	g, err := w.NewGeneration(testStart.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteFile("partial.md", nil); err != nil {
		t.Fatal(err)
	}
	if err := g.Discard(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	state, _ := c.current()
	if state.Generation != id || !state.RefreshedAt.Equal(testStart) {
		t.Fatalf("state = %+v", state)
	}
	if got := c.generations(); len(got) != 1 || got[0] != id {
		t.Fatalf("generations = %v", got)
	}
}

func TestSupersededGenerationsExpireAfterOneHour(t *testing.T) {
	c := newTester(t)
	first := c.publish(testStart, "a.md")
	second := c.publish(testStart.Add(time.Minute), "a.md")
	if got := c.generations(); len(got) != 2 {
		t.Fatalf("generations = %v, want the superseded one retained", got)
	}
	third := c.publish(testStart.Add(time.Minute+time.Hour), "a.md")
	got := c.generations()
	if len(got) != 2 || got[0] != second || got[1] != third {
		t.Fatalf("generations = %v, want %s expired", got, first)
	}
}

func TestGenerationCapTakesPrecedenceOverRetentionWindow(t *testing.T) {
	c := newTester(t)
	var ids []string
	for i := range maxGenerations + 3 {
		ids = append(ids, c.publish(testStart.Add(time.Duration(i)*time.Second), "a.md"))
	}
	got := c.generations()
	if len(got) != maxGenerations || got[0] != ids[3] || got[len(got)-1] != ids[len(ids)-1] {
		t.Fatalf("generations = %v", got)
	}
	state, _ := c.current()
	if state.Generation != ids[len(ids)-1] || len(state.Superseded) != maxGenerations-1 {
		t.Fatalf("state = %+v", state)
	}
}

func TestPublicationRemovesAbandonedGenerations(t *testing.T) {
	c := newTester(t)
	w := c.lock()
	if _, err := w.NewGeneration(testStart); err != nil {
		t.Fatal(err)
	}
	w.Close()
	id := c.publish(testStart.Add(time.Second), "a.md")
	if got := c.generations(); len(got) != 1 || got[0] != id {
		t.Fatalf("generations = %v", got)
	}
}

func TestConcurrentSyncIsBusy(t *testing.T) {
	c := newTester(t)
	w := c.lock()
	if _, err := c.store.Lock(); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	w.Close()
	c.lock().Close()
}

func TestFreshness(t *testing.T) {
	state := &State{Identity: testIdentity, RefreshedAt: testStart}
	changed := testIdentity
	changed.Subpath = "other"
	if !state.Fresh(testIdentity, testStart.Add(59*time.Minute)) ||
		state.Fresh(testIdentity, testStart.Add(time.Hour)) ||
		state.Fresh(changed, testStart) {
		t.Fatal("freshness must require a matching identity and a refresh within the hour")
	}
}

func TestGenerationRejectsCollisionsAndUnsafePaths(t *testing.T) {
	c := newTester(t)
	w := c.lock()
	defer w.Close()
	g, err := w.NewGeneration(testStart)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Docs/a.md", "README.md"} {
		if err := g.WriteFile(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	var collision *CollisionError
	if err := g.WriteFile("Σ.md", nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"docs/b.md", "readme.md", "ς.md"} {
		if err := g.WriteFile(f, nil); !errors.As(err, &collision) {
			t.Errorf("WriteFile(%q) = %v, want collision", f, err)
		}
	}
	for _, f := range []string{"README.md", "", "/abs.md", "../up.md", "a/../b.md", "a//b.md", "back\\slash.md"} {
		if err := g.WriteFile(f, nil); err == nil || errors.As(err, &collision) {
			t.Errorf("WriteFile(%q) = %v, want rejection", f, err)
		}
	}
}

func TestWorkDirIsEmptyAndRemovedOnClose(t *testing.T) {
	c := newTester(t)
	w := c.lock()
	dir, err := w.WorkDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "leftover"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if again, err := w.WorkDir(); err != nil || again != dir {
		t.Fatalf("WorkDir = %q, %v", again, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("work dir not emptied: %v", entries)
	}
	w.Close()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("work dir survived Close: %v", err)
	}
}

// outside creates a directory outside the cache holding a file that cache
// operations must never remove.
func outside(t *testing.T) (dir, sentinel string) {
	t.Helper()
	dir = t.TempDir()
	sentinel = filepath.Join(dir, workName, "user-data")
	if err := os.MkdirAll(filepath.Dir(sentinel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, sentinel
}

func expectIntact(t *testing.T, sentinel string) {
	t.Helper()
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("file outside the cache was removed: %v", err)
	}
}

func TestSourceNamesCannotLeaveTheCache(t *testing.T) {
	for _, name := range []string{"../victim", "a/b", `a\b`, "..", ".hidden", ""} {
		if _, err := For(t.TempDir(), name); err == nil {
			t.Errorf("For(%q) accepted", name)
		}
	}
}

func TestSymlinkedStoreDirectoryIsRefused(t *testing.T) {
	cacheDir := t.TempDir()
	target, sentinel := outside(t)
	if err := os.MkdirAll(filepath.Join(cacheDir, "sources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(cacheDir, "sources", "notes")); err != nil {
		t.Fatal(err)
	}
	store, err := For(cacheDir, "notes")
	if err != nil {
		t.Fatal(err)
	}
	if w, err := store.Lock(); err == nil {
		w.WorkDir()
		w.Close()
		t.Fatal("Lock accepted a symlinked store directory")
	}
	if _, _, err := store.Current(testIdentity); err == nil || errors.Is(err, ErrMissing) {
		t.Fatalf("Current = %v, want an unusable cache", err)
	}
	expectIntact(t, sentinel)
}

func TestSymlinksInsideTheStoreCannotRedirectRemoval(t *testing.T) {
	c := newTester(t)
	c.publish(testStart, "a.md")
	target, sentinel := outside(t)
	if err := os.Symlink(filepath.Join(target, workName), filepath.Join(c.store.Dir(), workName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(c.store.Dir(), generationsDir, "stray")); err != nil {
		t.Fatal(err)
	}
	w := c.lock()
	if _, err := w.WorkDir(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	c.publish(testStart.Add(time.Second), "a.md")
	expectIntact(t, sentinel)
}

func TestFlushFailureAfterPublicationKeepsTheGeneration(t *testing.T) {
	c := newTester(t)
	c.publish(testStart, "a.md")
	w := c.lock()
	defer w.Close()
	g, err := w.NewGeneration(testStart.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteFile("b.md", nil); err != nil {
		t.Fatal(err)
	}
	original := syncDirectory
	syncDirectory = func(root *os.Root, name string) error {
		if root == w.root {
			return errors.New("flush failed")
		}
		return original(root, name)
	}
	defer func() { syncDirectory = original }()
	if err := w.Publish(g, State{Identity: testIdentity, Count: 1}, testStart.Add(time.Second)); err == nil ||
		!strings.Contains(err.Error(), "is published") {
		t.Fatalf("Publish = %v, want a published-but-unflushed error", err)
	}
	state, dir := c.current()
	if state.Generation != g.ID() {
		t.Fatalf("state names %s, want %s", state.Generation, g.ID())
	}
	if _, err := os.Stat(filepath.Join(dir, "b.md")); err != nil {
		t.Fatalf("published generation was discarded: %v", err)
	}
}

func TestFailureBeforePublicationDiscardsTheGeneration(t *testing.T) {
	c := newTester(t)
	id := c.publish(testStart, "a.md")
	w := c.lock()
	defer w.Close()
	g, err := w.NewGeneration(testStart.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	original := syncDirectory
	syncDirectory = func(*os.Root, string) error { return errors.New("flush failed") }
	err = w.Publish(g, State{Identity: testIdentity}, testStart.Add(time.Second))
	syncDirectory = original
	if err == nil || strings.Contains(err.Error(), "is published") {
		t.Fatalf("Publish = %v, want an unpublished failure", err)
	}
	if got := c.generations(); len(got) != 1 || got[0] != id {
		t.Fatalf("generations = %v", got)
	}
}

// Paths that differ only by Unicode normalization are one name on macOS. The
// generation creates each directory and file exclusively, so the second
// spelling fails instead of merging into the first.
func TestNormalizationVariantsCannotMergeOnMacOS(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS filesystems ignore normalization differences")
	}
	for name, pair := range map[string][2]string{
		"file":      {"café.md", "café.md"},
		"directory": {"café/a.md", "café/b.md"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTester(t)
			w := c.lock()
			defer w.Close()
			g, err := w.NewGeneration(testStart)
			if err != nil {
				t.Fatal(err)
			}
			if err := g.WriteFile(pair[0], nil); err != nil {
				t.Fatal(err)
			}
			if err := g.WriteFile(pair[1], nil); err == nil {
				t.Fatalf("%q merged into %q", pair[1], pair[0])
			}
		})
	}
}

// A published generation is usable only while it holds exactly the regular
// files it was published with.
func TestDamagedGenerationsAreUnusable(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, dir string){
		"removed file": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "nested", "b.md")); err != nil {
				t.Fatal(err)
			}
		},
		"renamed file with the same count": func(t *testing.T, dir string) {
			if err := os.Rename(filepath.Join(dir, "a.md"), filepath.Join(dir, "a.txt")); err != nil {
				t.Fatal(err)
			}
		},
		"unreadable file": func(t *testing.T, dir string) {
			if os.Getuid() == 0 {
				t.Skip("permissions do not restrict root")
			}
			if err := os.Chmod(filepath.Join(dir, "a.md"), 0); err != nil {
				t.Fatal(err)
			}
		},
		"added file": func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "extra.md"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"injected link": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "a.md")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), filepath.Join(dir, "a.md")); err != nil {
				t.Fatal(err)
			}
		},
		"removed generation": func(t *testing.T, dir string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTester(t)
			c.publish(testStart, "a.md", "nested/b.md")
			_, dir := c.current()
			damage(t, dir)
			if _, err := c.store.Open(testIdentity); err == nil || errors.Is(err, ErrMissing) || c.store.Usable(testIdentity) {
				t.Fatalf("Open = %v, want a damaged cache", err)
			}
		})
	}
}

// A pinned snapshot keeps reading the directory it verified, even if its path
// is later replaced by a link elsewhere.
func TestSnapshotHandleIgnoresAReplacedPath(t *testing.T) {
	c := newTester(t)
	c.publish(testStart, "a.md")
	snapshot, err := c.store.Open(testIdentity)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Root.Close()
	outside, _ := outside(t)
	if err := os.Rename(snapshot.Dir, snapshot.Dir+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, snapshot.Dir); err != nil {
		t.Fatal(err)
	}
	data, err := snapshot.Root.ReadFile("a.md")
	if err != nil || string(data) != "content of a.md" {
		t.Fatalf("read through the pinned handle = %q, %v", data, err)
	}
}

func TestDefaultCacheDirIsExpanded(t *testing.T) {
	store, err := For(config.DefaultCacheDir, "notes")
	if err != nil || strings.HasPrefix(store.Dir(), "~") || store.Dir() != filepath.Join(config.ExpandHome(config.DefaultCacheDir), "sources", "notes") {
		t.Fatalf("store dir = %q, %v", store.Dir(), err)
	}
}

// A cache written before file lists were recorded no longer verifies, so the
// next sync replaces it.
func TestEarlierFormatIsReplaced(t *testing.T) {
	c := newTester(t)
	c.writeState(`{"format": 1, "generation": "g1"}`)
	if _, err := c.store.Open(testIdentity); err == nil || errors.Is(err, ErrMissing) || c.store.Usable(testIdentity) {
		t.Fatalf("Open = %v, want an unusable cache", err)
	}
}

// A damaged file list cannot vouch for a generation: it must be sorted,
// distinct, clean, and match the recorded count.
func TestInconsistentFileListsAreRejected(t *testing.T) {
	for name, files := range map[string][]string{
		"repeated path":  {"a.md", "a.md"},
		"unsorted":       {"nested/b.md", "a.md"},
		"escaping path":  {"../a.md", "nested/b.md"},
		"count mismatch": {"a.md"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTester(t)
			c.publish(testStart, "a.md", "nested/b.md")
			state, _ := c.current()
			state.Files = files
			state.Count = 2
			data, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			c.writeState(string(data))
			if _, err := c.store.Open(testIdentity); err == nil || c.store.Usable(testIdentity) {
				t.Fatalf("Open = %v, want an inconsistent file list rejected", err)
			}
		})
	}
}

// The file list is JSON, so a name that is not valid UTF-8 is refused before
// it can publish a generation that never verifies. Some filesystems refuse
// such names themselves; the check must not depend on that.
func TestNonUTF8PathsAreRefused(t *testing.T) {
	c := newTester(t)
	w := c.lock()
	defer w.Close()
	g, err := w.NewGeneration(testStart)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteFile("entry-\xff.md", nil); err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
		t.Fatalf("WriteFile = %v, want a UTF-8 refusal", err)
	}
}
