package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tagRepository is a throwaway Git repository with an origin/main ref, for
// running the release workflow's tag check against real tags.
type tagRepository struct {
	t   *testing.T
	dir string
}

func newTagRepository(t *testing.T) *tagRepository {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is unavailable")
	}
	r := &tagRepository{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.commit()
	return r
}

func (r *tagRepository) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	output, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// commit adds a commit on the current branch and publishes main as origin/main.
func (r *tagRepository) commit() {
	r.t.Helper()
	r.git("commit", "-q", "--allow-empty", "-m", "change")
	if r.git("branch", "--show-current") == "main" {
		r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	}
}

func (r *tagRepository) tag(names ...string) {
	r.t.Helper()
	for _, name := range names {
		r.git("tag", name)
	}
}

func (r *tagRepository) check(tag string) (string, error) {
	r.t.Helper()
	output := filepath.Join(r.t.TempDir(), "output")
	cmd := exec.Command("bash", filepath.Join(repositoryRoot(r.t), ".github", "scripts", "check-release-tag.sh"), tag)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GITHUB_OUTPUT="+output)
	combined, err := cmd.CombinedOutput()
	if err != nil {
		return string(combined), err
	}
	data, readErr := os.ReadFile(output)
	if readErr != nil {
		r.t.Fatal(readErr)
	}
	return string(data), nil
}

func (r *tagRepository) requireAllowed(tag, prerelease string) {
	r.t.Helper()
	output, err := r.check(tag)
	if err != nil {
		r.t.Fatalf("%s rejected: %v\n%s", tag, err, output)
	}
	want := "version=" + strings.TrimPrefix(tag, "v") + "\nprerelease=" + prerelease + "\n"
	if output != want {
		r.t.Fatalf("%s outputs %q, want %q", tag, output, want)
	}
}

func (r *tagRepository) requireRejected(tag, want string) {
	r.t.Helper()
	output, err := r.check(tag)
	if err == nil || !strings.Contains(output, want) {
		r.t.Fatalf("%s: error = %v, output %q, want %q", tag, err, output, want)
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCheckReleaseTagAllowsForwardReleases(t *testing.T) {
	r := newTagRepository(t)
	r.tag("v0.1.0-rc.1")
	r.requireAllowed("v0.1.0-rc.1", "true")
	r.tag("v0.1.0")
	r.requireAllowed("v0.1.0", "false")
	r.commit()
	r.tag("v0.9.0")
	r.commit()
	// Version order, not string order: 0.10.0 follows 0.9.0.
	r.tag("v0.10.0-rc.1")
	r.requireAllowed("v0.10.0-rc.1", "true")
	r.tag("v0.10.0")
	// A rerun of the workflow for the latest tag is still allowed.
	r.requireAllowed("v0.10.0", "false")
}

func TestCheckReleaseTagRejectsDowngradesAndOtherBranches(t *testing.T) {
	r := newTagRepository(t)
	r.tag("v0.2.0")
	r.commit()
	r.tag("v0.1.1", "v0.2.0-rc.1")
	r.requireRejected("v0.1.1", "not greater than the latest stable release v0.2.0")
	r.requireRejected("v0.2.0-rc.1", "not greater than the latest stable release v0.2.0")
	r.git("checkout", "-q", "-b", "topic")
	r.commit()
	r.tag("v0.3.0")
	r.requireRejected("v0.3.0", "not on origin/main")
	r.requireRejected("v0.4.0", "does not exist")
}

func TestCheckReleaseTagRejectsNonSemverTags(t *testing.T) {
	r := newTagRepository(t)
	for _, tag := range []string{
		"0.1.0", "v0.1", "v01.0.0", "v0.1.0+build.1", "v0.1.0-", "release-v0.1.0",
		// Numeric prerelease identifiers cannot have leading zeroes, and no
		// identifier can be empty. Git itself refuses ".." and a trailing ".".
		"v1.0.0-01", "v1.0.0-rc.01", "v1.0.0-.rc", "v1.0.0-rc_1",
	} {
		r.tag(tag)
		r.requireRejected(tag, "is not vMAJOR.MINOR.PATCH")
	}
}

func TestCheckReleaseTagAcceptsSemverPrereleases(t *testing.T) {
	r := newTagRepository(t)
	for _, tag := range []string{"v1.0.0-0", "v1.0.0-rc.0", "v1.0.0-rc.10", "v1.0.0-0a.1", "v1.0.0-x-y.z--", "v0.0.0-dry-run.7"} {
		r.tag(tag)
		r.requireAllowed(tag, "true")
	}
}
