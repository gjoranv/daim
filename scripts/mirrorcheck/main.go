// Command mirrorcheck compares a distribution repository with the upstream
// repository it mirrors, and reports every difference that the distribution's
// exception file does not declare.
//
// It compares the tracked files of two commits: their paths, their contents,
// and their executable bits. Before comparing, it replaces the upstream module
// path with the distribution module path in upstream text files, matching the
// module path only as a whole identifier. Nothing else is normalized: whitespace,
// dependency versions, checksums, and action pins must match exactly.
//
// Usage:
//
//	go run ./scripts/mirrorcheck [-exceptions path] upstream[@rev] [distribution[@rev]]
//
// The distribution defaults to the current directory, and each revision
// defaults to HEAD. Each module path comes from the go.mod file of the compared
// commit. The exception file is read from the distribution commit. The check
// reads Git objects only: it never fetches, and it changes neither repository.
//
// The exit status is 0 when only declared differences remain, 1 when there are
// undeclared differences, and 2 when the check cannot run.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
)

const defaultExceptions = "distribution/mirror-exceptions.json"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("mirrorcheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	exceptionsPath := flags.String("exceptions", defaultExceptions,
		"path of the exception file in the distribution commit")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: mirrorcheck [-exceptions path] upstream[@rev] [distribution[@rev]]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() < 1 || flags.NArg() > 2 {
		flags.Usage()
		return 2
	}
	distributionArg := "."
	if flags.NArg() == 2 {
		distributionArg = flags.Arg(1)
	}
	report, err := check(flags.Arg(0), distributionArg, *exceptionsPath)
	if err != nil {
		fmt.Fprintf(stderr, "mirrorcheck: %v\n", err)
		return 2
	}
	report.print(stdout)
	if len(report.problems) > 0 {
		return 1
	}
	return 0
}

// snapshot is the tracked tree of one repository commit.
type snapshot struct {
	role    string
	dir     string
	commit  string
	module  string
	entries map[string]entry
	blobs   map[string][]byte
}

type entry struct {
	mode   string
	object string
}

// exceptions lists the reviewed differences between the two repositories.
// Each entry is an exact file path.
type exceptions struct {
	// Differ lists files present in both repositories whose contents differ.
	Differ []string `json:"differ"`
	// UpstreamOnly lists files present only in the upstream repository.
	UpstreamOnly []string `json:"upstreamOnly"`
	// DistributionOnly lists files present only in the distribution repository.
	DistributionOnly []string `json:"distributionOnly"`
}

type report struct {
	upstream, distribution *snapshot
	exceptionsPath         string
	problems               []string
}

func check(upstreamArg, distributionArg, exceptionsPath string) (*report, error) {
	upstream, err := load("upstream", upstreamArg)
	if err != nil {
		return nil, err
	}
	distribution, err := load("distribution", distributionArg)
	if err != nil {
		return nil, err
	}
	declared, err := readExceptions(distribution, exceptionsPath)
	if err != nil {
		return nil, err
	}
	r := &report{upstream: upstream, distribution: distribution, exceptionsPath: exceptionsPath}
	r.compare(declared)
	return r, nil
}

// load resolves a path[@rev] argument to a commit and reads its tree.
func load(role, arg string) (*snapshot, error) {
	dir, rev, _ := strings.Cut(arg, "@")
	if dir == "" {
		return nil, fmt.Errorf("%s %q has no repository path", role, arg)
	}
	if rev == "" {
		rev = "HEAD"
	}
	s := &snapshot{role: role, dir: dir}
	commit, err := git(dir, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("%s: %s is not a commit in %s: %v", role, rev, dir, err)
	}
	s.commit = strings.TrimSpace(string(commit))
	tree, err := git(dir, nil, "ls-tree", "-r", "-z", "--full-tree", s.commit)
	if err != nil {
		return nil, fmt.Errorf("%s: listing %s: %v", role, s.commit, err)
	}
	s.entries, err = parseTree(tree)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", role, err)
	}
	if err := s.readBlobs(); err != nil {
		return nil, fmt.Errorf("%s: %v", role, err)
	}
	s.module, err = modulePath(s.blobs["go.mod"])
	if err != nil {
		return nil, fmt.Errorf("%s: go.mod at %s: %v", role, s.commit, err)
	}
	return s, nil
}

func parseTree(data []byte) (map[string]entry, error) {
	entries := map[string]entry{}
	for _, record := range bytes.Split(data, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		meta, name, ok := bytes.Cut(record, []byte{'\t'})
		fields := strings.Fields(string(meta))
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("unexpected ls-tree record %q", record)
		}
		entries[string(name)] = entry{mode: fields[0], object: fields[2]}
	}
	return entries, nil
}

