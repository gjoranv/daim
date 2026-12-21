package setup

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gjoranv/daim/distribution"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/source"
)

// remoteRepository recognizes transport spellings without Git URL rewrites or
// network access. Ports, queries, extra components, and other hosts do not match.
func remoteRepository(remote string) string {
	var host, name string
	const scpPrefix = "git@github.com:"
	if len(remote) >= len(scpPrefix) && strings.EqualFold(remote[:len(scpPrefix)], scpPrefix) {
		host, name = "github.com", remote[len(scpPrefix):]
	} else {
		u, err := url.Parse(remote)
		if err != nil || (u.Scheme != "https" && u.Scheme != "ssh") || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
			return ""
		}
		host, name = strings.ToLower(u.Host), strings.TrimPrefix(u.Path, "/")
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")
	id, err := config.ParseRepository(host + "/" + name)
	if err != nil || id.Host != "github.com" {
		return ""
	}
	return strings.ToLower(id.Canonical())
}

func localGit(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if key != "GIT_DIR" && key != "GIT_WORK_TREE" && key != "GIT_COMMON_DIR" {
			cmd.Env = append(cmd.Env, value)
		}
	}
	data, err := cmd.Output()
	return string(data), err
}

func checkoutRoot(dir string) (string, error) {
	root, err := localGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("Git is unavailable; install Git to inspect checkout %s: %w", dir, err)
		}
		return "", fmt.Errorf("not a readable Git checkout: %s", dir)
	}
	// Remove Git's output delimiter, retaining any whitespace in the path.
	return filepath.EvalSymlinks(strings.TrimSuffix(root, "\n"))
}

type fetchRemote struct {
	name string
	url  string
}

func checkoutRemotes(root string) ([]fetchRemote, error) {
	data, err := localGit(root, "config", "--local", "--null", "--get-regexp", `^remote\..*\.url$`)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil // A usable checkout need not have a fetch remote.
	}
	if err != nil {
		return nil, err
	}
	var remotes []fetchRemote
	seen := map[string]bool{}
	// Git separates each key from its complete value with a newline and ends
	// the record with NUL. Embedded newlines belong to the value.
	for _, record := range strings.Split(data, "\x00") {
		key, value, ok := strings.Cut(record, "\n")
		if ok {
			name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
			// Git fetches from the first URL; additional values are push URLs.
			if seen[name] {
				continue
			}
			seen[name] = true
			remotes = append(remotes, fetchRemote{name: name, url: value})
		}
	}
	return remotes, nil
}

// matchesRepository compares canonical identities, so a declaration in the
// owner/name shorthand recognizes the same checkouts as a host-qualified one.
func matchesRepository(remotes []fetchRemote, repository string) bool {
	identity, err := config.ParseRepository(repository)
	if err != nil {
		return false
	}
	want := strings.ToLower(identity.Canonical())
	for _, remote := range remotes {
		if remoteRepository(remote.url) == want {
			return true
		}
	}
	return false
}

func describeRemotes(remotes []fetchRemote) string {
	var names []string
	for _, remote := range remotes {
		value, _, _ := strings.Cut(remote.url, "?")
		value, _, _ = strings.Cut(value, "#")
		if parsed, err := url.Parse(value); err == nil && parsed.Host != "" {
			parsed.User = nil
			value = parsed.String()
		} else if strings.Contains(value, "://") {
			value = "[unparseable URL]"
		}
		names = append(names, remote.name+"="+value)
	}
	if len(names) == 0 {
		return "no repository-local fetch remotes"
	}
	return strings.Join(names, ", ")
}

type checkoutCandidate struct {
	root    string
	info    os.FileInfo
	remotes []fetchRemote
}

type visitedDirectory struct {
	info  os.FileInfo
	depth int
}

type checkoutSearchRoot struct {
	path string
	info os.FileInfo
}

// discovery walks at most two directory levels and 512 directories per root.
// Checkout roots stop traversal. Directory identity breaks aliases and cycles.
type discovery struct {
	candidates    []checkoutCandidate
	visited       []visitedDirectory
	excludedRoots []os.FileInfo
	gitAvailable  bool
	current       string
	roots         []checkoutSearchRoot
	incomplete    bool
	notes         []string
}

