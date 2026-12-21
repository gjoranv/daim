package source

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func TestClaudeProjectSymlink(t *testing.T) {
	base := t.TempDir()
	// Simulate a migrated project: memory dir is a symlink into a "repo".
	repoProj := filepath.Join(base, "memory-repo", "widget")
	if err := os.MkdirAll(repoProj, 0o755); err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(base, "projects", "-Users-x-git-widget")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	memLink := filepath.Join(projDir, "memory")
	if err := os.Symlink(repoProj, memLink); err != nil {
		t.Fatal(err)
	}
	if got := claudeProject(memLink); got != "widget" {
		t.Errorf("symlink attribution = %q, want widget", got)
	}
}

func TestClaudeProjectDeSanitizeFallback(t *testing.T) {
	base := t.TempDir()
	// Unmigrated: real memory dir under a sanitized project name.
	memDir := filepath.Join(base, "projects", "-Users-x-git-gadget", "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := claudeProject(memDir); got != "gadget" {
		t.Errorf("de-sanitize fallback = %q, want gadget", got)
	}
}

func TestGlobMultiRootAttributionAndIDs(t *testing.T) {
	base := t.TempDir()
	for _, proj := range []string{"-Users-x-git-alpha", "-Users-x-git-beta"} {
		mem := filepath.Join(base, "projects", proj, "memory")
		writeFile(t, mem, "note.md", "---\ntype: gotcha\ntitle: N\n---\nbody\n")
	}
	s := newFilesSource(config.Source{
		Name:        "inbox",
		Audience:    "operator",
		Role:        "staging",
		Glob:        filepath.Join(base, "projects", "*", "memory"),
		Attribution: "claude-project",
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	// Multi-root ids embed the project label to stay unique.
	got := map[string]bool{}
	for _, e := range entries {
		got[e.ID] = true
	}
	for _, want := range []string{"inbox:alpha/note.md", "inbox:beta/note.md"} {
		if !got[want] {
			t.Errorf("missing id %q (got %v)", want, got)
		}
	}
}
