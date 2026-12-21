package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	upstreamModule     = "example.com/acme/tool"
	distributionModule = "example.com/corp/tool"
)

// mirror is a pair of throwaway repositories: an upstream and a distribution
// that mirrors it. Both start with the same shared files, written from
// templates in which MODULE stands for each repository's module path.
type mirror struct {
	t                      *testing.T
	upstream, distribution string
}

var sharedFiles = map[string]string{
	"go.mod": "module MODULE\n\ngo 1.26.1\n\nrequire golang.org/x/sys v0.50.0\n",
	"go.sum": "golang.org/x/sys v0.50.0 h1:AAAA=\ngolang.org/x/sys v0.50.0/go.mod h1:BBBB=\n",
	".github/workflows/release.yml": "steps:\n" +
		"  - uses: actions/setup-go@1111111111111111111111111111111111111111 # v7.1.0\n" +
		"    with:\n      go-version: 1.26.x\n      check-latest: true\n",
	"cmd/tool/main.go": "package main\n\nimport \"MODULE/internal/x\"\n",
	"docs/guide.md": "Install with `go install MODULE/cmd/tool@latest`, " +
		"See https://MODULE/blob/main/README.md and MODULE.\n" +
		"Unrelated: example.com/acme/tool-common, example.com/acme/tool.common, " +
		"example.com/acme/tool_extra, example.com/acme/toolbox, example.com/acme/tool._extra, " +
		"example.com/acme/tool.-extra, example.com/acme/tool..extra, www.example.com/acme/tool.\n",
	"README.md": "# Tool\n",
}

func newMirror(t *testing.T) *mirror {
	t.Helper()
	m := &mirror{t: t, upstream: t.TempDir(), distribution: t.TempDir()}
	for name, template := range sharedFiles {
		m.writeShared(name, template)
	}
	m.write(m.upstream, "scripts/run.sh", "#!/bin/sh\n")
	m.write(m.distribution, "scripts/run.sh", "#!/bin/sh\n")
	m.executable(m.upstream, "scripts/run.sh")
	m.executable(m.distribution, "scripts/run.sh")
	m.write(m.upstream, "assets/logo.bin", "\x00\x01"+upstreamModule)
	m.write(m.distribution, "assets/logo.bin", "\x00\x01"+upstreamModule)
	m.exceptions(`{"differ": [], "upstreamOnly": [], "distributionOnly": ["distribution/mirror-exceptions.json"]}`)
	for _, dir := range []string{m.upstream, m.distribution} {
		m.git(dir, "init", "-q", "-b", "main")
	}
	m.commit()
	return m
}

func (m *mirror) writeShared(name, template string) {
	m.t.Helper()
	m.write(m.upstream, name, strings.ReplaceAll(template, "MODULE", upstreamModule))
	m.write(m.distribution, name, strings.ReplaceAll(template, "MODULE", distributionModule))
}

func (m *mirror) write(dir, name, content string) {
	m.t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mirror) replace(dir, name, old, new string) {
	m.t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		m.t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(old)) {
		m.t.Fatalf("%s does not contain %q", name, old)
	}
	m.write(dir, name, strings.Replace(string(data), old, new, 1))
}

func (m *mirror) executable(dir, name string) {
	m.t.Helper()
	if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mirror) remove(dir, name string) {
	m.t.Helper()
	if err := os.Remove(filepath.Join(dir, name)); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mirror) exceptions(content string) {
	m.t.Helper()
	m.write(m.distribution, defaultExceptions, content)
}

func (m *mirror) commit() {
	m.t.Helper()
	for _, dir := range []string{m.upstream, m.distribution} {
		m.git(dir, "add", "-A")
		m.git(dir, "commit", "-q", "--allow-empty", "-m", "change")
	}
}

