// Package snapshot acquires the scoped files of a repository declaration with
// the Git CLI and publishes them as a cache generation. It fetches one commit
// without history, the scope's trees without file contents, and then only the
// selected blobs, so unrelated repository content is never downloaded.
package snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/cache"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/procgroup"
	"github.com/gjoranv/daim/internal/source"
)

// Result describes one source's refresh.
type Result struct {
	Source  string
	Repo    string
	Outcome cache.Outcome
	Commit  string
	Files   int
	// Rejected lists symlinks that would otherwise have been entries.
	Rejected []string
	Err      error
}

// commandTimeout bounds every Git command, so an unreachable remote fails the
// refresh instead of stalling the sync. Tests shorten it.
var commandTimeout = 2 * time.Minute

// batchSSH is used only when the user configured no SSH command. It keeps the
// user's SSH configuration for keys, agents, proxies, and host keys.
const batchSSH = "ssh -o BatchMode=yes -o ConnectTimeout=15"

// Usable reports whether the source has a published snapshot for its
// declaration after this refresh: one that was fresh, unchanged, or newly
// published. Setup writes a cached declaration only for a usable result.
func (r Result) Usable() bool {
	return r.Outcome == cache.Fresh || r.Outcome == cache.Unchanged || r.Outcome == cache.Published
}

// remotes lists the URLs to try in order. HTTPS comes first because it fails
// fast without credentials, while SSH can wait for a connection timeout where
// its port is blocked. Tests replace it with local fixtures.
var remotes = func(repo config.RepositoryIdentity) []string {
	return []string{
		"https://github.com/" + repo.Slug() + ".git",
		"git@github.com:" + repo.Slug() + ".git",
	}
}

// Acquire refreshes one cached repository-file source. Without force, a source
// refreshed within the refresh interval for the same declaration is left alone.
// Cancelling ctx stops any running Git command, including its SSH children,
// before Acquire returns and releases the source.
func Acquire(ctx context.Context, cacheDir string, sc config.Source, force bool, now time.Time) Result {
	repo, err := config.ParseRepository(sc.Repo)
	if err != nil {
		return failed(sc, err)
	}
	store, err := cache.For(cacheDir, sc.Name)
	if err != nil {
		return failed(sc, err)
	}
	w, err := store.Lock()
	if errors.Is(err, cache.ErrBusy) {
		return Result{Source: sc.Name, Repo: sc.Repo, Outcome: cache.Busy, Err: err}
	}
	if err != nil {
		return failed(sc, err)
	}
	defer w.Close()
	work, err := w.WorkDir()
	if err != nil {
		return failed(sc, err)
	}
	return acquireLocked(ctx, w, store, work, sc, repo, force, now)
}

func failed(sc config.Source, err error) Result {
	return Result{Source: sc.Name, Repo: sc.Repo, Outcome: cache.Failed, Err: err}
}