// readBlobs reads every regular file of the snapshot through one
// git cat-file --batch process.
func (s *snapshot) readBlobs() error {
	var request bytes.Buffer
	var objects []string
	for _, e := range s.entries {
		if supported(e.mode) {
			request.WriteString(e.object + "\n")
			objects = append(objects, e.object)
		}
	}
	output, err := git(s.dir, request.Bytes(), "cat-file", "--batch")
	if err != nil {
		return fmt.Errorf("reading objects: %v", err)
	}
	s.blobs = map[string][]byte{}
	contents := map[string][]byte{}
	reader := bufio.NewReader(bytes.NewReader(output))
	for range objects {
		header, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("reading objects: %v", err)
		}
		fields := strings.Fields(header)
		if len(fields) == 2 && fields[1] == "missing" {
			return fmt.Errorf("object %s is not in the repository; fetch it or use a complete clone", fields[0])
		}
		if len(fields) != 3 || fields[1] != "blob" {
			return fmt.Errorf("unexpected cat-file header %q", header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return fmt.Errorf("unexpected cat-file header %q", header)
		}
		data := make([]byte, size+1) // the content and its trailing newline
		if _, err := io.ReadFull(reader, data); err != nil {
			return fmt.Errorf("reading object %s: %v", fields[0], err)
		}
		contents[fields[0]] = data[:size]
	}
	for name, e := range s.entries {
		if supported(e.mode) {
			s.blobs[name] = contents[e.object]
		}
	}
	return nil
}

// modulePath returns the module path declared by a go.mod file.
func modulePath(goMod []byte) (string, error) {
	if goMod == nil {
		return "", errors.New("not found")
	}
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return strings.Trim(fields[1], `"`), nil
		}
	}
	return "", errors.New("no module directive")
}

func readExceptions(distribution *snapshot, name string) (*exceptions, error) {
	data, ok := distribution.blobs[name]
	if !ok {
		return nil, fmt.Errorf("exception file %s is not in the distribution commit %s", name, distribution.commit)
	}
	var declared exceptions
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&declared); err != nil {
		return nil, fmt.Errorf("exception file %s: %v", name, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("exception file %s: unexpected data after the object", name)
	}
	seen := map[string]bool{}
	for _, list := range [][]string{declared.Differ, declared.UpstreamOnly, declared.DistributionOnly} {
		for _, p := range list {
			if p == "" || path.Clean(p) != p || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") {
				return nil, fmt.Errorf("exception file %s: %q is not an exact file path", name, p)
			}
			if seen[p] {
				return nil, fmt.Errorf("exception file %s: %s is listed more than once", name, p)
			}
			seen[p] = true
		}
	}
	return &declared, nil
}

func (r *report) compare(declared *exceptions) {
	differ := set(declared.Differ)
	upstreamOnly := set(declared.UpstreamOnly)
	distributionOnly := set(declared.DistributionOnly)

	paths := map[string]bool{}
	for p := range r.upstream.entries {
		paths[p] = true
	}
	for p := range r.distribution.entries {
		paths[p] = true
	}
	for _, list := range [][]string{declared.Differ, declared.UpstreamOnly, declared.DistributionOnly} {
		for _, p := range list {
			paths[p] = true
		}
	}

	for _, p := range sorted(paths) {
		u, inUpstream := r.upstream.entries[p]
		d, inDistribution := r.distribution.entries[p]
		switch {
		case inUpstream && !supported(u.mode):
			r.problem("unsupported entry in upstream (mode %s): %s", u.mode, p)
		case inDistribution && !supported(d.mode):
			r.problem("unsupported entry in distribution (mode %s): %s", d.mode, p)
		case !inUpstream && !inDistribution:
			r.problem("declared path is in neither repository: %s", p)
		case inUpstream && inDistribution:
			r.compareShared(p, u, d, differ[p], upstreamOnly[p], distributionOnly[p])
		case inUpstream:
			switch {
			case upstreamOnly[p]:
			case differ[p]:
				r.problem("declared difference is missing from distribution: %s", p)
			case distributionOnly[p]:
				r.problem("declared distribution-only path is only in upstream: %s", p)
			default:
				r.problem("only in upstream: %s", p)
			}
		default:
			switch {
			case distributionOnly[p]:
			case differ[p]:
				r.problem("declared difference is missing from upstream: %s", p)
			case upstreamOnly[p]:
				r.problem("declared upstream-only path is only in distribution: %s", p)
			default:
				r.problem("only in distribution: %s", p)
			}
		}
	}
}

func (r *report) compareShared(p string, u, d entry, differ, upstreamOnly, distributionOnly bool) {
	if upstreamOnly {
		r.problem("declared upstream-only path is also in distribution: %s", p)
	}
	if distributionOnly {
		r.problem("declared distribution-only path is also in upstream: %s", p)
	}
	if u.mode != d.mode {
		r.problem("executable bit differs (upstream %s, distribution %s): %s", u.mode, d.mode, p)
	}
	if !differ && !upstreamOnly && !distributionOnly && !bytes.Equal(r.normalized(p), r.distribution.blobs[p]) {
		r.problem("content differs: %s", p)
	}
}

