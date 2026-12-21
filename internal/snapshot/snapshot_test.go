package snapshot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
)

var testStart = time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

// symlink marks fixture content that is committed as a symbolic link.
const symlink = "->"

// tester serves a fixture repository over file:// and acquires one source
// from it into a temporary cache.
type tester struct {
	t        *testing.T
	remote   string
	cacheDir string
	source   config.Source
	commits  []string
}

func newTester(t *testing.T, sc config.Source) *tester {
	t.Helper()
	dir := t.TempDir()
	c := &tester{t: t, remote: filepath.Join(dir, "remote.git"), cacheDir: filepath.Join(dir, "cache"), source: sc}
	run(t, "", nil, "init", "-q", "--bare", c.remote)
	for _, setting := range [][2]string{{"uploadpack.allowFilter", "true"}, {"uploadpack.allowAnySHA1InWant", "true"}} {
		c.git("", nil, "config", setting[0], setting[1])
	}
	c.git("", nil, "symbolic-ref", "HEAD", "refs/heads/main")
	c.useRemotes("file://" + c.remote)
	return c
}

func docsSource() config.Source {
	return config.Source{Name: "docs", Audience: "team", Role: "docs", Repo: "github.com/acme/product",
		Content: "files", Subpath: "docs", Include: []string{"*.md"}}
}

func bundleSource() config.Source {
	return config.Source{Name: "common", Audience: "team", Role: "bundle", Repo: "github.com/acme/common",
		Content: "files", Exclude: []string{"README.md"}}
}

func (c *tester) useRemotes(urls ...string) {
	original := remotes
	remotes = func(config.RepositoryIdentity) []string { return urls }
	c.t.Cleanup(func() { remotes = original })
}

func (c *tester) git(stdin string, env []string, args ...string) string {
	c.t.Helper()
	return run(c.t, stdin, env, append([]string{"-C", c.remote}, args...)...)
}

func run(t *testing.T, stdin string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit makes the given files the complete content of the default branch.
func (c *tester) commit(files map[string]string) {
	c.t.Helper()
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(c.t.TempDir(), "index")}
	for path, content := range files {
		mode := "100644"
		if target, ok := strings.CutPrefix(content, symlink); ok {
			mode, content = "120000", target
		}
		sha := c.git(content, nil, "hash-object", "-w", "--stdin")
		c.git("", index, "update-index", "--add", "--cacheinfo", mode+","+sha+","+path)
	}
	args := []string{"commit-tree", c.git("", index, "write-tree"), "-m", "fixture"}
	if len(c.commits) > 0 {
		args = append(args, "-p", c.commits[len(c.commits)-1])
	}
	commit := c.git("", nil, args...)
	c.git("", nil, "update-ref", "refs/heads/main", commit)
	c.commits = append(c.commits, commit)
}

func (c *tester) acquire(at time.Time, force bool) Result {
	c.t.Helper()
	return Acquire(context.Background(), c.cacheDir, c.source, force, at)
}

func (c *tester) mustAcquire(at time.Time, force bool, want cache.Outcome) Result {
	c.t.Helper()
	r := c.acquire(at, force)
	if r.Outcome != want || r.Err != nil {
		c.t.Fatalf("outcome = %s, err = %v, want %s", r.Outcome, r.Err, want)
	}
	return r
}

func (c *tester) store() cache.Store {
	c.t.Helper()
	store, err := cache.For(c.cacheDir, c.source.Name)
	if err != nil {
		c.t.Fatal(err)
	}
	return store
}

// acquireHeld runs one refresh while the test holds the lock, so the transport
// repository can be inspected before Close removes it.
func (c *tester) acquireHeld(inspect func(Result, string)) {
	c.t.Helper()
	store := c.store()
	w, err := store.Lock()
	if err != nil {
		c.t.Fatal(err)
	}
	defer w.Close()
	work, err := w.WorkDir()
	if err != nil {
		c.t.Fatal(err)
	}
	repo, _ := config.ParseRepository(c.source.Repo)
	inspect(acquireLocked(context.Background(), w, store, work, c.source, repo, false, testStart), work)
}