func acquireLocked(ctx context.Context, w *cache.Writer, store cache.Store, work string, sc config.Source, repo config.RepositoryIdentity, force bool, now time.Time) Result {
	result := Result{Source: sc.Name, Repo: sc.Repo}
	fail := func(err error) Result {
		result.Outcome, result.Err = cache.Failed, err
		return result
	}
	identity := cache.IdentityFor(sc)
	// Freshness is checked under the lock, so a sync that finished while this
	// one started is not repeated.
	previous, err := store.Load()
	if err != nil || !store.Usable(previous.Identity) {
		// A generation that no longer verifies is replaced, never reused as
		// fresh or unchanged.
		previous = nil
	}
	if previous != nil && !force && previous.Fresh(identity, now) {
		result.Outcome, result.Commit, result.Files = cache.Fresh, previous.Commit, previous.Count
		return result
	}

	g := &gitRepo{ctx: ctx, dir: work}
	commit, err := g.connect(repo)
	if err != nil {
		return fail(err)
	}
	result.Commit = commit
	tree, err := g.scopeTree(commit, sc.Subpath)
	if err != nil {
		return fail(err)
	}
	if previous != nil && !force && previous.Identity.Equal(identity) && previous.Tree == tree {
		// No file content was requested yet, so any blob means the remote
		// ignored the filter; an unchanged refresh must not hide that.
		if err := g.requireOnlyBlobs(nil); err != nil {
			return fail(err)
		}
		next := *previous
		next.Commit = commit
		if err := w.Refresh(next, now); err != nil {
			return fail(err)
		}
		result.Outcome, result.Files = cache.Unchanged, previous.Count
		return result
	}

	if err := g.fetchObjects("blob:none", tree); err != nil {
		return fail(err)
	}
	listing, err := g.git(nil, "ls-tree", "-r", "-z", tree)
	if err != nil {
		return fail(err)
	}
	scope := source.ScopeFor(sc)
	var selected []selectedFile
	for _, record := range strings.Split(strings.TrimSuffix(string(listing), "\x00"), "\x00") {
		if record == "" {
			continue
		}
		e, err := parseTreeEntry(record)
		if err != nil {
			return fail(err)
		}
		switch {
		case e.mode == "120000":
			// Never fetched. Report only links that would have been entries,
			// like the local documentation reader.
			if scope.EntryAllowed(e.path) {
				result.Rejected = append(result.Rejected, e.path)
			}
		case (e.mode == "100644" || e.mode == "100755") && scope.Allows(e.path):
			selected = append(selected, selectedFile{path: e.path, sha: e.object})
		}
	}
	shas := blobIDs(selected)
	if err := g.fetchObjects("", shas...); err != nil {
		return fail(err)
	}
	if err := g.requireOnlyBlobs(shas); err != nil {
		return fail(err)
	}
	contents, err := g.readBlobs(shas)
	if err != nil {
		return fail(err)
	}

	gen, err := w.NewGeneration(now)
	if err != nil {
		return fail(err)
	}
	for _, f := range selected {
		if err := gen.WriteFile(f.path, contents[f.sha]); err != nil {
			gen.Discard()
			return fail(fmt.Errorf("materialize %s: %w", f.path, err))
		}
	}
	next := cache.State{Identity: identity, Commit: commit, Tree: tree, Count: len(selected)}
	// Publish owns the generation from here and discards it only when it was
	// not published.
	if err := w.Publish(gen, next, now); err != nil {
		return fail(err)
	}
	result.Outcome, result.Files = cache.Published, len(selected)
	return result
}

type selectedFile struct{ path, sha string }

// blobIDs lists each selected blob once. Files with identical content share a
// blob, which is fetched and read once and then written to every such path.
func blobIDs(files []selectedFile) []string {
	var ids []string
	seen := map[string]bool{}
	for _, f := range files {
		if !seen[f.sha] {
			seen[f.sha] = true
			ids = append(ids, f.sha)
		}
	}
	return ids
}

// gitRepo is a bare transport repository used for one refresh.
type gitRepo struct {
	// ctx cancels every command, for example when sync is interrupted.
	ctx context.Context
	dir string
	// sshCommand is set only when the user configured no SSH command.
	sshCommand string
}

// connect initializes the transport repository and fetches the default
// branch's commit without history or trees, from the first remote that works.
func (g *gitRepo) connect(repo config.RepositoryIdentity) (string, error) {
	if _, err := g.git(nil, "init", "-q", "--bare", "."); err != nil {
		return "", err
	}
	configured := os.Getenv("GIT_SSH_COMMAND") != "" || os.Getenv("GIT_SSH") != ""
	if !configured {
		// Exit status 1 means the setting is absent.
		out, _ := g.git(nil, "config", "--get", "core.sshCommand")
		configured = strings.TrimSpace(string(out)) != ""
	}
	if !configured {
		g.sshCommand = batchSSH
	}
	urls := remotes(repo)
	if _, err := g.git(nil, "remote", "add", "origin", urls[0]); err != nil {
		return "", err
	}
	for _, setting := range [][2]string{{"remote.origin.promisor", "true"}, {"remote.origin.partialclonefilter", "tree:0"}} {
		if _, err := g.git(nil, "config", setting[0], setting[1]); err != nil {
			return "", err
		}
	}
	var failures []string
	for i, url := range urls {
		if i > 0 {
			if _, err := g.git(nil, "remote", "set-url", "origin", url); err != nil {
				return "", err
			}
		}
		err := g.requireFilter()
		if err == nil {
			_, err = g.git(nil, "fetch", "-q", "--depth=1", "--filter=tree:0", "--no-tags", "--no-write-fetch-head",
				"origin", "+HEAD:refs/snapshot/head")
		}
		if err == nil {
			out, err := g.git(nil, "rev-parse", "refs/snapshot/head")
			return strings.TrimSpace(string(out)), err
		}
		var missing *missingGitError
		if errors.As(err, &missing) || g.ctx.Err() != nil {
			// Neither another remote nor an access hint can help.
			return "", err
		}
		failures = append(failures, fmt.Sprintf("%s: %v", url, err))
	}
	return "", fmt.Errorf("cannot fetch %s (%s); configure Git access to it, for example an HTTPS credential helper or an SSH key",
		repo.Slug(), strings.Join(failures, "; "))
}