func (m *mirror) git(dir string, args ...string) string {
	m.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	output, err := cmd.CombinedOutput()
	if err != nil {
		m.t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// check commits pending changes and runs the comparison from the
// distribution directory, as a maintainer would.
func (m *mirror) check(args ...string) (int, string) {
	m.t.Helper()
	m.commit()
	return m.run(args...)
}

func (m *mirror) run(args ...string) (int, string) {
	m.t.Helper()
	m.t.Chdir(m.distribution)
	var stdout, stderr bytes.Buffer
	if len(args) == 0 {
		args = []string{m.upstream}
	}
	code := run(args, &stdout, &stderr)
	return code, stdout.String() + stderr.String()
}

func (m *mirror) requirePass() string {
	m.t.Helper()
	code, output := m.check()
	if code != 0 || !strings.Contains(output, "only declared differences remain") {
		m.t.Fatalf("exit %d, want 0:\n%s", code, output)
	}
	return output
}

func (m *mirror) requireDrift(want ...string) {
	m.t.Helper()
	code, output := m.check()
	if code != 1 {
		m.t.Fatalf("exit %d, want 1:\n%s", code, output)
	}
	for _, line := range want {
		if !strings.Contains(output, "\n"+line+"\n") {
			m.t.Errorf("output lacks %q:\n%s", line, output)
		}
	}
}

func (m *mirror) requireError(want string, args ...string) {
	m.t.Helper()
	m.commit()
	code, output := m.run(args...)
	if code != 2 || !strings.Contains(output, want) {
		m.t.Fatalf("exit %d, want 2 with %q:\n%s", code, want, output)
	}
}

func TestOnlyModulePathDifferencesPass(t *testing.T) {
	m := newMirror(t)
	output := m.requirePass()
	for _, want := range []string{
		"upstream:     " + m.upstream + " at " + m.git(m.upstream, "rev-parse", "HEAD") + " (module " + upstreamModule + ")",
		"distribution: . at " + m.git(m.distribution, "rev-parse", "HEAD") + " (module " + distributionModule + ")",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("output lacks %q:\n%s", want, output)
		}
	}
}

func TestDeclaredDifferencesPass(t *testing.T) {
	m := newMirror(t)
	m.write(m.distribution, "README.md", "# Tool for Corp\n")
	m.write(m.upstream, ".github/dependabot.yml", "version: 2\n")
	m.write(m.distribution, "renovate.json", "{}\n")
	m.exceptions(`{"differ": ["README.md"], "upstreamOnly": [".github/dependabot.yml"],
		"distributionOnly": ["renovate.json", "distribution/mirror-exceptions.json"]}`)
	m.requirePass()
}

func TestUndeclaredDifferencesFail(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(m *mirror)
		want   string
	}{
		{"upstream addition", func(m *mirror) { m.write(m.upstream, "docs/new.md", "new\n") },
			"only in upstream: docs/new.md"},
		{"distribution addition", func(m *mirror) { m.write(m.distribution, "docs/new.md", "new\n") },
			"only in distribution: docs/new.md"},
		{"deletion", func(m *mirror) { m.remove(m.distribution, "cmd/tool/main.go") },
			"only in upstream: cmd/tool/main.go"},
		{"content", func(m *mirror) { m.replace(m.distribution, "README.md", "Tool", "Tool!") },
			"content differs: README.md"},
		{"executable bit", func(m *mirror) { m.executable(m.distribution, "README.md") },
			"executable bit differs (upstream 100644, distribution 100755): README.md"},
		{"binary content", func(m *mirror) { m.write(m.distribution, "assets/logo.bin", "\x00\x01"+distributionModule) },
			"content differs: assets/logo.bin"},
		{"unrewritten module path", func(m *mirror) {
			m.replace(m.distribution, "cmd/tool/main.go", distributionModule, upstreamModule)
		}, "content differs: cmd/tool/main.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMirror(t)
			tc.change(m)
			m.requireDrift(tc.want)
		})
	}
}

