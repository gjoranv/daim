package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runList drives the wired `daim list` command over a config and returns its
// human output.
func runL(t *testing.T, cfgPath string, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	full := append([]string{"--config", cfgPath}, args...)
	if err := runList(full, &buf); err != nil {
		t.Fatalf("runList(%v): %v", args, err)
	}
	return buf.String()
}

// listEntry mirrors the --json shape of one entry for decoding in tests.
type listEntryJSON struct {
	ID          string `json:"id"`
	Location    string `json:"location"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Generated   struct {
		By string `json:"by"`
		At string `json:"at"`
	} `json:"generated"`
	Promotion  string   `json:"promotion"`
	Supersedes []string `json:"supersedes"`
}

func TestListJSONCarriesSupersedes(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "bundle")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("---\ntype: gotcha\ntitle: Replacement\nsupersedes: [kb:older.md]\n---\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(base, "config.yaml")
	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\nquery_log: " + filepath.Join(base, "queries.jsonl") + "\nsources:\n  - {name: kb, audience: operator, role: bundle, path: " + root + "}\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	got := listJSON(t, cfgPath, "kb")
	if len(got) != 1 || len(got[0].Supersedes) != 1 || got[0].Supersedes[0] != "kb:older.md" {
		t.Errorf("list --json supersedes = %+v", got)
	}
}

func listJSON(t *testing.T, cfgPath, source string) []listEntryJSON {
	t.Helper()
	var buf bytes.Buffer
	if err := runList([]string{"--config", cfgPath, "--json", source}, &buf); err != nil {
		t.Fatalf("runList --json %s: %v", source, err)
	}
	var got []listEntryJSON
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("parse --json: %v\n%s", err, buf.String())
	}
	return got
}

// TestListCorpusHuman pins the human line format (`id — title`) against the
// committed corpus.
func TestListCorpusHuman(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	out := runL(t, cfgPath, "common")
	if want := "common:net/tls-termination.md — Terminate TLS at the edge"; !strings.Contains(out, want) {
		t.Errorf("want %q in output:\n%s", want, out)
	}
}

// TestListEnumeratesRawSetNotQueryFiltered proves list is mechanical
// enumeration, not retrieval: the inbox preference entry (hidden from query by
// default) is listed, and there is no ranking or filtering.
func TestListEnumeratesRawSetNotQueryFiltered(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	got := listJSON(t, cfgPath, "inbox")
	ids := map[string]listEntryJSON{}
	for _, e := range got {
		ids[e.ID] = e
	}
	for _, want := range []string{"inbox:gadget-timeout.md", "inbox:model-pref.md"} {
		if _, ok := ids[want]; !ok {
			t.Errorf("want entry %q in list; got %v", want, ids)
		}
	}
	// The preference entry is included, unlike query where it is hidden.
	if len(got) != 2 {
		t.Fatalf("inbox list = %d entries, want 2 (no pref filtering): %v", len(got), got)
	}
}

// TestListJSONFields checks the contract fields: id, resolved absolute
// location, and carried frontmatter (type/title/description), with
// generated.at present via the mtime fallback.
func TestListJSONFields(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	got := listJSON(t, cfgPath, "common")
	if len(got) != 1 {
		t.Fatalf("common list = %d, want 1", len(got))
	}
	e := got[0]
	if e.ID != "common:net/tls-termination.md" {
		t.Errorf("id = %q", e.ID)
	}
	if !filepath.IsAbs(e.Location) || !strings.HasSuffix(e.Location, filepath.Join("net", "tls-termination.md")) {
		t.Errorf("location = %q, want absolute path ending in net/tls-termination.md", e.Location)
	}
	if e.Type != "decision" || e.Title != "Terminate TLS at the edge" {
		t.Errorf("type/title = %q/%q", e.Type, e.Title)
	}
	if e.Description == "" {
		t.Errorf("description should be carried, got empty")
	}
	if e.Generated.At == "" {
		t.Errorf("generated.at should fall back to mtime, got empty")
	}
}

// TestGetJSONCarriesResolvedLocalLocation pins the navigation target that
// triage stubs use. It must be a real local path, independent of a Git host or
// branch name, so a plain editor can open a configured bundle entry.
func TestGetJSONCarriesResolvedLocalLocation(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	var buf bytes.Buffer
	if err := runGet([]string{"--config", cfgPath, "--json", "common:net/tls-termination.md"}, &buf); err != nil {
		t.Fatalf("runGet --json: %v", err)
	}
	var got struct {
		ID       string `json:"id"`
		Location string `json:"location"`
	}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("parse get --json: %v\n%s", err, buf.String())
	}
	if got.ID != "common:net/tls-termination.md" {
		t.Errorf("id = %q", got.ID)
	}
	if !filepath.IsAbs(got.Location) {
		t.Errorf("location = %q, want an absolute local path", got.Location)
	}
	if _, err := os.Stat(got.Location); err != nil {
		t.Errorf("location = %q, want a readable entry: %v", got.Location, err)
	}
}

// TestListJSONCarriesPromotion lets the candidate sieve read dispositions from
// the enumeration alone: a marked entry carries its value, and an unmarked one
// omits the field rather than reporting a default.
func TestListJSONCarriesPromotion(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	marked := listJSON(t, cfgPath, "personal")
	if len(marked) != 1 {
		t.Fatalf("personal list = %d, want 1", len(marked))
	}
	if marked[0].Promotion != "never" {
		t.Errorf("promotion = %q, want never", marked[0].Promotion)
	}

	var buf bytes.Buffer
	if err := runList([]string{"--config", cfgPath, "--json", "common"}, &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "promotion") {
		t.Errorf("an eligible entry must omit promotion, got:\n%s", buf.String())
	}
}

// TestFlagAfterPositionalOrder pins issue #42's literal contract form
// (`daim list <source> --json`) and the same sweep for the other
// single-positional commands: a flag placed after the positional must bind, not
// become a spurious second positional.
func TestFlagAfterPositionalOrder(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	// list <source> --json
	var buf bytes.Buffer
	if err := runList([]string{"--config", cfgPath, "common", "--json"}, &buf); err != nil {
		t.Fatalf("list <source> --json failed: %v", err)
	}
	if !json.Valid(buf.Bytes()) {
		t.Errorf("list <source> --json did not produce JSON:\n%s", buf.String())
	}

	// lint <source> --json (personal has one applies-to finding, so it errors,
	// but the flag must still have bound and produced JSON, not an arg error).
	buf.Reset()
	err := runLint([]string{"--config", cfgPath, "personal", "--json"}, &buf)
	if err != nil && strings.Contains(err.Error(), "requires exactly one") {
		t.Fatalf("lint <source> --json misparsed the flag as a positional: %v", err)
	}
	if !json.Valid(buf.Bytes()) {
		t.Errorf("lint <source> --json did not produce JSON:\n%s", buf.String())
	}

	// get <id> --json
	buf.Reset()
	if err := runGet([]string{"--config", cfgPath, "common:net/tls-termination.md", "--json"}, &buf); err != nil {
		t.Fatalf("get <id> --json failed: %v", err)
	}
	if !json.Valid(buf.Bytes()) {
		t.Errorf("get <id> --json did not produce JSON:\n%s", buf.String())
	}
}

// TestListPlanSourceErrors pins the out-of-scope contract: plan-mirror chunks have no
// filesystem location, so list rejects a plan source clearly.
func TestListPlanSourceErrors(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	err := runList([]string{"--config", cfgPath, "plans"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "file-tree sources") {
		t.Fatalf("plan source should error clearly about file-tree sources, got %v", err)
	}
}

func TestListUnknownSourceErrors(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	err := runList([]string{"--config", cfgPath, "nope"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "no configured source") {
		t.Fatalf("unknown source should error, got %v", err)
	}
}

// TestListGlobSymlinkExcludes is the staging-shaped regression: a glob source
// whose matched root is a symlink (the migrated-Claude-project case), with
// base-name and path excludes. list must walk through the symlink, honor both
// excludes, and derive the symlink-aware project label in the id — exercising
// the enumeration semantics the source owns end to end through the CLI.
func TestListGlobSymlinkExcludes(t *testing.T) {
	base := t.TempDir()
	// The real entry tree, symlinked into a Claude-project-shaped path.
	real := filepath.Join(base, "repo", "widget")
	writeCorpusFile(t, filepath.Join(real, "note.md"), "---\ntype: gotcha\ntitle: Kept note\n---\nbody\n")
	writeCorpusFile(t, filepath.Join(real, "CLAUDE.md"), "runtime memory, excluded by base name\n")
	writeCorpusFile(t, filepath.Join(real, "drafts", "wip.md"), "---\ntype: gotcha\ntitle: Draft\n---\nbody\n")

	projMem := filepath.Join(base, "projects", "-Users-x-git-widget", "memory")
	if err := os.MkdirAll(filepath.Dir(projMem), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, projMem); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(base, "queries.jsonl")
	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + logPath + "\n" +
		"sources:\n" +
		"  - name: inbox\n" +
		"    audience: operator\n" +
		"    role: staging\n" +
		"    glob: " + filepath.Join(base, "projects", "*", "memory") + "\n" +
		"    attribution: claude-project\n" +
		"    exclude:\n" +
		"      - \"CLAUDE.md\"\n" +
		"      - \"drafts/**\"\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	got := listJSON(t, cfgPath, "inbox")
	if len(got) != 1 {
		t.Fatalf("glob+symlink+excludes list = %d entries, want 1: %v", len(got), got)
	}
	e := got[0]
	if e.ID != "inbox:widget/note.md" {
		t.Errorf("id = %q, want inbox:widget/note.md (symlink-aware project label)", e.ID)
	}
	// The query log must be untouched: list never writes it.
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("list wrote or created the query log; stat err = %v", err)
	}
}

// writeCorpusFile writes a file, creating parent directories.
func writeCorpusFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}