// requireFilter reads the remote's advertised capabilities before any content
// is fetched. Filtering is negotiated, and a server without it would send
// complete trees and files, so such a remote is refused rather than used.
func (g *gitRepo) requireFilter() error {
	dir, err := filepath.Abs(g.dir)
	if err != nil {
		return err
	}
	trace := filepath.Join(dir, "capabilities.trace")
	defer os.Remove(trace)
	if _, err := g.run(nil, []string{"GIT_TRACE_PACKET=" + trace}, "ls-remote", "origin", "HEAD"); err != nil {
		return err
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		return err
	}
	if !advertisesFilter(string(data)) {
		return errors.New("the remote does not support filtered fetches, so it would send unrelated repository content; use a remote with partial-clone support")
	}
	return nil
}

// advertisesFilter finds the filter capability among the packets received in a
// packet trace: on the fetch line of protocol v2, or after the NUL of the first
// reference in protocol v0.
func advertisesFilter(trace string) bool {
	for _, line := range strings.Split(trace, "\n") {
		_, packet, ok := strings.Cut(line, "packet:")
		if !ok {
			continue
		}
		_, content, received := strings.Cut(packet, "< ")
		if !received || !strings.HasPrefix(content, "fetch=") && !strings.Contains(content, `\0`) {
			continue
		}
		if slices.Contains(strings.Fields(strings.ReplaceAll(content, `\0`, " ")), "filter") {
			return true
		}
	}
	return false
}

// requireOnlyBlobs checks the transport repository after fetching. A remote
// that ignored a filter despite advertising it may have sent extra file
// contents; the refresh then fails instead of passing that off as scoped.
func (g *gitRepo) requireOnlyBlobs(selected []string) error {
	out, err := g.git(nil, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)")
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, id := range selected {
		allowed[id] = true
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		kind, id, _ := strings.Cut(line, " ")
		if kind == "blob" && !allowed[id] {
			return fmt.Errorf("the remote sent unselected file content (%s) despite filtering; refusing to publish", id)
		}
	}
	return nil
}

// scopeTree walks the subpath one tree object at a time, so trees outside it
// are never downloaded, and requires every component to be a directory.
func (g *gitRepo) scopeTree(commit, subpath string) (string, error) {
	// The commit names its root tree, which tree:0 has not downloaded yet, so
	// read the ID from the commit object rather than peeling it.
	out, err := g.git(nil, "cat-file", "commit", commit)
	if err != nil {
		return "", err
	}
	header, _, _ := strings.Cut(string(out), "\n")
	tree, ok := strings.CutPrefix(header, "tree ")
	if !ok {
		return "", fmt.Errorf("commit %s has no tree", commit)
	}
	if subpath == "" {
		return tree, nil
	}
	for _, part := range strings.Split(subpath, "/") {
		if err := g.fetchObjects("tree:0", tree); err != nil {
			return "", err
		}
		listing, err := g.git(nil, "ls-tree", "-z", tree)
		if err != nil {
			return "", err
		}
		next := ""
		for _, record := range strings.Split(string(listing), "\x00") {
			if record == "" {
				continue
			}
			e, err := parseTreeEntry(record)
			if err != nil {
				return "", err
			}
			if e.path == part {
				if e.mode != "040000" {
					return "", fmt.Errorf("subpath %q is not a directory at commit %s", subpath, commit)
				}
				next = e.object
			}
		}
		if next == "" {
			return "", fmt.Errorf("subpath %q does not exist at commit %s", subpath, commit)
		}
		tree = next
	}
	return tree, nil
}