// objects counts the transport repository's objects by type and lists its blobs.
func objects(t *testing.T, work string) (map[string]int, []string) {
	t.Helper()
	inventory := run(t, "", []string{"GIT_NO_LAZY_FETCH=1"}, "-C", work, "cat-file", "--batch-all-objects",
		"--batch-check=%(objecttype) %(objectname)")
	counts := map[string]int{}
	var blobs []string
	for _, line := range strings.Split(inventory, "\n") {
		kind, name, _ := strings.Cut(line, " ")
		if !slices.Contains([]string{"commit", "tree", "blob", "tag"}, kind) {
			continue // Git's warnings share the combined output.
		}
		counts[kind]++
		if kind == "blob" {
			blobs = append(blobs, name)
		}
	}
	sort.Strings(blobs)
	return counts, blobs
}

func (c *tester) current() (*cache.State, string) {
	c.t.Helper()
	state, dir, err := c.store().Current(cache.IdentityFor(c.source))
	if err != nil {
		c.t.Fatal(err)
	}
	return state, dir
}

// files lists the published generation's regular files.
func (c *tester) files() []string {
	c.t.Helper()
	_, dir := c.current()
	var files []string
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			c.t.Fatal(err)
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files
}

func (c *tester) expectFiles(want ...string) {
	c.t.Helper()
	got := c.files()
	sort.Strings(want)
	if !slices.Equal(got, want) {
		c.t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestRepositoryRootScopeKeepsContractFiles(t *testing.T) {
	c := newTester(t, bundleSource())
	c.commit(map[string]string{
		"README.md": "readme", "index.md": "index", "routing-taxonomy.md": "routing", "daim.yaml": "entry_types: []",
		"net/tls.md": "entry", ".github/workflow.yml": "ci",
	})
	r := c.mustAcquire(testStart, false, cache.Published)
	if r.Commit != c.commits[0] || r.Files != 4 {
		t.Fatalf("result = %+v", r)
	}
	c.expectFiles("daim.yaml", "index.md", "net/tls.md", "routing-taxonomy.md")
}

func TestSubpathScopeDownloadsOnlySelectedObjects(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{
		"docs/guide.md": "guide", "docs/nested/deep.md": "deep", "docs/diagram.png": "png",
		"docs/alias.md": symlink + "guide.md", "docs/source": symlink + "../src",
		"src/main/Large.java": strings.Repeat("x", 4096), "README.md": "readme",
	})
	c.acquireHeld(func(r Result, work string) {
		if r.Outcome != cache.Published || !slices.Equal(r.Rejected, []string{"alias.md"}) {
			t.Fatalf("result = %+v", r)
		}
		// The transport repository holds only the commit, the trees on the path
		// to the scope and inside it, and the selected blobs.
		counts, blobs := objects(t, work)
		want := []string{
			c.git("", nil, "rev-parse", "main:docs/guide.md"),
			c.git("", nil, "rev-parse", "main:docs/nested/deep.md"),
		}
		sort.Strings(want)
		if !slices.Equal(blobs, want) || counts["commit"] != 1 || counts["tree"] != 3 {
			t.Fatalf("transport objects = %v, blobs = %v", counts, blobs)
		}
	})
	c.expectFiles("guide.md", "nested/deep.md")
}

func TestUnchangedScopeAdvancesFreshnessOnly(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide", "src/a.java": "a"})
	c.mustAcquire(testStart, false, cache.Published)
	before, _ := c.current()
	c.commit(map[string]string{"docs/guide.md": "guide", "src/a.java": "changed"})
	later := testStart.Add(2 * time.Hour)
	c.mustAcquire(later, false, cache.Unchanged)
	after, _ := c.current()
	if after.Generation != before.Generation || after.Commit != c.commits[1] || !after.RefreshedAt.Equal(later) {
		t.Fatalf("state = %+v", after)
	}
}

func TestChangedScopePublishesWithDeletions(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide", "docs/old.md": "old"})
	c.mustAcquire(testStart, false, cache.Published)
	c.commit(map[string]string{"docs/guide.md": "revised", "docs/new.md": "new"})
	c.mustAcquire(testStart.Add(2*time.Hour), false, cache.Published)
	c.expectFiles("guide.md", "new.md")
	_, dir := c.current()
	if data, _ := os.ReadFile(filepath.Join(dir, "guide.md")); string(data) != "revised\n" && string(data) != "revised" {
		t.Fatalf("guide.md = %q", data)
	}
}

func TestFreshSourceIsNotFetchedAndFailedRefreshKeepsState(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide"})
	c.mustAcquire(testStart, false, cache.Published)
	before, _ := c.current()
	c.useRemotes("file://" + filepath.Join(t.TempDir(), "absent.git"))
	c.mustAcquire(testStart.Add(30*time.Minute), false, cache.Fresh)
	if r := c.acquire(testStart.Add(30*time.Minute), true); r.Outcome != cache.Failed || r.Err == nil {
		t.Fatalf("forced refresh = %+v, want failure", r)
	}
	after, _ := c.current()
	if after.Generation != before.Generation || !after.RefreshedAt.Equal(testStart) {
		t.Fatalf("state after failure = %+v", after)
	}
}

func TestForcedRefreshPublishesUnchangedScope(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide"})
	c.mustAcquire(testStart, false, cache.Published)
	before, _ := c.current()
	c.mustAcquire(testStart.Add(time.Minute), true, cache.Published)
	after, _ := c.current()
	if after.Generation == before.Generation {
		t.Fatal("forced refresh reused the generation")
	}
}

func TestChangedDeclarationIsRefetched(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide", "docs/drafts/wip.md": "wip"})
	c.mustAcquire(testStart, false, cache.Published)
	c.source.Exclude = []string{"drafts/**"}
	c.mustAcquire(testStart.Add(time.Minute), false, cache.Published)
	c.expectFiles("guide.md")
}

func TestSubpathMustBeADirectory(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"symlink": {"docs": symlink + "private", "private/secret.md": "secret"},
		"file":    {"docs": "not a directory"},
		"absent":  {"other/guide.md": "guide"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTester(t, docsSource())
			c.commit(files)
			r := c.acquire(testStart, false)
			if r.Outcome != cache.Failed || r.Err == nil || !strings.Contains(r.Err.Error(), `subpath "docs"`) {
				t.Fatalf("result = %+v", r)
			}
			if _, err := c.store().Load(); !errors.Is(err, cache.ErrMissing) {
				t.Fatalf("state after failure: %v", err)
			}
		})
	}
}