func newCheckoutDiscovery(home string) *discovery {
	d := &discovery{}
	resolved, err := resolvedLocation(home)
	if err != nil {
		d.noteIncomplete(fmt.Sprintf("cannot resolve home for checkout search exclusions: %v", err))
		return d
	}
	for dir := resolved; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil {
			d.excludedRoots = append(d.excludedRoots, info)
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return d
}

func (d *discovery) excludes(info os.FileInfo) bool {
	return slices.ContainsFunc(d.excludedRoots, func(excluded os.FileInfo) bool { return os.SameFile(excluded, info) })
}

func (d *discovery) clone() *discovery {
	next := *d
	next.candidates = slices.Clone(d.candidates)
	next.visited = slices.Clone(d.visited)
	next.roots = slices.Clone(d.roots)
	next.notes = slices.Clone(d.notes)
	return &next
}

func (d *discovery) noteIncomplete(message string) {
	d.incomplete = true
	d.notes = append(d.notes, message)
}

func (d *discovery) add(dir string) {
	root, err := checkoutRoot(dir)
	if err != nil {
		d.noteIncomplete(fmt.Sprintf("cannot inspect checkout %s: %v", dir, err))
		return
	}
	info, err := os.Stat(root)
	if err != nil {
		return
	}
	for _, old := range d.candidates {
		if os.SameFile(info, old.info) {
			return
		}
	}
	remotes, err := checkoutRemotes(root)
	if err == nil {
		d.candidates = append(d.candidates, checkoutCandidate{root, info, remotes})
	} else {
		d.noteIncomplete(fmt.Sprintf("cannot inspect fetch remotes in %s: %v", root, err))
	}
}

func (d *discovery) search(root string, depth int, remaining *int) {
	d.searchWithStat(root, depth, remaining, os.Stat)
}

func (d *discovery) searchWithStat(root string, depth int, remaining *int, stat func(string) (os.FileInfo, error)) {
	if *remaining == 0 {
		return
	}
	info, err := stat(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			d.noteIncomplete(fmt.Sprintf("cannot inspect checkout search directory %s: %v", root, err))
		}
		return
	}
	if !info.IsDir() {
		return
	}
	if d.excludes(info) {
		d.notes = append(d.notes, fmt.Sprintf("skip checkout search at %s: home and its ancestors are excluded from broad searches", root))
		return
	}
	known := false
	for i, old := range d.visited {
		if os.SameFile(old.info, info) {
			if old.depth >= depth {
				return
			}
			d.visited[i].depth = depth
			known = true
			break
		}
	}
	if !known {
		if *remaining == 0 {
			return
		}
		*remaining -= 1
		d.visited = append(d.visited, visitedDirectory{info, depth})
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		d.add(root)
		return
	}
	if depth == 0 || *remaining == 0 {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		d.noteIncomplete(fmt.Sprintf("cannot search %s: %v; use a readable --search-root or --bind-checkout NAME=PATH", root, err))
		return
	}
	for _, entry := range entries {
		if *remaining == 0 {
			break
		}
		if !strings.HasPrefix(entry.Name(), ".") && (entry.IsDir() || entry.Type()&os.ModeSymlink != 0) {
			d.searchWithStat(filepath.Join(root, entry.Name()), depth-1, remaining, stat)
		}
	}
}

func (d *discovery) searchRoot(root string, depth int) {
	// Resolve parent components after symlinks before constructing children.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			d.noteIncomplete(fmt.Sprintf("cannot resolve checkout search root %s: %v", root, err))
		}
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		if err != nil {
			d.noteIncomplete(fmt.Sprintf("cannot inspect checkout search root %s: %v", root, err))
		}
		return
	}
	if d.excludes(info) {
		d.notes = append(d.notes, fmt.Sprintf("skip checkout search root %s: home and its ancestors are excluded from broad searches", root))
		return
	}
	if !slices.ContainsFunc(d.roots, func(old checkoutSearchRoot) bool { return os.SameFile(old.info, info) }) {
		d.roots = append(d.roots, checkoutSearchRoot{resolved, info})
	}
	budget := 512
	d.search(resolved, depth, &budget)
	if budget == 0 {
		d.noteIncomplete(fmt.Sprintf("checkout search at %s reached its 512-directory limit; narrow --search-root or use --bind-checkout NAME=PATH", resolved))
	}
}