func TestDriftShowsHowToCompareAFile(t *testing.T) {
	m := newMirror(t)
	m.replace(m.distribution, "README.md", "Tool", "Tool!")
	code, output := m.check()
	want := "to compare a file both have: git -C " + m.upstream + " show " + m.git(m.upstream, "rev-parse", "HEAD") +
		":<path> | diff -u - <path>\n"
	if code != 1 || !strings.HasSuffix(output, want) {
		t.Fatalf("exit %d, output does not end with %q:\n%s", code, want, output)
	}
}

// The suggested command must work when pasted, even for directory names that
// contain spaces, quotes, or shell syntax.
func TestDiffCommandQuotesDirectories(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is unavailable")
	}
	m := newMirror(t)
	for _, side := range []*string{&m.upstream, &m.distribution} {
		moved := filepath.Join(t.TempDir(), `it's a \' $(touch marker) dir`)
		if err := os.Rename(*side, moved); err != nil {
			t.Fatal(err)
		}
		*side = moved
	}
	m.replace(m.distribution, "README.md", "Tool", "Tool!")
	m.commit()
	work := t.TempDir()
	t.Chdir(work)
	var stdout, stderr bytes.Buffer
	if code := run([]string{m.upstream, m.distribution}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d:\n%s%s", code, stdout.String(), stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	command := strings.ReplaceAll(strings.TrimPrefix(lines[len(lines)-1], "to compare a file both have: "), "<path>", "README.md")
	cmd := shellCommand("bash", command)
	cmd.Dir = work
	diff, _ := cmd.CombinedOutput()
	if !strings.Contains(string(diff), "-# Tool\n+# Tool!\n") {
		t.Fatalf("%s\nprinted:\n%s", command, diff)
	}
	if _, err := os.Stat(filepath.Join(work, "marker")); err == nil {
		t.Fatalf("the command ran shell syntax from a directory name: %s", command)
	}
}

func TestDeclaredContentDifferenceStillComparesExecutableBit(t *testing.T) {
	m := newMirror(t)
	m.write(m.distribution, "README.md", "# Tool for Corp\n")
	m.executable(m.distribution, "README.md")
	m.exceptions(`{"differ": ["README.md"], "distributionOnly": ["distribution/mirror-exceptions.json"]}`)
	m.requireDrift("executable bit differs (upstream 100644, distribution 100755): README.md")
}

func TestLookalikeModulePathsAreNotRewritten(t *testing.T) {
	for _, lookalike := range []string{"tool-common", "tool.common", "tool_extra", "toolbox",
		"tool._extra", "tool.-extra", "tool..extra"} {
		t.Run(lookalike, func(t *testing.T) {
			m := newMirror(t)
			m.replace(m.distribution, "docs/guide.md", "example.com/acme/"+lookalike, "example.com/corp/"+lookalike)
			m.requireDrift("content differs: docs/guide.md")
		})
	}
}