// fetchObjects fetches objects by ID in one request. An empty filter leaves
// only the remote's default, which never omits explicitly requested objects.
func (g *gitRepo) fetchObjects(filter string, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	args := []string{"-c", "fetch.negotiationAlgorithm=noop", "fetch", "-q", "--no-tags", "--no-write-fetch-head",
		"--recurse-submodules=no", "--stdin"}
	if filter != "" {
		args = append(args, "--filter="+filter)
	}
	_, err := g.git(strings.NewReader(strings.Join(ids, "\n")+"\n"), append(args, "origin")...)
	return err
}

// readBlobs reads fetched blobs without lazy fetching, so an object that did
// not arrive fails the refresh instead of being downloaded separately.
func (g *gitRepo) readBlobs(ids []string) (map[string][]byte, error) {
	contents := map[string][]byte{}
	if len(ids) == 0 {
		return contents, nil
	}
	out, err := g.git(strings.NewReader(strings.Join(ids, "\n")+"\n"), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for len(out) > 0 {
		line, rest, ok := bytes.Cut(out, []byte("\n"))
		if !ok {
			return nil, fmt.Errorf("truncated object listing")
		}
		fields := strings.Fields(string(line))
		if len(fields) != 3 || fields[1] != "blob" {
			return nil, fmt.Errorf("object %s was not received as a file", fields[0])
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size+1 > len(rest) {
			return nil, fmt.Errorf("truncated object %s", fields[0])
		}
		contents[fields[0]] = rest[:size]
		out = rest[size+1:]
	}
	for _, id := range ids {
		if _, ok := contents[id]; !ok {
			return nil, fmt.Errorf("object %s was not received", id)
		}
	}
	return contents, nil
}

type treeEntry struct {
	mode, object, path string
}

// parseTreeEntry reads one "<mode> <type> <object>\t<path>" record of
// ls-tree -z, whose paths are literal.
func parseTreeEntry(record string) (treeEntry, error) {
	meta, path, ok := strings.Cut(record, "\t")
	fields := strings.Fields(meta)
	if !ok || len(fields) != 3 {
		return treeEntry{}, fmt.Errorf("unexpected tree entry %q", record)
	}
	return treeEntry{mode: fields[0], object: fields[2], path: path}, nil
}

type missingGitError struct{ err error }

func (e *missingGitError) Error() string {
	return "git is not installed or not on PATH; install Git to acquire cached repository sources"
}

func (e *missingGitError) Unwrap() error { return e.err }

// git runs one command in the transport repository. The caller's repository
// selection variables are dropped so they cannot substitute another
// repository; SSH settings are kept. The command cannot prompt: it has no
// controlling terminal, Git and credential managers are told not to ask, and
// it is killed at the deadline.
func (g *gitRepo) git(stdin io.Reader, args ...string) ([]byte, error) {
	return g.run(stdin, nil, args...)
}

func (g *gitRepo) run(stdin io.Reader, env []string, args ...string) ([]byte, error) {
	var environment []string
	for _, variable := range os.Environ() {
		name, value, _ := strings.Cut(variable, "=")
		if !strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "GIT_SSH") && value != "" {
			environment = append(environment, variable)
		}
	}
	// An empty GIT_ASKPASS takes precedence over core.askPass and SSH_ASKPASS
	// and is skipped, so Git falls through to its disabled terminal prompt.
	environment = append(environment, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GIT_NO_LAZY_FETCH=1",
		"GCM_INTERACTIVE=never", "SSH_ASKPASS_REQUIRE=never")
	environment = append(environment, env...)
	if g.sshCommand != "" {
		environment = append(environment, "GIT_SSH_COMMAND="+g.sshCommand)
	}
	out, err := procgroup.Run(g.ctx, procgroup.Command{
		Label: "git " + subcommand(args), Name: "git", Args: append([]string{"-C", g.dir}, args...),
		Env: environment, Stdin: stdin, Timeout: commandTimeout,
	})
	if errors.Is(err, exec.ErrNotFound) {
		return nil, &missingGitError{err: err}
	}
	return out, err
}

// subcommand names a git invocation for diagnostics, skipping -c options.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		return args[i]
	}
	return ""
}