func TestSecondRemoteIsTriedWhenFirstFails(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide"})
	absent := "file://" + filepath.Join(t.TempDir(), "absent.git")
	c.useRemotes(absent, "file://"+c.remote)
	c.mustAcquire(testStart, false, cache.Published)

	c.useRemotes(absent, absent+"2")
	r := c.acquire(testStart, true)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "absent.git:") || !strings.Contains(r.Err.Error(), "absent.git2:") {
		t.Fatalf("result = %+v, want both remotes reported", r)
	}
}

func TestCaseCollisionFailsRefresh(t *testing.T) {
	c := newTester(t, bundleSource())
	c.commit(map[string]string{"Net/a.md": "a", "net/b.md": "b"})
	r := c.acquire(testStart, false)
	var collision *cache.CollisionError
	if r.Outcome != cache.Failed || !errors.As(r.Err, &collision) {
		t.Fatalf("result = %+v", r)
	}
}

// fakeSSH installs an ssh replacement that records its arguments and whether a
// terminal was available, then fails like a rejected key, or hangs when
// asked to. It isolates the test from the user's Git and SSH configuration.
// The terminal check only has force when the tests run from a terminal; the
// timeout test covers the detached session independently, because killing the
// process group reaches the hung ssh only when Git leads its own group.
func fakeSSH(t *testing.T, hang bool) (dir, log string) {
	t.Helper()
	dir = t.TempDir()
	log = filepath.Join(dir, "ssh.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + log + "\n" +
		"if (: </dev/tty) 2>/dev/null; then echo terminal >> " + log + "; fi\n"
	if hang {
		script += "echo $$ > " + log + ".pid\nexec sleep 30\n"
	}
	script += "echo 'Permission denied (publickey).' >&2\nexit 255\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")
	return dir, log
}

func (c *tester) useSSHFallback() {
	c.useRemotes("file://"+filepath.Join(c.t.TempDir(), "absent.git"), "git@example.invalid:acme/product.git")
}

func readLog(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("ssh was not invoked: %v", err)
	}
	return string(data)
}

func TestSSHFallbackRunsInBatchModeWithoutTerminal(t *testing.T) {
	_, log := fakeSSH(t, false)
	c := newTester(t, docsSource())
	c.useSSHFallback()
	r := c.acquire(testStart, false)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "Permission denied (publickey)") {
		t.Fatalf("result = %+v", r)
	}
	got := readLog(t, log)
	if !strings.Contains(got, "BatchMode=yes") || strings.Contains(got, "terminal") {
		t.Fatalf("ssh invocation:\n%s", got)
	}
}