// normalized returns the upstream content of a file with the upstream module
// path replaced by the distribution module path. Binary files are unchanged.
func (r *report) normalized(p string) []byte {
	data := r.upstream.blobs[p]
	if isBinary(data) {
		return data
	}
	return rewriteModule(data, r.upstream.module, r.distribution.module)
}

// rewriteModule replaces each occurrence of the module path from with to,
// where the occurrence is the whole identifier. The character before it must
// not continue a host name, and the character after it must not continue the
// last path element: example.com/a/tool/x and a sentence-ending
// example.com/a/tool. are rewritten, while example.com/a/tool-common,
// tool_extra, toolbox, tool.common, tool._extra, and tool..extra are not.
func rewriteModule(data []byte, from, to string) []byte {
	if from == to || from == "" {
		return data
	}
	needle := []byte(from)
	var out bytes.Buffer
	last := 0
	for i := 0; i <= len(data)-len(needle); {
		j := bytes.Index(data[i:], needle)
		if j < 0 {
			break
		}
		start := i + j
		end := start + len(needle)
		if boundaryBefore(data, start) && boundaryAfter(data, end) {
			out.Write(data[last:start])
			out.WriteString(to)
			last = end
			i = end
		} else {
			i = start + 1
		}
	}
	if last == 0 {
		return data
	}
	out.Write(data[last:])
	return out.Bytes()
}

func boundaryBefore(data []byte, start int) bool {
	return start == 0 || !(isWordByte(data[start-1]) || data[start-1] == '.')
}

func boundaryAfter(data []byte, end int) bool {
	if end == len(data) {
		return true
	}
	if c := data[end]; c != '.' {
		return !isWordByte(c)
	}
	return end+1 == len(data) || !(isWordByte(data[end+1]) || data[end+1] == '.')
}

func isWordByte(c byte) bool {
	return isAlphanumeric(c) || c == '_' || c == '-'
}

func isAlphanumeric(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// isBinary uses Git's rule: a file with a NUL byte in its first 8000 bytes
// is binary.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

func supported(mode string) bool {
	return mode == "100644" || mode == "100755"
}

func (r *report) problem(format string, args ...any) {
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
}

func (r *report) print(w io.Writer) {
	for _, s := range []*snapshot{r.upstream, r.distribution} {
		fmt.Fprintf(w, "%-13s %s at %s (module %s)\n", s.role+":", s.dir, s.commit, s.module)
	}
	fmt.Fprintf(w, "%-13s %s at %s\n", "exceptions:", r.exceptionsPath, r.distribution.commit)
	for _, p := range r.problems {
		fmt.Fprintln(w, p)
	}
	if len(r.problems) == 0 {
		fmt.Fprintln(w, "only declared differences remain")
		return
	}
	fmt.Fprintf(w, "%d undeclared differences\n", len(r.problems))
	// The repositories differ, so git diff cannot compare their commits.
	// Compare an upstream file with the distribution's checked-out copy.
	distributionFile := "<path>"
	if r.distribution.dir != "." {
		distributionFile = shellQuote(r.distribution.dir) + "/<path>"
	}
	fmt.Fprintf(w, "to compare a file both have: git -C %s show %s:<path> | diff -u - %s\n",
		shellQuote(r.upstream.dir), r.upstream.commit, distributionFile)
}

// shellQuote returns s as one shell word that fish, bash, and zsh all read
// literally, quoting it only when it contains other than safe characters.
// Each quote and backslash is written escaped outside the single quotes,
// because fish reads \' and \\ as escapes even inside single quotes.
func shellQuote(s string) string {
	safe := s != ""
	for i := 0; i < len(s); i++ {
		if !isWordByte(s[i]) && s[i] != '.' && s[i] != '/' {
			safe = false
		}
	}
	if safe {
		return s
	}
	return "'" + strings.NewReplacer(`'`, `'\''`, `\`, `'\\'`).Replace(s) + "'"
}

func git(dir string, stdin []byte, args ...string) ([]byte, error) {
	// Without --no-lazy-fetch, reading an object that a partial clone lacks
	// would fetch it from the promisor remote.
	cmd := exec.Command("git", append([]string{"--no-lazy-fetch", "-C", dir}, args...)...)
	// Inherited variables such as GIT_DIR, set for example in a Git hook,
	// would select another repository than dir, so none are passed on.
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "GIT_") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return nil, fmt.Errorf("%v: %s", err, message)
		}
		return nil, err
	}
	return output, nil
}

func set(list []string) map[string]bool {
	s := map[string]bool{}
	for _, p := range list {
		s[p] = true
	}
	return s
}

func sorted(paths map[string]bool) []string {
	list := make([]string, 0, len(paths))
	for p := range paths {
		list = append(list, p)
	}
	sort.Strings(list)
	return list
}
