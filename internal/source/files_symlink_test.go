package source

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gjoranv/daim/internal/config"
)

func TestBundleFileSymlinkKeepsItsEntryIdentity(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, base, "outside/target.md", "---\ntitle: Shared knowledge\n---\nLinked body.\n")
	dir := filepath.Join(base, "bundle")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside/target.md", filepath.Join(dir, "knowledge.md")); err != nil {
		t.Fatal(err)
	}
	s := newFilesSource(config.Source{Name: "common", Role: "bundle", Audience: "team", Path: dir})
	entries, err := s.Scan()
	if err != nil || len(entries) != 1 {
		t.Fatalf("bundle file link scan = %v, %v", entries, err)
	}
	e := entries[0]
	if e.ID != "common:knowledge.md" || e.Title != "Shared knowledge" || e.Location != filepath.Join(dir, "knowledge.md") {
		t.Fatalf("bundle file link changed identity or content: %+v", e)
	}
}

// TestSymlinkedRootScanFindsEntries is the regression test for the bug where a
// symlinked memory root (the migrated-Claude-project case) yielded zero
// entries because filepath.WalkDir does not follow a symlinked root.
func TestSymlinkedRootScanFindsEntries(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "repo", "widget")
	writeFile(t, real, "note.md", "---\ntype: gotcha\ntitle: N\n---\nbody\n")

	projMem := filepath.Join(base, "projects", "-Users-x-git-widget", "memory")
	if err := os.MkdirAll(filepath.Dir(projMem), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, projMem); err != nil {
		t.Fatal(err)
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
	if len(entries) != 1 {
		t.Fatalf("symlinked root should yield 1 entry, got %d", len(entries))
	}
	if entries[0].Project != "widget" {
		t.Errorf("project = %q, want widget", entries[0].Project)
	}
	if entries[0].ID != "inbox:widget/note.md" {
		t.Errorf("id = %q, want inbox:widget/note.md", entries[0].ID)
	}
}

// TestGlobBasenameCollisionDisambiguates verifies the "warn, don't reject"
// behavior: basename attribution on a glob where every root is named "memory"
// would collide, so ids are disambiguated with the symlink-aware label.
func TestGlobBasenameCollisionDisambiguates(t *testing.T) {
	base := t.TempDir()
	for _, p := range []string{"-Users-x-git-alpha", "-Users-x-git-beta"} {
		mem := filepath.Join(base, "projects", p, "memory")
		writeFile(t, mem, "n.md", "---\ntype: gotcha\ntitle: N\n---\nb\n")
	}
	s := newFilesSource(config.Source{
		Name:        "inbox",
		Audience:    "operator",
		Role:        "staging",
		Glob:        filepath.Join(base, "projects", "*", "memory"),
		Attribution: "basename", // every root basename is "memory" -> collision
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if seen[e.ID] {
			t.Fatalf("duplicate id after dedupe: %s", e.ID)
		}
		seen[e.ID] = true
	}
}