func TestConfiguredSSHCommandIsKeptWithoutTerminal(t *testing.T) {
	dir, log := fakeSSH(t, false)
	t.Setenv("GIT_SSH_COMMAND", filepath.Join(dir, "ssh"))
	c := newTester(t, docsSource())
	c.useSSHFallback()
	if r := c.acquire(testStart, false); r.Outcome != cache.Failed {
		t.Fatalf("result = %+v", r)
	}
	got := readLog(t, log)
	if strings.Contains(got, "BatchMode") || strings.Contains(got, "terminal") {
		t.Fatalf("ssh invocation:\n%s", got)
	}
}

// expectKilled waits for the hung fake ssh to disappear, which proves that
// stopping Git reached its whole process group.
func expectKilled(t *testing.T, log string) {
	t.Helper()
	pid, err := os.ReadFile(log + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("hung ssh process %s survived", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestHungRemoteTimesOutAndIsKilled(t *testing.T) {
	_, log := fakeSSH(t, true)
	original := commandTimeout
	// Long enough for Git to start the fake ssh under load.
	commandTimeout = 2 * time.Second
	t.Cleanup(func() { commandTimeout = original })
	c := newTester(t, docsSource())
	c.useSSHFallback()
	started := time.Now()
	r := c.acquire(testStart, false)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "timed out") || time.Since(started) > 10*time.Second {
		t.Fatalf("result = %+v after %s", r, time.Since(started))
	}
	expectKilled(t, log)
}

func TestInterruptStopsGitBeforeReleasingTheSource(t *testing.T) {
	_, log := fakeSSH(t, true)
	c := newTester(t, docsSource())
	c.useSSHFallback()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(log + ".pid"); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	started := time.Now()
	r := Acquire(ctx, c.cacheDir, c.source, false, testStart)
	if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "interrupted") ||
		strings.Contains(r.Err.Error(), "configure Git access") || time.Since(started) > 10*time.Second {
		t.Fatalf("result = %+v after %s", r, time.Since(started))
	}
	expectKilled(t, log)
	w, err := c.store().Lock()
	if err != nil {
		t.Fatalf("source still locked after the interrupted sync returned: %v", err)
	}
	w.Close()
}

func TestRemoteWithoutFilteringIsRefusedBeforeFetching(t *testing.T) {
	c := newTester(t, docsSource())
	c.git("", nil, "config", "uploadpack.allowFilter", "false")
	c.commit(map[string]string{"docs/guide.md": "guide", "src/Large.java": "unrelated"})
	c.acquireHeld(func(r Result, work string) {
		if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "does not support filtered fetches") {
			t.Fatalf("result = %+v", r)
		}
		if counts, _ := objects(t, work); len(counts) != 0 {
			t.Fatalf("objects fetched from a remote without filtering: %v", counts)
		}
	})
}

func TestAdvertisesFilter(t *testing.T) {
	for trace, want := range map[string]bool{
		"packet:          git< fetch=shallow wait-for-done filter\n":                         true,
		"packet:    ls-remote< fetch=shallow wait-for-done\n":                                false,
		`packet:    ls-remote< 172f HEAD\0multi_ack shallow filter agent=git/2` + "\n":       true,
		`packet:    ls-remote< 172f HEAD\0multi_ack shallow agent=git/2` + "\n":              false,
		"packet:    ls-remote> fetch=filter\npacket:    ls-remote< 172f refs/heads/filter\n": false,
	} {
		if got := advertisesFilter(trace); got != want {
			t.Errorf("advertisesFilter(%q) = %v, want %v", trace, got, want)
		}
	}
}

func TestCredentialAskpassIsNotInvoked(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "askpass-invoked")
	askpass := filepath.Join(dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\ntouch "+marker+"\necho secret\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\taskPass = "+askpass+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SSH_ASKPASS", askpass)
	t.Setenv("GIT_ASKPASS", askpass)
	g := &gitRepo{ctx: context.Background(), dir: t.TempDir()}
	if _, err := g.git(nil, "init", "-q", "--bare", "."); err != nil {
		t.Fatal(err)
	}
	_, err := g.git(strings.NewReader("protocol=https\nhost=example.invalid\n\n"), "credential", "fill")
	if err == nil {
		t.Fatal("credential fill succeeded without a prompt")
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("askpass was invoked")
	}
}

