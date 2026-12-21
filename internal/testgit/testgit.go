// Package testgit supplies isolated Git configuration for fixture tests.
package testgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// BlockNetwork redirects the default repositories to an absent local directory.
// Acquisition removes inherited GIT_* variables, so isolation belongs in HOME.
func BlockNetwork(t *testing.T, home string) {
	t.Helper()
	UseLocalRemotes(t, home, filepath.Join(t.TempDir(), "unavailable"))
}

// UseLocalRemotes maps both acquisition transports to fixture repositories.
func UseLocalRemotes(t *testing.T, home, directory string) {
	t.Helper()
	config := "[url \"file://" + directory + "/\"]\n" +
		"  insteadOf = https://github.com/acme/\n  insteadOf = git@github.com:acme/\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
}

// FilteredRemote publishes a disposable Git repository with partial-clone support.
func FilteredRemote(t *testing.T, git, remote string, files map[string]string) {
	t.Helper()
	work := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if output, err := exec.Command(git, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	run("init", "-q", "--initial-branch=main", work)
	for name, content := range files {
		path := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run("-C", work, "add", ".")
	run("-C", work, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "Fixture documentation")
	run("clone", "-q", "--bare", work, remote)
	run("-C", remote, "config", "uploadpack.allowFilter", "true")
	run("-C", remote, "config", "uploadpack.allowAnySHA1InWant", "true")
}