func discoverCheckouts(opts Options) *discovery {
	d := newCheckoutDiscovery(opts.Home)
	if len(d.excludedRoots) == 0 {
		return d
	}
	if _, err := exec.LookPath("git"); err != nil {
		d.noteIncomplete("Git is unavailable; install Git to recognize local checkout remotes")
		return d
	}
	d.gitAvailable = true
	if root, err := checkoutRoot(opts.WorkingDir); err == nil {
		d.current = root
		d.add(root)
		d.searchRoot(filepath.Dir(root), 1)
	}
	roots := slices.Clone(opts.SearchRoots)
	for _, name := range []string{"git", "src", "work", "dev", "code", "projects", "repos", "workspace", "Developer", "IdeaProjects"} {
		roots = append(roots, filepath.Join(opts.Home, name))
	}
	entries, err := os.ReadDir(opts.Home)
	if err != nil {
		d.noteIncomplete(fmt.Sprintf("cannot enumerate checkout search locations in %s: %v", opts.Home, err))
	}
	for _, entry := range entries {
		// Inspect names only; unrelated home children are never probed.
		if !strings.HasPrefix(entry.Name(), ".") && strings.Contains(strings.ToLower(entry.Name()), "git") {
			roots = append(roots, filepath.Join(opts.Home, entry.Name()))
		}
	}
	for _, root := range roots {
		d.searchRoot(root, 2)
	}
	return d
}

func (d *discovery) searchedLocations() string {
	roots := "none"
	if len(d.roots) != 0 {
		paths := make([]string, len(d.roots))
		for i, root := range d.roots {
			paths[i] = root.path
		}
		roots = strings.Join(paths, ", ")
	}
	message := "searched roots: " + roots
	if d.current != "" {
		message = "checked current checkout: " + d.current + "; " + message
	}
	if d.incomplete {
		message += "; search incomplete (see diagnostics)"
	}
	return message
}

func localSource(sc config.Source, binding, root string) config.Source {
	sc.Repo, sc.Content = "", ""
	sc.Checkout, sc.CheckoutRoot = binding, root
	sc.Path = filepath.Join(root, sc.Subpath)
	return sc
}

func usableSource(sc config.Source, cacheDir string) error {
	providers, err := source.Build(&config.Config{CacheDir: cacheDir, Sources: []config.Source{sc}})
	if err != nil {
		return err
	}
	_, err = providers[0].Scan()
	return err
}

type checkoutChoice struct {
	root string
	note string
}

func (d *discovery) selectSource(approved distribution.Default, explicit string) (checkoutChoice, error) {
	sc, alias := approved.Source, approved.CheckoutBinding
	want := sc.Repo
	if explicit != "" {
		root, err := checkoutRoot(explicit)
		if err != nil {
			return checkoutChoice{}, fmt.Errorf("%s: invalid explicit binding %s=%s: %w", sc.Name, alias, explicit, err)
		}
		note, err := validateSelectedCheckout(localSource(sc, alias, root), sc.Repo, true)
		if err != nil {
			return checkoutChoice{}, fmt.Errorf("%s: explicit binding unavailable: %w", sc.Name, err)
		}
		return checkoutChoice{root: root, note: note}, nil
	}
	var matches []string
	var rejected []string
	for _, candidate := range d.candidates {
		if !matchesRepository(candidate.remotes, want) {
			continue
		}
		if err := usableSource(localSource(sc, alias, candidate.root), ""); err != nil {
			rejected = append(rejected, err.Error())
			continue
		}
		matches = append(matches, candidate.root)
	}
	if len(matches) == 1 {
		return checkoutChoice{root: matches[0]}, nil
	}
	if len(matches) > 1 {
		return checkoutChoice{}, fmt.Errorf("%s: %w (%s); select one with --bind-checkout %s=PATH", sc.Name, errAmbiguousCheckouts, strings.Join(matches, ", "), alias)
	}
	return checkoutChoice{note: fmt.Sprintf("%s: no usable local %s checkout; %s; will acquire a cached snapshot%s", sc.Name, sc.Repo, d.searchedLocations(), joinRejected(rejected))}, nil
}

func validateSelectedCheckout(sc config.Source, repository string, explicit bool) (string, error) {
	if _, err := config.ParseRepository(repository); err != nil {
		return "", fmt.Errorf("invalid approved repository for source %q: %w", sc.Name, err)
	}
	root, err := checkoutRoot(sc.CheckoutRoot)
	if err != nil {
		return "", err
	}
	if !equivalentDirs(root, sc.CheckoutRoot) {
		return "", fmt.Errorf("selected checkout changed at %s", sc.CheckoutRoot)
	}
	remotes, err := checkoutRemotes(root)
	if err != nil {
		return "", err
	}
	note := ""
	if !matchesRepository(remotes, repository) {
		if !explicit {
			return "", fmt.Errorf("selected checkout %s no longer matches %s", root, repository)
		}
		note = fmt.Sprintf("%s: explicit binding overrides repository recognition for %s; found %s", sc.Name, repository, describeRemotes(remotes))
	}
	if err := usableSource(sc, ""); err != nil {
		return "", err
	}
	return note, nil
}

func joinRejected(rejected []string) string {
	if len(rejected) == 0 {
		return ""
	}
	return "; " + strings.Join(rejected, "; ")
}
