package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/lint"
)

// lintFindings drives the wired `daim lint --json` command and returns the
// decoded findings plus the command error (non-nil when findings exist).
func lintFindings(t *testing.T, cfgPath, source string) ([]lint.Finding, error) {
	t.Helper()
	var buf bytes.Buffer
	err := runLint([]string{"--config", cfgPath, "--json", source}, &buf)
	var findings []lint.Finding
	if e := json.Unmarshal(buf.Bytes(), &findings); e != nil {
		t.Fatalf("parse lint --json: %v\n%s", e, buf.String())
	}
	return findings, err
}

// TestLintCorpusDetectsAppliesTo runs lint against a committed corpus bundle.
// The personal entry's applies-to is a bare project label, not owner-qualified,
// so lint flags it and exits non-zero.
func TestLintCorpusDetectsAppliesTo(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	findings, err := lintFindings(t, cfgPath, "personal")
	if err == nil {
		t.Error("lint should exit non-zero when it reports findings")
	}
	var appliesTo int
	for _, f := range findings {
		if f.Rule == "applies-to" {
			appliesTo++
		}
	}
	if appliesTo != 1 {
		t.Errorf("want one applies-to finding on the corpus, got %d (%v)", appliesTo, findings)
	}
}

// TestLintPromotionVocabulary pins the promotion disposition gate: a declared
// value must be one a later promotion session recognizes, an absent one is
// eligible and clean, and the field itself is known (no unknown-field warning).
// Both blank forms count as declared: a bare key and an explicit empty string
// parse to the same empty value as an absent field, but they are unfinished
// edits, and passing them as eligible is the silent failure the gate exists to
// prevent.
func TestLintPromotionVocabulary(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "bundle")
	// line is the promotion frontmatter line, or "" to omit the field entirely.
	entryDoc := func(line string) string {
		s := "---\ntype: gotcha\ntitle: T\ndescription: D.\napplies-to: [acme/widget]\n"
		if line != "" {
			s += line + "\n"
		}
		return s + "---\n\nbody\n"
	}
	writeCorpusFile(t, filepath.Join(root, "held.md"), entryDoc("promotion: hold"))
	writeCorpusFile(t, filepath.Join(root, "eligible.md"), entryDoc(""))
	writeCorpusFile(t, filepath.Join(root, "bogus.md"), entryDoc("promotion: maybe-later"))
	writeCorpusFile(t, filepath.Join(root, "bare.md"), entryDoc("promotion:"))
	writeCorpusFile(t, filepath.Join(root, "blank.md"), entryDoc(`promotion: ""`))

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
		"sources:\n" +
		"  - {name: kb, audience: operator, role: bundle, path: " + root + "}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	findings, err := lintFindings(t, cfgPath, "kb")
	if err == nil {
		t.Error("an out-of-vocabulary promotion should make lint exit non-zero")
	}
	promotion := map[string]lint.Finding{}
	for _, f := range findings {
		if f.Rule == "unknown-field" {
			t.Errorf("promotion must be a known field, got %v", f)
		}
		if f.Rule == "promotion" {
			promotion[f.ID] = f
		}
	}
	want := []string{"kb:bogus.md", "kb:bare.md", "kb:blank.md"}
	if len(promotion) != len(want) {
		t.Fatalf("promotion findings = %v, want exactly %v", promotion, want)
	}
	for _, id := range want {
		f, ok := promotion[id]
		if !ok {
			t.Errorf("no promotion finding for %s", id)
			continue
		}
		if f.Severity != lint.SeverityError {
			t.Errorf("%s severity = %q, want error: a value no session recognizes reads as no disposition", id, f.Severity)
		}
	}
	// A blank declaration is reported as blank, not as an invalid value, so the
	// fix (remove the field, or finish the edit) is stated.
	for _, id := range []string{"kb:bare.md", "kb:blank.md"} {
		if msg := promotion[id].Message; !strings.Contains(msg, "declared but empty") {
			t.Errorf("%s message = %q, want it to name the blank declaration", id, msg)
		}
	}
}

// TestLintNonBundleSourcesRunIDCheckOnly pins the widened domain: any role and
// either location shape is accepted, but only id resolution applies outside a file-tree bundle.
// The corpus staging entry carries a bare (not owner-qualified) applies-to, which
// is a finding when the source is a bundle and must not be one here: its content
// is externally owned and tolerantly parsed, so daim's authoring rules would
// report defects nobody can act on.
func TestLintNonBundleSourcesRunIDCheckOnly(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	for _, name := range []string{"inbox", "plans"} {
		findings, err := lintFindings(t, cfgPath, name)
		if err != nil {
			t.Errorf("lint %s should be accepted and clean, got %v (%v)", name, err, findings)
		}
		if len(findings) != 0 {
			t.Errorf("lint %s should run id resolution only, got %v", name, findings)
		}
	}

	// The same bare applies-to in a bundle is still a finding, so the difference
	// is the source's role, not a check that stopped working.
	if _, err := lintFindings(t, cfgPath, "personal"); err == nil {
		t.Error("a bundle must still get the full checks")
	}
}

