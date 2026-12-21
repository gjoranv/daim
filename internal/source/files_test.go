package source

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
)

func boolPtr(value bool) *bool {
	return &value
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFilesSourceScanAndExcludes(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.md", "---\ntype: decision\ntitle: A\n---\nbody a\n")
	writeFile(t, dir, "sub/b.md", "---\ntype: gotcha\ntitle: B\n---\nbody b\n")
	writeFile(t, dir, "index.md", "structural, must be skipped\n")
	writeFile(t, dir, "log.md", "structural, must be skipped\n")
	writeFile(t, dir, "CLAUDE.md", "behavioral, excluded by config\n")
	writeFile(t, dir, "notes.txt", "not markdown\n")

	s := newFilesSource(config.Source{
		Name: "docs", Audience: "team", Role: "docs",
		Path: dir, Reviewed: boolPtr(true), Exclude: []string{"CLAUDE.md"},
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	for _, e := range entries {
		if !e.Reviewed {
			t.Errorf("%s: reviewed default not applied", e.ID)
		}
		if e.Audience != "team" || e.Role != "docs" {
			t.Errorf("%s: audience/role = %q/%q", e.ID, e.Audience, e.Role)
		}
	}
}

func TestFilesSourceSkipsDotDirs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.md", "---\ntitle: A\n---\nbody\n")
	writeFile(t, dir, ".claude/skills/wp/SKILL.md", "---\ntitle: skill\n---\nx\n")
	writeFile(t, dir, ".idea/notes.md", "junk\n")
	writeFile(t, dir, ".git/HEAD.md", "junk\n")
	s := newFilesSource(config.Source{Name: "docs", Audience: "team", Role: "docs", Path: dir})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "docs:a.md" {
		t.Fatalf("dot-directories must be skipped; got %v", idList(entries))
	}
}

func TestFilesSourceRootMayBeDotDir(t *testing.T) {
	// Pointing a source straight at a dot-directory must still scan it: only
	// nested dot-directories are skipped.
	base := t.TempDir()
	writeFile(t, base, ".claude/a.md", "---\ntitle: A\n---\nbody\n")
	s := newFilesSource(config.Source{Name: "docs", Audience: "team", Role: "docs", Path: filepath.Join(base, ".claude")})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "docs:a.md" {
		t.Fatalf("a dot-directory root must be scanned; got %v", idList(entries))
	}
}

func TestFilesSourcePathGlobExclude(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "keep.md", "---\ntitle: keep\n---\nx\n")
	writeFile(t, dir, "drafts/wip.md", "---\ntitle: wip\n---\nx\n")
	writeFile(t, dir, "drafts/deep/more.md", "---\ntitle: more\n---\nx\n")
	writeFile(t, dir, "notes/keep.md", "---\ntitle: nkeep\n---\nx\n")
	s := newFilesSource(config.Source{
		Name: "docs", Audience: "team", Role: "docs", Path: dir,
		Exclude: []string{"drafts/**"},
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	got := idList(entries)
	want := map[string]bool{"docs:keep.md": true, "docs:notes/keep.md": true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Fatalf("path-glob exclude drafts/** failed; got %v", got)
	}
}

func TestFilesSourcePathGlobInclude(t *testing.T) {
	// A slash pattern in include must match against the relative path, not be
	// silently basename-matched (which would match nothing and include zero).
	dir := t.TempDir()
	writeFile(t, dir, "docs/a.md", "---\ntitle: a\n---\nx\n")
	writeFile(t, dir, "docs/deep/b.md", "---\ntitle: b\n---\nx\n")
	writeFile(t, dir, "other/c.md", "---\ntitle: c\n---\nx\n")
	s := newFilesSource(config.Source{
		Name: "docs", Audience: "team", Role: "docs", Path: dir,
		Include: []string{"docs/**"},
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	got := idList(entries)
	want := map[string]bool{"docs:docs/a.md": true, "docs:docs/deep/b.md": true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Fatalf("path-glob include docs/** failed; got %v", got)
	}
}

func TestFilesSourceBasenameIncludeStillWorks(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.md", "---\ntitle: a\n---\nx\n")
	writeFile(t, dir, "sub/note.txt.md", "---\ntitle: n\n---\nx\n")
	writeFile(t, dir, "sub/skip.md", "---\ntitle: s\n---\nx\n")
	s := newFilesSource(config.Source{
		Name: "docs", Audience: "team", Role: "docs", Path: dir,
		Include: []string{"*.txt.md", "a.md"},
	})
	entries, _ := s.Scan()
	got := idList(entries)
	want := map[string]bool{"docs:a.md": true, "docs:sub/note.txt.md": true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Fatalf("basename include should match at any depth; got %v", got)
	}
}

func TestFilesSourceBasenameExcludeStillWorks(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.md", "---\ntitle: A\n---\nx\n")
	writeFile(t, dir, "sub/SKILL.md", "---\ntitle: s\n---\nx\n")
	s := newFilesSource(config.Source{
		Name: "docs", Audience: "team", Role: "docs", Path: dir,
		Exclude: []string{"SKILL.md"},
	})
	entries, _ := s.Scan()
	if len(entries) != 1 || entries[0].ID != "docs:a.md" {
		t.Fatalf("basename exclude must match at any depth; got %v", idList(entries))
	}
}

func idList(entries []entry.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}

func TestFilesSourceReviewedOverride(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "x.md", "---\ntype: decision\nreviewed: false\n---\nbody\n")
	s := newFilesSource(config.Source{
		Name: "common", Audience: "team", Role: "bundle", Path: dir, Reviewed: boolPtr(true),
	})
	entries, _ := s.Scan()
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d", len(entries))
	}
	if entries[0].Reviewed {
		t.Error("explicit reviewed:false must override the source default")
	}
}

// TestFilesSourceCurationFromVerified covers the curation fallback chain: a
// declared verification decides the entry's curation, and only its absence lets
// the source default apply. A federated source's files can never carry
// `verified`, so the default has to keep working.
func TestFilesSourceCurationFromVerified(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "human.md", "---\ntype: decision\nverified: { by: human:reviewer, at: 2026-07-29 }\n---\nbody\n")
	writeFile(t, dir, "process.md", "---\ntype: decision\nverified: { by: process:nightly, at: 2026-07-29 }\n---\nbody\n")
	writeFile(t, dir, "plain.md", "---\ntype: decision\n---\nbody\n")
	s := newFilesSource(config.Source{
		Name: "personal", Audience: "operator", Role: "bundle", Path: dir, Reviewed: boolPtr(true),
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		got[filepath.Base(e.Location)] = e.Reviewed
	}
	want := map[string]bool{"human.md": true, "process.md": false, "plain.md": true}
	for file, wantReviewed := range want {
		if got[file] != wantReviewed {
			t.Errorf("%s: reviewed = %v, want %v", file, got[file], wantReviewed)
		}
	}
}

// TestFilesSourceSkipsIndexWithFrontmatter keeps the version declaration off the
// entry set: a bundle root declares the format version it targets in its
// index.md frontmatter, which is structural, not an entry.
func TestFilesSourceSkipsIndexWithFrontmatter(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "index.md", "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n")
	writeFile(t, dir, "a.md", "---\ntype: decision\ntitle: A\n---\nbody\n")
	s := newFilesSource(config.Source{Name: "b", Audience: "operator", Role: "bundle", Path: dir})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "b:a.md" {
		t.Errorf("a root index.md with frontmatter must stay structural, got %v", entries)
	}
}

func TestFilesSourceIDAndGet(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "sub/thing.md", "---\ntype: decision\ntitle: T\n---\nfull body\n")
	s := newFilesSource(config.Source{Name: "docs", Audience: "team", Role: "docs", Path: dir})
	entries, _ := s.Scan()
	want := "docs:sub/thing.md"
	if entries[0].ID != want {
		t.Fatalf("id = %q, want %q", entries[0].ID, want)
	}
	if !s.Owns(want) {
		t.Error("Owns should be true for its own id")
	}
	e, ok, err := s.Get(want)
	if err != nil || !ok {
		t.Fatalf("Get failed: ok=%v err=%v", ok, err)
	}
	if e.Body == "" {
		t.Error("Get returned empty body")
	}
}

// A files entry is a whole document, so it declares no parent however its
// relative path reads. A path segment that looks like an issue ref is still just
// a directory, and a consumer that grouped on it would hide sibling files.
func TestFileEntriesDeclareNoParent(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "notes#12"), "body.md", "# Body\n\nProse.\n")
	writeFile(t, filepath.Join(dir, "notes#12"), "steps.md", "# Steps\n\nProse.\n")

	s := newFilesSource(config.Source{
		Name: "personal", Audience: "operator", Role: "bundle", Path: dir,
	})
	entries, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d: %v", len(entries), ids(entries))
	}
	for _, e := range entries {
		if e.Parent != "" {
			t.Errorf("%s: parent = %q, want none", e.ID, e.Parent)
		}
	}
}