// ignoreFilters makes the fixture server advertise filtering but send complete
// packs: its pack-objects hook drops every --filter argument.
func ignoreFilters(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	hook := filepath.Join(dir, "strip-filter")
	script := "#!/bin/sh\nn=$#\ni=0\nwhile [ $i -lt $n ]; do\n  a=$1; shift; i=$((i+1))\n" +
		"  case \"$a\" in --filter=*) ;; *) set -- \"$@\" \"$a\" ;; esac\ndone\nexec \"$@\"\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[uploadpack]\n\tpackObjectsHook = "+hook+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func TestIgnoredFilterFailsUnchangedAndChangedRefreshes(t *testing.T) {
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide", "src/Large.java": "unrelated"})
	c.mustAcquire(testStart, false, cache.Published)
	before, _ := c.current()
	ignoreFilters(t)
	for _, force := range []bool{false, true} {
		r := c.acquire(testStart.Add(2*time.Hour), force)
		if r.Outcome != cache.Failed || !strings.Contains(r.Err.Error(), "unselected file content") {
			t.Fatalf("force=%v: result = %+v", force, r)
		}
	}
	after, _ := c.current()
	if after.Generation != before.Generation || !after.RefreshedAt.Equal(before.RefreshedAt) {
		t.Fatalf("state changed after rejected refreshes: %+v", after)
	}
}

func TestIdenticalFilesShareOneBlob(t *testing.T) {
	ids := blobIDs([]selectedFile{{"a.md", "x"}, {"b.md", "y"}, {"c.md", "x"}})
	if !slices.Equal(ids, []string{"x", "y"}) {
		t.Fatalf("blobIDs = %v", ids)
	}
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/a.md": "same", "docs/nested/b.md": "same", "docs/c.md": "other"})
	r := c.mustAcquire(testStart, false, cache.Published)
	if r.Files != 3 {
		t.Fatalf("files = %d", r.Files)
	}
	c.expectFiles("a.md", "c.md", "nested/b.md")
	_, dir := c.current()
	for _, f := range []string{"a.md", "nested/b.md"} {
		if data, _ := os.ReadFile(filepath.Join(dir, f)); string(data) != "same" {
			t.Fatalf("%s = %q", f, data)
		}
	}
}

func TestUsableOutcomes(t *testing.T) {
	for outcome, want := range map[cache.Outcome]bool{
		cache.Fresh: true, cache.Unchanged: true, cache.Published: true, cache.Busy: false, cache.Failed: false,
	} {
		if (Result{Outcome: outcome}).Usable() != want {
			t.Errorf("%s usable = %v", outcome, !want)
		}
	}
}

// A previously published generation that no longer verifies is fetched again
// rather than reported as fresh or unchanged, so Usable means readable.
func TestDamagedGenerationIsReplacedNotReused(t *testing.T) {
	for _, at := range []time.Duration{30 * time.Minute, 2 * time.Hour} {
		c := newTester(t, docsSource())
		c.commit(map[string]string{"docs/guide.md": "guide"})
		c.mustAcquire(testStart, false, cache.Published)
		_, dir := c.current()
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		r := c.mustAcquire(testStart.Add(at), false, cache.Published)
		if !r.Usable() {
			t.Fatalf("result = %+v", r)
		}
		c.expectFiles("guide.md")
	}
}

func TestBusyResultExplainsItself(t *testing.T) {
	c := newTester(t, docsSource())
	w, err := c.store().Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	r := c.acquire(testStart, false)
	if r.Outcome != cache.Busy || !errors.Is(r.Err, cache.ErrBusy) || r.Usable() {
		t.Fatalf("result = %+v", r)
	}
}

// An unreadable published file makes the snapshot unusable, so a refresh
// within the hour fetches again instead of reporting it fresh.
func TestUnreadableSnapshotIsReplacedNotReused(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not restrict root")
	}
	c := newTester(t, docsSource())
	c.commit(map[string]string{"docs/guide.md": "guide"})
	c.mustAcquire(testStart, false, cache.Published)
	_, dir := c.current()
	if err := os.Chmod(filepath.Join(dir, "guide.md"), 0); err != nil {
		t.Fatal(err)
	}
	if r := c.mustAcquire(testStart.Add(time.Minute), false, cache.Published); !r.Usable() {
		t.Fatalf("result = %+v", r)
	}
	c.expectFiles("guide.md")
}