// TestLintSweepsEveryConfiguredSource pins the no-argument mode: the
// post-promotion "prove the store set is clean" invocation visits every source,
// reporting each bundle's own findings, and names no single source in its error.
func TestLintSweepsEveryConfiguredSource(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	var buf bytes.Buffer
	err := runLint([]string{"--config", cfgPath, "--json"}, &buf)
	if err == nil {
		t.Fatal("the corpus bundles carry findings, so the sweep should exit non-zero")
	}
	if !strings.Contains(err.Error(), "across") {
		t.Errorf("sweep summary = %q, want it to report a source count, not one name", err.Error())
	}
	var findings []lint.Finding
	if e := json.Unmarshal(buf.Bytes(), &findings); e != nil {
		t.Fatalf("parse sweep --json: %v\n%s", e, buf.String())
	}
	// Both bundles are visited: each corpus bundle entry has a bare applies-to.
	seen := map[string]bool{}
	for _, f := range findings {
		seen[strings.SplitN(f.ID, ":", 2)[0]] = true
	}
	for _, want := range []string{"common", "personal"} {
		if !seen[want] {
			t.Errorf("sweep missed source %q; saw %v", want, seen)
		}
	}

	// More than one positional is a usage error, not a silently ignored argument.
	if err := runLint([]string{"--config", cfgPath, "common", "personal"}, &bytes.Buffer{}); err == nil {
		t.Error("two source names should be a usage error")
	}
}

// TestLintDetectsCrossSourceDanglingID is the motivating case from the issue: a
// promotion moves an entry between bundles, and a reference held by a different
// source keeps pointing at the id that no longer exists. Detection has to be
// cross-source, since neither source alone can see the break.
func TestLintDetectsCrossSourceDanglingID(t *testing.T) {
	base := t.TempDir()
	docs := filepath.Join(base, "docs")
	kb := filepath.Join(base, "kb")
	writeCorpusFile(t, filepath.Join(docs, "note.md"),
		"---\ntype: decision\ntitle: Note\nsuperseded-by: kb:moved.md\n---\n\nbody\n")
	target := filepath.Join(kb, "moved.md")
	writeCorpusFile(t, target,
		"---\ntype: decision\ntitle: Moved\napplies-to: [acme/widget]\n---\n\nbody\n")

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
		"sources:\n" +
		"  - {name: kb, audience: team, role: bundle, path: " + kb + "}\n" +
		"  - {name: docs, audience: team, role: docs, path: " + docs + "}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// While the referent exists, the reference resolves across the source
	// boundary and there is nothing to report.
	if findings, err := lintFindings(t, cfgPath, "docs"); err != nil || len(findings) != 0 {
		t.Fatalf("resolvable cross-source ref should be clean, got %v (%v)", findings, err)
	}

	// Remove the referent, as a promotion re-id does, and the reference dangles.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	findings, err := lintFindings(t, cfgPath, "docs")
	if err == nil {
		t.Error("a dangling cross-source id should exit non-zero")
	}
	if len(findings) != 1 || findings[0].Rule != "lifecycle-id" {
		t.Fatalf("want one lifecycle-id finding, got %v", findings)
	}
	if findings[0].ID != "docs:note.md" {
		t.Errorf("finding id = %q, want the referencing entry", findings[0].ID)
	}

	// The sweep finds it without being told which source holds the reference.
	if err := runLint([]string{"--config", cfgPath}, &bytes.Buffer{}); err == nil {
		t.Error("the all-sources sweep should report the dangling id too")
	}
}