func TestRewriteModule(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"example.com/acme/tool", "example.com/corp/tool"},
		{`import "example.com/acme/tool/internal/x"`, `import "example.com/corp/tool/internal/x"`},
		{"see example.com/acme/tool.", "see example.com/corp/tool."},
		{"(example.com/acme/tool)", "(example.com/corp/tool)"},
		{"example.com/acme/tool-common", "example.com/acme/tool-common"},
		{"example.com/acme/tool.common", "example.com/acme/tool.common"},
		{"example.com/acme/tool_extra", "example.com/acme/tool_extra"},
		{"example.com/acme/toolbox", "example.com/acme/toolbox"},
		{"example.com/acme/tool._extra", "example.com/acme/tool._extra"},
		{"example.com/acme/tool.-extra", "example.com/acme/tool.-extra"},
		{"example.com/acme/tool..extra", "example.com/acme/tool..extra"},
		{"www.example.com/acme/tool", "www.example.com/acme/tool"},
		{"myexample.com/acme/tool", "myexample.com/acme/tool"},
		{"example.com/acme/toolbox example.com/acme/tool", "example.com/acme/toolbox example.com/corp/tool"},
	} {
		if got := string(rewriteModule([]byte(tc.in), upstreamModule, distributionModule)); got != tc.want {
			t.Errorf("rewriteModule(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSharedDependencyChangesFail(t *testing.T) {
	for _, tc := range []struct {
		name, file, old, new string
	}{
		{"dependency", "go.mod", "golang.org/x/sys v0.50.0", "golang.org/x/sys v0.51.0"},
		{"go directive", "go.mod", "go 1.26.1", "go 1.26.12"},
		{"checksum", "go.sum", "h1:AAAA=", "h1:CCCC="},
		{"action pin", ".github/workflows/release.yml", "setup-go@1111111111111111111111111111111111111111",
			"setup-go@2222222222222222222222222222222222222222"},
		{"compiler selector", ".github/workflows/release.yml", "go-version: 1.26.x", "go-version: 1.27.x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMirror(t)
			m.replace(m.distribution, tc.file, tc.old, tc.new)
			m.requireDrift("content differs: " + tc.file)
		})
	}
}

func TestDeclaredPathsMustBeWhereDeclared(t *testing.T) {
	m := newMirror(t)
	m.write(m.upstream, "only-upstream.txt", "x\n")
	m.exceptions(`{
		"differ": ["README.md", "docs/missing.md"],
		"upstreamOnly": ["cmd/tool/main.go", ".github/dependabot.yml"],
		"distributionOnly": ["only-upstream.txt", "distribution/mirror-exceptions.json"]
	}`)
	m.remove(m.distribution, "README.md")
	m.requireDrift(
		"declared difference is missing from distribution: README.md",
		"declared path is in neither repository: docs/missing.md",
		"declared upstream-only path is also in distribution: cmd/tool/main.go",
		"declared path is in neither repository: .github/dependabot.yml",
		"declared distribution-only path is only in upstream: only-upstream.txt",
	)
}

func TestRepositoriesAreUnchanged(t *testing.T) {
	m := newMirror(t)
	m.commit()
	m.write(m.distribution, "README.md", "uncommitted\n")
	m.write(m.upstream, "untracked.txt", "untracked\n")
	before := m.state()
	code, output := m.run()
	if code != 0 {
		t.Fatalf("uncommitted changes affected the comparison, exit %d:\n%s", code, output)
	}
	if after := m.state(); after != before {
		t.Fatalf("repositories changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func (m *mirror) state() string {
	m.t.Helper()
	var state strings.Builder
	for _, dir := range []string{m.upstream, m.distribution} {
		state.WriteString(m.git(dir, "show-ref", "--head") + "\n")
		state.WriteString(m.git(dir, "status", "--porcelain", "--untracked-files=all") + "\n")
	}
	return state.String()
}

func TestMissingObjectsAreNotFetched(t *testing.T) {
	m := newMirror(t)
	m.git(m.upstream, "config", "uploadpack.allowFilter", "true")
	partial := filepath.Join(t.TempDir(), "partial")
	m.git(m.upstream, "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+m.upstream, partial)
	before := files(t, partial)
	m.requireError("is not in the repository", partial)
	if after := files(t, partial); after != before {
		t.Fatalf("the partial clone changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func files(t *testing.T, dir string) string {
	t.Helper()
	var list strings.Builder
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil {
			list.WriteString(path + "\n")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return list.String()
}

// shellCommand runs script in shell without the user's startup files, so that
// their output cannot mix with the script's.
func shellCommand(shell, script string) *exec.Cmd {
	args := map[string][]string{"bash": {"-c"}, "zsh": {"-f", "-c"}, "fish": {"--no-config", "-c"}}[shell]
	cmd := exec.Command(shell, append(args, script)...)
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "BASH_ENV=") && !strings.HasPrefix(variable, "ENV=") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	return cmd
}

// Each shell that is installed must read a quoted word back unchanged.
func TestShellQuoteIsLiteralInEachShell(t *testing.T) {
	values := []string{"plain/dir", "a b", "it's", `a\'b`, `a\\`, `back\`, "$(touch marker)", "`id`", "~x", "*?[]", "a\tb"}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		if _, err := exec.LookPath(shell); err != nil {
			continue
		}
		for _, value := range values {
			out, err := shellCommand(shell, "printf '%s\\n' "+shellQuote(value)).Output()
			if err != nil || string(out) != value+"\n" {
				t.Errorf("%s read %s as %q (%v), want %q", shell, shellQuote(value), out, err, value)
			}
		}
	}
}

func TestInheritedGitVariablesDoNotSelectTheRepository(t *testing.T) {
	m := newMirror(t)
	m.commit()
	t.Setenv("GIT_DIR", filepath.Join(m.distribution, ".git"))
	t.Setenv("GIT_WORK_TREE", m.distribution)
	code, output := m.run()
	if code != 0 || !strings.Contains(output, "(module "+upstreamModule+")") {
		t.Fatalf("exit %d, want 0 with the upstream module:\n%s", code, output)
	}
}

func TestRevisionsCanBePinned(t *testing.T) {
	m := newMirror(t)
	upstreamCommit := m.git(m.upstream, "rev-parse", "HEAD")
	distributionCommit := m.git(m.distribution, "rev-parse", "HEAD")
	m.write(m.upstream, "docs/new.md", "new\n")
	m.commit()
	code, output := m.run(m.upstream+"@"+upstreamCommit[:7], m.distribution+"@"+distributionCommit)
	if code != 0 || !strings.Contains(output, upstreamCommit) {
		t.Fatalf("exit %d, want 0 at the pinned commits:\n%s", code, output)
	}
}

func TestUnsupportedEntriesFail(t *testing.T) {
	m := newMirror(t)
	if err := os.Symlink("README.md", filepath.Join(m.upstream, "link")); err != nil {
		t.Fatal(err)
	}
	m.requireDrift("unsupported entry in upstream (mode 120000): link")
}

func TestUnusableInputsFail(t *testing.T) {
	t.Run("unknown revision", func(t *testing.T) {
		m := newMirror(t)
		m.requireError("upstream: nosuch is not a commit", m.upstream+"@nosuch")
	})
	t.Run("not a repository", func(t *testing.T) {
		m := newMirror(t)
		m.requireError("upstream: HEAD is not a commit", t.TempDir())
	})
	t.Run("missing exception file", func(t *testing.T) {
		m := newMirror(t)
		m.requireError("exception file other.json is not in the distribution commit", "-exceptions", "other.json", m.upstream)
	})
	t.Run("unknown field", func(t *testing.T) {
		m := newMirror(t)
		m.exceptions(`{"ignore": ["docs/"]}`)
		m.requireError(`unknown field "ignore"`)
	})
	for _, trailing := range []string{"]", "}", "{}"} {
		t.Run("trailing "+trailing, func(t *testing.T) {
			m := newMirror(t)
			m.exceptions(`{"distributionOnly": ["distribution/mirror-exceptions.json"]}` + trailing)
			m.requireError("unexpected data after the object")
		})
	}
	t.Run("directory entry", func(t *testing.T) {
		m := newMirror(t)
		m.exceptions(`{"differ": ["docs/"]}`)
		m.requireError(`"docs/" is not an exact file path`)
	})
	t.Run("duplicate entry", func(t *testing.T) {
		m := newMirror(t)
		m.exceptions(`{"differ": ["README.md"], "upstreamOnly": ["README.md"]}`)
		m.requireError("README.md is listed more than once")
	})
	t.Run("missing go.mod", func(t *testing.T) {
		m := newMirror(t)
		m.remove(m.upstream, "go.mod")
		m.requireError("upstream: go.mod at")
	})
}
