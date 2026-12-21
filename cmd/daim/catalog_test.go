package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCatalogCheck drives `daim catalog --check` through its acceptance
// criteria: it names every catalog that generation would change, exits non-zero
// only while one is stale, and writes nothing, even to an index.md that carries
// hand edits of its own. Ordinary generation is unchanged and afterwards the
// check passes.
func TestCatalogCheck(t *testing.T) {
	// Catalog paths are reported with symlinks resolved, and the temp directory
	// is itself a symlink on some platforms.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "bundle")
	entry := func(title string) string {
		return "---\ntype: gotcha\ntitle: " + title + "\ndescription: D.\napplies-to: [acme/widget]\n---\n\nbody\n"
	}
	writeCorpusFile(t, filepath.Join(root, "a.md"), entry("Alpha"))
	writeCorpusFile(t, filepath.Join(root, "sub", "b.md"), entry("Beta"))
	// A stale managed table below a hand-written note, standing in for a catalog
	// file with uncommitted edits.
	rootIndex := filepath.Join(root, "index.md")
	stale := "# Bundle\n\nA hand-written note.\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [old](old.md) | gotcha | gone |\n"
	writeCorpusFile(t, rootIndex, stale)
	subIndex := filepath.Join(root, "sub", "index.md")

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
		"sources:\n" +
		"  - {name: kb, audience: operator, role: bundle, path: " + root + ", catalogs: generated}\n" +
		// A hand-maintained bundle with no index.md anywhere: checking it would
		// report a missing file, so a clean sourceless check shows it was skipped.
		"  - {name: manual, audience: team, role: bundle, path: " + filepath.Join(base, "manual") + "}\n"
	writeCorpusFile(t, filepath.Join(base, "manual", "sub", "c.md"), entry("Gamma"))
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	catalogCmd := func(args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		err := runCatalog(append([]string{"--config", cfgPath}, args...), &out)
		return out.String(), err
	}

	out, err := catalogCmd("--check", "kb")
	if err == nil {
		t.Error("check should exit non-zero while a catalog is stale")
	}
	for _, want := range []string{
		rootIndex + ": catalog section is stale",
		subIndex + ": index.md does not exist",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check output lacks %q:\n%s", want, out)
		}
	}
	if data, err := os.ReadFile(rootIndex); err != nil || string(data) != stale {
		t.Errorf("check changed %s (err %v):\n%s", rootIndex, err, data)
	}
	if _, err := os.Stat(subIndex); !os.IsNotExist(err) {
		t.Errorf("check created %s (stat err %v)", subIndex, err)
	}
	// Without a source, the check covers every bundle with generated catalogs,
	// as a full lint does; generation still needs a source to write.
	if out, err := catalogCmd("--check"); err == nil || !strings.Contains(out, rootIndex+": catalog section is stale") {
		t.Errorf("sourceless check should report kb's stale catalog and fail (err %v):\n%s", err, out)
	}
	if _, err := catalogCmd(); err == nil {
		t.Error("generation without a source should be refused")
	}

	out, err = catalogCmd("kb")
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if !strings.Contains(out, "cataloged kb") || !strings.Contains(out, "created "+subIndex) {
		t.Errorf("generation output changed:\n%s", out)
	}
	data, err := os.ReadFile(rootIndex)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == stale || !strings.Contains(string(data), "A hand-written note.") {
		t.Errorf("generation should refresh the table and keep the note:\n%s", data)
	}

	out, err = catalogCmd("kb", "--check")
	if err != nil {
		t.Errorf("check should pass after generation: %v\n%s", err, out)
	}
	if !strings.Contains(out, "catalogs current in kb") {
		t.Errorf("check output after generation:\n%s", out)
	}
	if out, err := catalogCmd("--check"); err != nil || out != "catalogs current in kb\n" {
		t.Errorf("sourceless check should pass and skip the manual bundle (err %v):\n%s", err, out)
	}
}