// TestLintResolvesPlanIDsIncludingShortForm covers lifecycle ids pointing into a
// plan mirror. The short form is what a human copies out of a hit list, so it
// must resolve exactly as `daim get` accepts it; only a genuinely absent chunk is
// a finding.
func TestLintResolvesPlanIDsIncludingShortForm(t *testing.T) {
	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	publishIssueFixture(t, cacheDir)

	cases := []struct {
		name         string
		ref          string
		wantFindings int
	}{
		{"short form resolves", "notes#12/body", 0},
		{"canonical form resolves", "acme/notes#12/body", 0},
		{"comment chunk resolves", "acme/notes#12/comment-555", 0},
		{"absent chunk dangles", "acme/notes#99/body", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kb := filepath.Join(t.TempDir(), "kb")
			writeCorpusFile(t, filepath.Join(kb, "a.md"),
				"---\ntype: decision\ntitle: A\napplies-to: [acme/widget]\nsuperseded-by: "+c.ref+"\n---\n\nbody\n")
			cfg := "cache_dir: " + cacheDir + "\n" +
				"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
				"sources:\n" +
				"  - {name: kb, audience: team, role: bundle, path: " + kb + "}\n" +
				"  - {name: plans, audience: operator, role: plans, repo: acme/notes}\n"
			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
				t.Fatal(err)
			}
			findings, _ := lintFindings(t, cfgPath, "kb")
			var lifecycle int
			for _, f := range findings {
				if f.Rule == "lifecycle-id" {
					lifecycle++
				}
			}
			if lifecycle != c.wantFindings {
				t.Errorf("lifecycle-id findings = %d, want %d (%v)", lifecycle, c.wantFindings, findings)
			}
		})
	}
}

// TestLintCatalogFreshness checks the catalog gate on a catalogs: generated
// bundle: a stale managed index.md is flagged; after regeneration it is clean.
func TestLintCatalogFreshness(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "bundle")
	writeCorpusFile(t, filepath.Join(root, "a.md"), "---\ntype: gotcha\ntitle: Alpha\ndescription: First.\napplies-to: [acme/widget]\n---\n\nbody\n")
	// A managed ## Entries table whose row is stale relative to a.md.
	writeCorpusFile(t, filepath.Join(root, "index.md"), "# Bundle\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [old](old.md) | gotcha | gone |\n")

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
		"sources:\n" +
		"  - {name: kb, audience: operator, role: bundle, path: " + root + ", catalogs: generated}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	findings, err := lintFindings(t, cfgPath, "kb")
	if err == nil {
		t.Error("stale catalog should make lint exit non-zero")
	}
	var catalog int
	for _, f := range findings {
		if f.Rule == "catalog" {
			catalog++
		}
	}
	if catalog != 1 {
		t.Fatalf("want one catalog finding for the stale index, got %d (%v)", catalog, findings)
	}

	// Regenerate, then lint must find the catalog fresh (no catalog finding).
	if err := runCatalog([]string{"--config", cfgPath, "kb"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	findings, _ = lintFindings(t, cfgPath, "kb")
	for _, f := range findings {
		if f.Rule == "catalog" {
			t.Errorf("catalog should be fresh after catalog, still got %v", f)
		}
	}
}

// TestLintGlobSymlinkHonorsExcludes is the staging regression for lint: a glob
// source whose matched root is a symlink, with base-name and path excludes. Lint
// must walk through the symlink (so it reports the dangling supersede link in the
// one included entry) while honoring both excludes (so the dangling links in the
// excluded files are never seen), exercising the shared enumeration end to end.
// A staging source gets the lifecycle-id check alone, which is what the assertion
// reads; the full checks belong to bundles, and a bundle is a single path.
func TestLintGlobSymlinkHonorsExcludes(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "repo", "widget")
	dangling := "superseded-by: kb:widget/gone.md\n"
	writeCorpusFile(t, filepath.Join(real, "note.md"), "---\ntype: gotcha\ntitle: Kept\n"+dangling+"---\n\nbody\n")
	writeCorpusFile(t, filepath.Join(real, "CLAUDE.md"), "---\ntype: gotcha\ntitle: Excluded by name\n"+dangling+"---\n\nbody\n")
	writeCorpusFile(t, filepath.Join(real, "drafts", "wip.md"), "---\ntype: gotcha\ntitle: Excluded by path\n"+dangling+"---\n\nbody\n")

	projMem := filepath.Join(base, "projects", "-Users-x-git-widget", "memory")
	if err := os.MkdirAll(filepath.Dir(projMem), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, projMem); err != nil {
		t.Fatal(err)
	}

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"query_log: " + filepath.Join(base, "q.jsonl") + "\n" +
		"sources:\n" +
		"  - name: kb\n" +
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

	findings, _ := lintFindings(t, cfgPath, "kb")
	if len(findings) != 1 {
		t.Fatalf("want exactly one finding (from the included entry), got %d (%v)", len(findings), findings)
	}
	if findings[0].Rule != "lifecycle-id" || findings[0].ID != "kb:widget/note.md" {
		t.Errorf("finding = %v, want a lifecycle-id finding on kb:widget/note.md (symlink walked, excludes honored)", findings[0])
	}
}
