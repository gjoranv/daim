package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/source"
)

// bundle writes files (relpath -> contents) under a temp root and returns a
// files-source provider plus its config, a role: bundle single-path source.
func bundle(t *testing.T, files map[string]string) (source.Source, config.Source) {
	t.Helper()
	return bundleNamed(t, "b", files)
}

// bundleNamed is bundle with an explicit source name, since the name is the id
// prefix and some checks depend on it.
func bundleNamed(t *testing.T, name string, files map[string]string) (source.Source, config.Source) {
	t.Helper()
	if _, ok := files["daim.yaml"]; !ok {
		files = withVocabulary(files, nil)
	}
	root := t.TempDir()
	for rel, contents := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sc := config.Source{Name: name, Audience: "operator", Role: "bundle", Path: root}
	providers, err := source.Build(&config.Config{Sources: []config.Source{sc}})
	if err != nil {
		t.Fatal(err)
	}
	return providers[0], sc
}

var seededEntryTypes = []string{"decision", "gotcha", "module-behavior", "failed-approach", "pointer", "process", "reference"}

// withVocabulary adds daim-specific metadata where a test has not written it.
// An explicit type slice replaces it so a test can model a bundle-owned
// vocabulary.
func withVocabulary(files map[string]string, entryTypes []string) map[string]string {
	copy := make(map[string]string, len(files)+1)
	for path, contents := range files {
		copy[path] = contents
	}
	defaultVocabulary := entryTypes == nil
	if defaultVocabulary {
		entryTypes = seededEntryTypes
	}
	if _, ok := copy["daim.yaml"]; ok {
		return copy
	}
	var b strings.Builder
	b.WriteString("entry_types:\n")
	for _, entryType := range entryTypes {
		b.WriteString("  - ")
		b.WriteString(entryType)
		b.WriteByte('\n')
	}
	copy["daim.yaml"] = b.String()
	if _, ok := copy["index.md"]; !ok {
		copy["index.md"] = "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n"
	}
	return copy
}

// run lints a bundle with a complete local entry-type vocabulary and returns
// findings keyed by rule. The bundle is both the target and the whole configured
// store, so lifecycle ids resolve against its own entries.
func run(t *testing.T, files map[string]string, entryTypes []string) map[string][]Finding {
	t.Helper()
	return runCfg(t, withVocabulary(files, entryTypes), config.Config{})
}

// runEphemeral lints a bundle with a declared ephemeral-link pattern list, the
// only mode in which the durability tripwire fires.
func runEphemeral(t *testing.T, files map[string]string, patterns []string) map[string][]Finding {
	t.Helper()
	return runCfg(t, files, config.Config{EphemeralLinks: patterns})
}

// runCfg lints a bundle under the given deployment configuration; the bundle
// itself is added as the only configured source.
func runCfg(t *testing.T, files map[string]string, cfg config.Config) map[string][]Finding {
	t.Helper()
	provider, sc := bundle(t, files)
	cfg.Sources = []config.Source{sc}
	findings, err := Run([]Target{{Provider: provider, Config: sc}}, []source.Source{provider}, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	byRule := map[string][]Finding{}
	for _, f := range findings {
		byRule[f.Rule] = append(byRule[f.Rule], f)
	}
	return byRule
}

func TestCleanEntryHasNoFindings(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: Clean\napplies-to: [acme/widget]\n---\n\nBody prose with a [valid link](b.md).\n",
		"b.md": "---\ntype: gotcha\ntitle: Target\n---\n\nbody\n",
	}, nil)
	if len(byRule) != 0 {
		t.Errorf("clean bundle should have no findings, got %v", byRule)
	}
}

func TestBodyH1IsFlagged(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n# Duplicate title\n\nbody\n",
	}, nil)
	if len(byRule["body-h1"]) != 1 {
		t.Errorf("want one body-h1 finding, got %v", byRule)
	}
}

func TestH1InsideCodeFenceIsIgnored(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n```sh\n# this is a shell comment, not a heading\n```\n\n## Real subheading\n",
	}, nil)
	if len(byRule["body-h1"]) != 0 {
		t.Errorf("H1-looking line inside a code fence must not be flagged, got %v", byRule)
	}
}

func TestWikilinksAreFlagged(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\nSee [[other-entry]] and [[another]].\n",
	}, nil)
	if len(byRule["wikilink"]) != 2 {
		t.Errorf("want two wikilink findings, got %v", byRule["wikilink"])
	}
}

func TestAppliesToMustBeOwnerQualified(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\napplies-to: [widget, acme/gadget]\n---\n\nbody\n",
	}, nil)
	if len(byRule["applies-to"]) != 1 {
		t.Errorf("only the bare 'widget' should be flagged, got %v", byRule["applies-to"])
	}
}

func TestUnknownFieldWarns(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\nbogus: nope\n---\n\nbody\n",
	}, nil)
	if len(byRule["unknown-field"]) != 1 {
		t.Fatalf("want one unknown-field finding, got %v", byRule)
	}
	if byRule["unknown-field"][0].Severity != SeverityWarning {
		t.Errorf("unknown field should be a warning, got %q", byRule["unknown-field"][0].Severity)
	}
}

// TestCurrentFieldVocabularyIsClean pins the allowlist against the field set the
// format now defines, so a v0.2-shaped entry lints clean. The fixture is a
// pointer entry, the one type that may carry every field at once.
func TestCurrentFieldVocabularyIsClean(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: pointer\ntitle: T\ndescription: One line.\napplies-to: [acme/widget]\n" +
			"resource: https://example.test/spec\nsources:\n  - resource: https://example.test/pr/1\n" +
			"generated: { by: agent/model-1, at: 2026-07-29T00:00:00Z }\nverified: { by: human:reviewer, at: 2026-07-29T00:00:00Z }\n" +
			"stale_after: 2026-12-01T00:00:00Z\npromotion: hold\n---\n\nbody\n",
	}, nil)
	if len(byRule) != 0 {
		t.Errorf("a v0.2-shaped entry should lint clean, got %v", byRule)
	}
}

// TestVerifiedShapesLintClean keeps verification optional while allowing one
// responsible operator event and later independent verification events.
func TestVerifiedShapesLintClean(t *testing.T) {
	byRule := run(t, map[string]string{
		"none.md": "---\ntype: decision\ntitle: No verification\ngenerated: { by: agent/model-1, at: 2026-08-31T00:00:00Z }\n---\n\nbody\n",
		"one.md":  "---\ntype: decision\ntitle: One verification\ngenerated: { by: agent/model-1, at: 2026-08-31T00:00:00Z }\nverified: { by: human:operator, at: 2026-08-31T00:00:00Z }\n---\n\nbody\n",
		"many.md": "---\ntype: decision\ntitle: Multiple verifications\ngenerated: { by: agent/model-1, at: 2026-08-31T00:00:00Z }\nverified:\n  - { by: human:operator, at: 2026-08-31T00:00:00Z }\n  - { by: human:reviewer, at: 2026-08-31T01:00:00Z }\n---\n\nbody\n",
	}, nil)
	if len(byRule) != 0 {
		t.Errorf("verified shapes should lint clean, got %v", byRule)
	}
}

// TestVerifiedStale pins the timestamp invariant: when an entry carries human
// verification, its newest human verified.at must be at or after generated.at.
// Process events do not count, an unverified entry is not judged, equal
// instants compare as instants whatever their offsets, and a malformed human
// timestamp leaves the comparison to the format warning alone.
func TestVerifiedStale(t *testing.T) {
	const gen = "generated: { by: agent/model-1, at: 2026-09-02T10:00:00Z }\n"
	cases := []struct {
		name       string
		front      string
		wantStale  int
		wantFormat int
	}{
		{"content changed after the human check", gen + "verified: { by: human:operator, at: 2026-09-01T10:00:00Z }\n", 1, 0},
		{"equal instants with different offsets", "generated: { by: agent/model-1, at: 2026-09-01T12:00:00+02:00 }\nverified: { by: human:operator, at: 2026-09-01T10:00:00Z }\n", 0, 0},
		{"process-only verification is not review", gen + "verified: { by: process:ci, at: 2026-08-01T00:00:00Z }\n", 0, 0},
		{"several human events, one of them current", gen + "verified:\n  - { by: human:operator, at: 2026-08-01T00:00:00Z }\n  - { by: human:reviewer, at: 2026-09-03T00:00:00Z }\n", 0, 0},
		{"stale human event beside a current process event", gen + "verified:\n  - { by: human:operator, at: 2026-08-01T00:00:00Z }\n  - { by: process:ci, at: 2026-09-03T00:00:00Z }\n", 1, 0},
		{"unverified entry", gen, 0, 0},
		{"malformed human timestamp reports only the format", gen + "verified:\n  - { by: human:operator, at: 2026-08-01 }\n  - { by: human:reviewer, at: 2026-09-03T00:00:00Z }\n", 0, 1},
		{"human event without an instant reports the format", gen + "verified: { by: human:operator }\n", 0, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			byRule := run(t, map[string]string{
				"a.md": "---\ntype: decision\ntitle: T\n" + tc.front + "---\n\nbody\n",
			}, nil)
			if got := byRule["verified-stale"]; len(got) != tc.wantStale {
				t.Errorf("verified-stale findings = %v, want %d", got, tc.wantStale)
			} else if tc.wantStale == 1 && got[0].Severity != SeverityError {
				t.Errorf("verified-stale severity = %q, want error", got[0].Severity)
			}
			if got := byRule["timestamp-format"]; len(got) != tc.wantFormat {
				t.Errorf("timestamp-format findings = %v, want %d", got, tc.wantFormat)
			}
		})
	}
}

// TestDateOnlyTimestampsWarnOnlyInManagedBundles keeps the authoring gate strict
// without making legacy or external content unreadable. Each timestamp field is
// checked, including both accepted shapes of verified.
func TestDateOnlyTimestampsWarnOnlyInManagedBundles(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\ngenerated: { by: agent/model-1, at: 2026-07-29 }\n" +
			"verified:\n  - { by: human:reviewer, at: 2026-07-30 }\n  - { by: human:other, at: 2026-07-31 }\n" +
			"stale_after: 2026-12-01\n---\n\nbody\n",
	}, nil)
	findings := byRule["timestamp-format"]
	if len(findings) != 4 {
		t.Fatalf("date-only timestamps = %v, want one warning per value", findings)
	}
	for _, finding := range findings {
		if finding.Severity != SeverityWarning {
			t.Errorf("timestamp finding severity = %q, want warning", finding.Severity)
		}
	}
}

func TestManagedBundleRejectsNestedMetadata(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\nmetadata:\n  generated: { by: agent/model-1, at: 2026-07-29 }\n" +
			"  verified: { by: human:reviewer, at: 2026-07-30 }\n  stale_after: 2026-12-01\n---\n\nbody\n",
	}, nil)
	findings := byRule["metadata"]
	if len(findings) != 1 {
		t.Fatalf("nested metadata in a managed bundle = %v, want one finding", findings)
	}
	if findings[0].Severity != SeverityError {
		t.Errorf("nested metadata severity = %q, want error", findings[0].Severity)
	}
}

// A field declared at both levels resolves to the top-level value, so the nested
// one is silently dropped. Reporting it is what keeps the fallback read from
// hiding a contradictory entry.
func TestMetadataConflictWarns(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\npromotion: hold\n" +
			"metadata:\n  type: decision\n  promotion: never\n  description: only here\n---\n\nbody\n",
	}, nil)
	conflicts := byRule["metadata-conflict"]
	if len(conflicts) != 2 {
		t.Fatalf("want conflicts for type and promotion only, got %v", byRule)
	}
	for _, f := range conflicts {
		if f.Severity != SeverityWarning {
			t.Errorf("a deterministically resolved conflict is a warning, got %q", f.Severity)
		}
	}
	joined := conflicts[0].Message + conflicts[1].Message
	for _, want := range []string{`"promotion"`, `"type"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("messages should name %s: %q", want, joined)
		}
	}
	// The nested-only field is read, not reported: that is the fallback working.
	if strings.Contains(joined, "description") {
		t.Errorf("a nested-only field is not a conflict: %q", joined)
	}
}

// A legacy name is read from either level too, so declaring it at both is the same
// silent drop and gets the same finding.
func TestMetadataConflictCoversLegacyNames(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\ntimestamp: 2026-07-29\nmetadata:\n  timestamp: 2020-01-01\n---\n\nbody\n",
	}, nil)
	if len(byRule["metadata-conflict"]) != 1 {
		t.Fatalf("want one conflict for the nested legacy name, got %v", byRule)
	}
}

// A nested `metadata` key is never read as a second nesting level, so it must not
// be reported as conflicting with the top-level `metadata` that contains it.
func TestNestedMetadataKeyIsNotAConflict(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\nmetadata:\n  metadata:\n    type: decision\n---\n\nbody\n",
	}, nil)
	if len(byRule["metadata-conflict"]) != 0 {
		t.Errorf("metadata itself should not self-conflict, got %v", byRule["metadata-conflict"])
	}
}

// TestLegacyFieldWarns keeps the retired names distinguishable from a typo: the
// tolerant parser still reads them, so the finding names the replacement rather
// than calling the field unknown.
func TestLegacyFieldWarns(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\ntimestamp: 2026-07-29\nsource: https://example.test/pr/1\n" +
			"origin: someone\nvalid-until: 2026-12-01\nreviewed: true\n---\n\nbody\n",
	}, nil)
	if len(byRule["legacy-field"]) != 5 {
		t.Fatalf("want a finding per retired field, got %v", byRule)
	}
	if len(byRule["unknown-field"]) != 0 {
		t.Errorf("a retired field is not unknown, got %v", byRule["unknown-field"])
	}
	for _, f := range byRule["legacy-field"] {
		if f.Severity != SeverityWarning {
			t.Errorf("retired field should be a warning, got %q", f.Severity)
		}
	}
	var messages []string
	for _, f := range byRule["legacy-field"] {
		messages = append(messages, f.Message)
	}
	joined := strings.Join(messages, "\n")
	for _, want := range []string{
		`"timestamp" is retired; write generated instead`,
		`"source" is retired; write sources instead`,
		`"origin" is retired; write sources[].author instead`,
		`"valid-until" is retired; write stale_after instead`,
		`"reviewed" is retired; write verified instead`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("findings should name the replacement %q, got:\n%s", want, joined)
		}
	}
}

// TestRootIndexFrontmatterTolerated pins the complete OKF root-index vocabulary.
func TestRootIndexFrontmatterTolerated(t *testing.T) {
	byRule := run(t, map[string]string{
		"index.md": "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n",
		"a.md":     "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
	}, nil)
	if len(byRule) != 0 {
		t.Errorf("a root index.md declaring the bundle contract should lint clean, got %v", byRule)
	}
}

func TestRootIndexOKFVersionValidation(t *testing.T) {
	tests := []struct {
		name    string
		index   string
		message string
	}{
		{"supported", "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n", ""},
		{"future minor", "---\nokf_version: \"0.3\"\n---\n\n# Bundle\n", "unsupported"},
		{"malformed", "---\nokf_version: next\n---\n\n# Bundle\n", "quoted major.minor"},
		{"missing", "---\n---\n\n# Bundle\n", "must declare"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			byRule := run(t, map[string]string{
				"index.md": tc.index,
				"a.md":     "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
			}, nil)
			got := byRule["index-frontmatter"]
			if tc.message == "" {
				if len(got) != 0 {
					t.Fatalf("supported version should lint clean, got %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Severity != SeverityError || !strings.Contains(got[0].Message, tc.message) {
				t.Fatalf("version finding = %v, want one error containing %q", got, tc.message)
			}
		})
	}
}

func TestManagedBundleRequiresCompleteVocabulary(t *testing.T) {
	byRule := runCfg(t, map[string]string{
		"index.md":  "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n",
		"daim.yaml": "entry_types: []\n",
		"a.md":      "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
	}, config.Config{})
	if len(byRule["entry-types"]) != 1 {
		t.Errorf("a managed bundle without daim.yaml entry_types should be rejected, got %v", byRule)
	}
}

func TestManagedBundleMetadataSchemaIsStrict(t *testing.T) {
	byRule := runCfg(t, map[string]string{
		"index.md":  "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n",
		"daim.yaml": "entry_types: [gotcha]\nowner: team\n",
		"a.md":      "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
	}, config.Config{})
	if len(byRule["bundle-metadata"]) != 1 {
		t.Errorf("unknown daim.yaml field should be rejected, got %v", byRule)
	}
}

func TestIndexFrontmatterIsBoundedToTheRootAndTheVersion(t *testing.T) {
	// An extra field in the root index.md violates its strict OKF structure.
	byRule := run(t, map[string]string{
		"index.md": "---\nokf_version: \"0.2\"\nentry_types: [gotcha]\ntype: gotcha\n---\n\n# Bundle\n",
		"a.md":     "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
	}, nil)
	if len(byRule["index-frontmatter"]) != 2 {
		t.Fatalf("want one index-frontmatter finding per extra field, got %v", byRule)
	}

	// A subdirectory index.md: the format permits frontmatter in the root only.
	byRule = run(t, map[string]string{
		"index.md":     "---\nokf_version: \"0.2\"\n---\n\n# Bundle\n",
		"net/index.md": "---\nokf_version: \"0.2\"\n---\n\n# Net\n",
		"net/tls.md":   "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
	}, nil)
	if len(byRule["index-frontmatter"]) != 1 {
		t.Fatalf("want one index-frontmatter finding for the subdirectory block, got %v", byRule)
	}
	if !strings.Contains(byRule["index-frontmatter"][0].Message, "bundle-root") {
		t.Errorf("message should say only a bundle-root index.md may carry frontmatter, got %q", byRule["index-frontmatter"][0].Message)
	}
}

// A milestone line carrying its own ISO date under a section heading that says a
// different one is the loud shape of the log-misplacement incidents: today's line
// appended to the end of an older section.
func TestLogMilestoneDateMustMatchItsSection(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
		"log.md": "# Change log\n\n## 2026-08-19\n\n- Capture batch of three entries.\n\n" +
			"## 2026-06-14\n\n- Bundle bootstrapped.\n- Capture batch of two entries (2026-08-19).\n" +
			"- Promotion batch, held over from 2026-08-17 and landed 2026-08-18.\n",
	}, nil)
	got := byRule["log-date"]
	if len(got) != 2 {
		t.Fatalf("want one log-date finding per misplaced line, got %v", got)
	}
	for _, f := range got {
		if f.Severity != SeverityWarning {
			t.Errorf("a misplaced log line is a warning, got %q", f.Severity)
		}
	}
	// Both dates belong in the message: the fix is to move the line, and that
	// needs the section it is in as much as the date it claims.
	for _, want := range []string{"2026-08-19", "2026-06-14"} {
		if !strings.Contains(got[0].Message, want) {
			t.Errorf("message should name %q: %q", want, got[0].Message)
		}
	}
	// A line carrying several foreign dates is one misplacement, so it is reported
	// once, named by the first mismatch rather than repeated per date.
	if !strings.Contains(got[1].Message, "2026-08-17") || strings.Contains(got[1].Message, "2026-08-18") {
		t.Errorf("a multi-date line should be reported once, by its first mismatch: %q", got[1].Message)
	}
}

// The check reads dates only where a date heading gives it something to compare
// against, and says nothing about a dateless line: the quiet shape of the same
// incident is invisible here, which is why the placement rule lives in the
// capture flow.
func TestLogDatesThatAgreeOrHaveNoSectionAreClean(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
		"log.md": "# Change log\n\nPreamble mentioning 2026-01-01 before any section.\n\n" +
			"## 2026-08-19\n\n- Promotion batch of two entries.\n- Backfilled the 2026-08-19 landing.\n\n" +
			"## Notes\n\n- The 2026-06-14 bootstrap predates this log.\n",
	}, nil)
	if len(byRule["log-date"]) != 0 {
		t.Errorf("want no log-date findings, got %v", byRule["log-date"])
	}
}

func TestMissingAndUnparseableFrontmatter(t *testing.T) {
	// No frontmatter block at all: frontmatter error plus missing type.
	byRule := run(t, map[string]string{"a.md": "Just prose, no frontmatter.\n"}, nil)
	if len(byRule["frontmatter"]) != 1 || len(byRule["type"]) != 1 {
		t.Errorf("no-frontmatter entry should flag frontmatter+type, got %v", byRule)
	}

	// Malformed YAML: a frontmatter parse error.
	byRule = run(t, map[string]string{"a.md": "---\ntype: [unterminated\n---\n\nbody\n"}, nil)
	if len(byRule["frontmatter"]) != 1 {
		t.Errorf("malformed frontmatter should flag a parse error, got %v", byRule)
	}
}

func TestRelativeLinkResolution(t *testing.T) {
	// Broken link -> flagged; external and anchor links -> ignored.
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n[missing](gone.md) [ext](https://x.test) [anchor](#section)\n",
	}, nil)
	if len(byRule["relative-link"]) != 1 {
		t.Errorf("only the broken relative link should be flagged, got %v", byRule["relative-link"])
	}
}

func TestBrokenRelativeImageIsFlagged(t *testing.T) {
	// Image links are checked deliberately: a broken relative image path is a
	// defect too, so mdLinkRe matches ![alt](path) on purpose.
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n![diagram](missing.png)\n",
	}, nil)
	if len(byRule["relative-link"]) != 1 {
		t.Errorf("a broken relative image should be flagged, got %v", byRule["relative-link"])
	}
}

func TestRelativeLinkEscapingRootIsFlagged(t *testing.T) {
	// The escape target must exist (so it is the escape, not non-existence, that
	// trips the check): write it outside the bundle root, then link up to it.
	provider, sc := bundle(t, map[string]string{
		"sub/a.md": "---\ntype: gotcha\ntitle: T\n---\n\n[up](../../outside.md)\n",
	})
	outside := filepath.Join(filepath.Dir(sc.Path), "outside.md")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	findings, err := Run([]Target{{Provider: provider, Config: sc}}, []source.Source{provider}, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var escapes int
	for _, f := range findings {
		if f.Rule == "relative-link" {
			escapes++
		}
	}
	if escapes != 1 {
		t.Errorf("a link escaping the bundle root should be flagged, got %d (%v)", escapes, findings)
	}
}

// TestSplitLinkIsRejectedWithItsLine covers the shapes Obsidian and IntelliJ
// refuse to render, and pins the reported file line in each layout. The offset
// is measured on the bytes the frontmatter split consumed, so the blank line
// after the frontmatter and a fenced block before the link must not shift it.
func TestSplitLinkIsRejectedWithItsLine(t *testing.T) {
	const frontmatter = "---\ntype: gotcha\ntitle: T\n---\n"
	cases := []struct {
		name string
		body string
		line int
	}{
		{"break inside the label", "\n[a broken\nlabel](a.md)\n", 6},
		{"fenced block before the link", "\n```sh\necho hi\n```\n\n[a broken\nlabel](a.md)\n", 10},
		{"break between ] and (", "\n[label]\n(a.md)\n", 6},
		{"CRLF between ] and (", "\n[label]\r\n(a.md)\n", 6},
		{"break inside the parentheses", "\nSee [label](\nhttps://x.test) now.\n", 6},
		{"break in the middle of the target", "\n[label](docs/\nentry.md)\n", 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			byRule := run(t, map[string]string{"a.md": frontmatter + tc.body}, nil)
			got := byRule["split-link"]
			if len(got) != 1 {
				t.Fatalf("split-link findings = %v, want exactly one", got)
			}
			f := got[0]
			if f.Severity != SeverityError {
				t.Errorf("severity = %q, want error", f.Severity)
			}
			if !strings.HasSuffix(f.Location, "a.md") {
				t.Errorf("location = %q, want the entry file", f.Location)
			}
			if want := fmt.Sprintf("lines %d-%d", tc.line, tc.line+1); !strings.Contains(f.Message, want) {
				t.Errorf("message = %q, want it to name %s", f.Message, want)
			}
		})
	}
}

// TestSplitLinkLeavesIntactAndReferenceLinksAlone keeps the rule narrow: a link
// on one line, a reference-style link, a bracketed word followed by an ordinary
// parenthetical, and anything inside a code fence are not split links.
func TestSplitLinkLeavesIntactAndReferenceLinksAlone(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n" +
			"Same line: [rel](a.md) and [abs](https://x.test) and ![img](a.md).\n\n" +
			"Reference style: [text][ref] and [text]\n[ref].\n\n" +
			"[ref]: https://x.test\n\n" +
			"A bracketed word [optional]\n(see below) and one before a blank line [note]\n\n(aside.md)\n\n" +
			"```md\n[inside a\nfence](a.md)\n```\n",
	}, nil)
	if got := byRule["split-link"]; len(got) != 0 {
		t.Errorf("no split-link finding expected, got %v", got)
	}
	if got := byRule["relative-link"]; len(got) != 0 {
		t.Errorf("no relative-link finding expected, got %v", got)
	}
}

func TestDanglingLifecycleIDIsFlagged(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: A\nsuperseded-by: b:gone.md\n---\n\nbody\n",
		"b.md": "---\ntype: gotcha\ntitle: B\n---\n\nbody\n",
	}, nil)
	if len(byRule["lifecycle-id"]) != 1 {
		t.Fatalf("want one lifecycle-id finding, got %v", byRule)
	}
	f := byRule["lifecycle-id"][0]
	if f.Severity != SeverityError {
		t.Errorf("severity = %q, want error", f.Severity)
	}
	// The report has to name both the referencing entry and the dangling id, or
	// the operator cannot find the reference to heal.
	if f.ID != "b:a.md" {
		t.Errorf("finding id = %q, want the referencing entry b:a.md", f.ID)
	}
	if !strings.Contains(f.Message, "b:gone.md") || !strings.Contains(f.Message, "superseded-by") {
		t.Errorf("message = %q, want it to name the field and the dangling id", f.Message)
	}
}

func TestResolvedLifecycleIDsAreClean(t *testing.T) {
	// Both ends of the link, each pointing at an entry that exists.
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: A\nsuperseded-by: b:b.md\n---\n\nbody\n",
		"b.md": "---\ntype: gotcha\ntitle: B\nsupersedes: b:a.md\n---\n\nbody\n",
	}, nil)
	if len(byRule) != 0 {
		t.Errorf("resolvable links should be clean, got %v", byRule)
	}
}

func TestLifecycleIssueAliasesMatchGetResolution(t *testing.T) {
	for _, test := range []struct {
		name, repo, reference, exactRepo string
		resolves                         bool
	}{
		{"qualified source", "github.com/acme/notes", "acme/notes", "", true},
		{"shorthand source", "acme/notes", "github.com/acme/notes", "", true},
		{"Enterprise host spelling", "GitHub.acme.test/Acme/Notes", "github.acme.test/Acme/Notes", "", true},
		{"exact qualified prefix", "acme/notes", "github.com/acme/notes", "github.com/acme/notes", false},
		{"exact shorthand prefix", "github.com/acme/notes", "acme/notes", "acme/notes", false},
		{"Enterprise host isolation", "github.acme.test/acme/notes", "acme/notes", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, sc := bundle(t, map[string]string{
				"entry.md": "---\ntype: gotcha\ntitle: Entry\nsuperseded-by: " + test.reference + "#54/body\nsupersedes: [" + test.reference + "#54/comment-123]\n---\n\nBody.\n",
			})
			cfg := &config.Config{CacheDir: t.TempDir(), Sources: []config.Source{
				sc, {Name: "issues", Audience: "team", Role: "plans", Repo: test.repo},
			}}
			issue := `{"number":54,"title":"Issue","body":"Body.","url":"https://example.test/notes/issues/54","state":"OPEN","createdAt":"2026-07-01T10:00:00Z","updatedAt":"2026-07-01T10:00:00Z",` +
				`"comments":[{"id":"comment","body":"Comment.","url":"https://example.test/notes/issues/54#issuecomment-123","createdAt":"2026-07-02T10:00:00Z"}]}`
			cachetest.Publish(t, cfg.CacheDir, cfg.Sources[1], map[string]string{"54.json": issue})
			if test.exactRepo != "" {
				exact := config.Source{Name: "exact", Audience: "team", Role: "plans", Repo: test.exactRepo}
				cfg.Sources = append(cfg.Sources, exact)
				cachetest.Publish(t, cfg.CacheDir, exact, nil)
			}
			providers, err := source.Build(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, chunk := range []string{"body", "comment-123"} {
				id := test.reference + "#54/" + chunk
				found := false
				for _, provider := range providers {
					if !provider.Owns(id) {
						continue
					}
					_, ok, err := provider.Get(id)
					if err != nil {
						t.Fatal(err)
					}
					found = found || ok
				}
				if found != test.resolves {
					t.Fatalf("get resolution for %s = %v, want %v", id, found, test.resolves)
				}
			}
			findings, err := Run([]Target{{Provider: providers[0], Config: sc}}, providers, cfg)
			if err != nil {
				t.Fatal(err)
			}
			var lifecycle []Finding
			for _, finding := range findings {
				if finding.Rule == "lifecycle-id" {
					lifecycle = append(lifecycle, finding)
				}
			}
			want := 2
			if test.resolves {
				want = 0
			}
			if len(lifecycle) != want {
				t.Fatalf("lint resolution disagrees with get: %+v; want %d lifecycle findings", lifecycle, want)
			}
		})
	}
}

func TestSupersedesChecksEveryValue(t *testing.T) {
	// A list form: each value is resolved, so one bad id among good ones is found.
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: A\nsupersedes: [b:b.md, b:gone.md]\n---\n\nbody\n",
		"b.md": "---\ntype: gotcha\ntitle: B\n---\n\nbody\n",
	}, nil)
	if len(byRule["lifecycle-id"]) != 1 {
		t.Fatalf("want one finding for the unresolvable value only, got %v", byRule)
	}
	if !strings.Contains(byRule["lifecycle-id"][0].Message, "b:gone.md") {
		t.Errorf("message = %q, want the unresolvable id", byRule["lifecycle-id"][0].Message)
	}
}

// TestLifecycleIDsUseConfiguredSourceNames pins that the detector covers every
// id daim can mint. Config constrains a source name only to be non-empty and
// unique, and a files id is that name verbatim plus ":" plus the relative path,
// so a name carrying characters no generic grammar admits (here a slash) still
// mints real ids. Missing them would skip exactly the dangling references this
// check exists to find.
func TestLifecycleIDsUseConfiguredSourceNames(t *testing.T) {
	const name = "team/docs"
	files := map[string]string{
		"a.md":    "---\ntype: gotcha\ntitle: A\nsuperseded-by: " + name + ":gone.md\n---\n\nbody\n",
		"live.md": "---\ntype: gotcha\ntitle: Live\nsuperseded-by: " + name + ":a.md\n---\n\nbody\n",
		// A note that merely opens with the source name is prose, not an id: the
		// remainder is whitespace-separated words, not a path.
		"prose.md": "---\ntype: gotcha\ntitle: Prose\nsuperseded-by: " + name + ": see the rewrite\n---\n\nbody\n",
	}
	provider, sc := bundleNamed(t, name, files)
	cfg := &config.Config{Sources: []config.Source{sc}}
	findings, err := Run([]Target{{Provider: provider, Config: sc}}, []source.Source{provider}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var lifecycle []Finding
	for _, f := range findings {
		if f.Rule == "lifecycle-id" {
			lifecycle = append(lifecycle, f)
		}
	}
	if len(lifecycle) != 1 {
		t.Fatalf("want one finding (the dangling id only), got %v", lifecycle)
	}
	if !strings.Contains(lifecycle[0].Message, name+":gone.md") {
		t.Errorf("message = %q, want the dangling id", lifecycle[0].Message)
	}
	if lifecycle[0].ID != name+":a.md" {
		t.Errorf("finding id = %q, want the referencing entry", lifecycle[0].ID)
	}
}

// TestUnconfiguredSourcePrefixStillDangles is why prefix matching alone is not
// enough: a reference whose source no longer exists in the config is the most
// broken kind of stored id, so the grammar has to catch what the configured-name
// test cannot.
func TestUnconfiguredSourcePrefixStillDangles(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: A\nsuperseded-by: retired:gone.md\n---\n\nbody\n",
	}, nil)
	if len(byRule["lifecycle-id"]) != 1 {
		t.Fatalf("a reference into an unconfigured source must dangle, got %v", byRule)
	}
}

func TestNonIDLifecycleValuesAreIgnored(t *testing.T) {
	// These fields legitimately carry external refs and human notes. Resolving
	// those would report defects that are not defects, so only id-shaped values
	// are checked.
	for _, value := range []string{
		"https://example.test/widget/pull/12",
		"mailto:someone@example.test",
		"the new gateway decision doc",
		"replaced upstream; see the 2026 rewrite",
	} {
		byRule := run(t, map[string]string{
			"a.md": "---\ntype: gotcha\ntitle: A\nsuperseded-by: " + value + "\n---\n\nbody\n",
		}, nil)
		if len(byRule["lifecycle-id"]) != 0 {
			t.Errorf("superseded-by %q must not be treated as an id, got %v", value, byRule["lifecycle-id"])
		}
	}
}

func TestTypeVocabularyGate(t *testing.T) {
	files := map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\nbody\n",
		"b.md": "---\ntype: musings\ntitle: U\n---\n\nbody\n",
	}
	// The bundle owns its complete vocabulary, so types from another bundle are
	// rejected rather than accepted through an installation-wide union.
	if got := run(t, files, nil)["type"]; len(got) != 1 {
		t.Errorf("the seeded vocabulary should reject musings, got %v", got)
	}
	if got := run(t, files, []string{"gotcha", "musings"})["type"]; len(got) != 0 {
		t.Errorf("a declared local type should pass, got %v", got)
	}
}

func TestManagedBundlesUseDistinctTypeVocabularies(t *testing.T) {
	left, leftConfig := bundleNamed(t, "engineering", withVocabulary(map[string]string{
		"decision.md": "---\ntype: decision\ntitle: Decision\n---\n\nbody\n",
		"position.md": "---\ntype: position\ntitle: Position\n---\n\nbody\n",
	}, []string{"decision"}))
	right, rightConfig := bundleNamed(t, "trading", withVocabulary(map[string]string{
		"position.md": "---\ntype: position\ntitle: Position\n---\n\nbody\n",
		"decision.md": "---\ntype: decision\ntitle: Decision\n---\n\nbody\n",
	}, []string{"position"}))
	cfg := &config.Config{Sources: []config.Source{leftConfig, rightConfig}}
	findings, err := Run(
		[]Target{{Provider: left, Config: leftConfig}, {Provider: right, Config: rightConfig}},
		[]source.Source{left, right}, cfg,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"engineering:position.md": false,
		"trading:decision.md":     false,
	}
	for _, finding := range findings {
		if finding.Rule != "type" {
			t.Errorf("unexpected finding %v", finding)
			continue
		}
		if _, ok := want[finding.ID]; !ok {
			t.Errorf("type finding for %q, want one of %v", finding.ID, want)
			continue
		}
		want[finding.ID] = true
	}
	for id, found := range want {
		if !found {
			t.Errorf("want a type finding for %q, got %v", id, findings)
		}
	}
}

func TestNonBundleSourcesDoNotNeedATypeContract(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "external.md")
	if err := os.WriteFile(path, []byte("---\ntype: externally-owned\ntitle: External\ngenerated: { at: 2026-07-29 }\nstale_after: 2026-12-01\n---\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := config.Source{Name: "external", Audience: "team", Role: "docs", Path: root}
	providers, err := source.Build(&config.Config{Sources: []config.Source{sc}})
	if err != nil {
		t.Fatal(err)
	}
	findings, err := Run([]Target{{Provider: providers[0], Config: sc}}, providers, &config.Config{Sources: []config.Source{sc}})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Errorf("external docs should remain tolerant, got %v", findings)
	}
}

// `resource` belongs to the pointer type alone: it names the source of truth the
// entry defers to, which a process or gotcha entry has no such thing to name.
func TestResourceIsPointerOnly(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: process\ntitle: A\nresource: https://example.test/spec\n---\n\nbody\n",
		"b.md": "---\ntype: pointer\ntitle: B\nresource: https://example.test/spec\n---\n\nbody\n",
	}, nil)
	got := byRule["resource"]
	if len(got) != 1 {
		t.Fatalf("only the process entry should be flagged, got %v", got)
	}
	if got[0].Severity != SeverityError {
		t.Errorf("a misplaced resource is an error, got %q", got[0].Severity)
	}
	// The finding has to name where the value should have gone instead, since the
	// fix depends on what the link is: provenance or a body reference.
	for _, want := range []string{"pointer", "sources", "body"} {
		if !strings.Contains(got[0].Message, want) {
			t.Errorf("message should name %q as part of the fix: %q", want, got[0].Message)
		}
	}
}

// The converse of the pointer-only rule, which together make it biconditional:
// `resource` if and only if `type: pointer`. Only b.md satisfies it. A nested
// resource is not what the entry declares; a bare key declares nothing; and a
// bare key over a nested value is the worst of the three, since the empty top
// level is what every read path resolves to.
func TestPointerNeedsResource(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: pointer\ntitle: A\n---\n\nbody\n",
		"b.md": "---\ntype: pointer\ntitle: B\nresource: https://example.test/spec\n---\n\nbody\n",
		"c.md": "---\ntype: pointer\ntitle: C\nmetadata:\n  resource: https://example.test/spec\n---\n\nbody\n",
		"d.md": "---\ntype: pointer\ntitle: D\nresource:\n---\n\nbody\n",
		"e.md": "---\ntype: pointer\ntitle: E\nresource:\nmetadata:\n  resource: https://example.test/spec\n---\n\nbody\n",
	}, nil)
	got := byRule["resource"]
	if len(got) != 4 {
		t.Fatalf("want every pointer but b.md flagged, got %v", got)
	}
	for _, f := range got {
		if f.Severity != SeverityError {
			t.Errorf("a pointer with nothing to defer to is an error, got %q", f.Severity)
		}
		if !strings.Contains(f.Message, "non-empty top-level resource") {
			t.Errorf("message should name the field the fix adds: %q", f.Message)
		}
	}
}

// generated.by carries the producer's version, since a session knows its own
// model and calibration by producer needs it. The exemptions are structural:
// human and process actors have no version to name.
func TestGeneratedByNeedsAVersion(t *testing.T) {
	byRule := run(t, map[string]string{
		"bare.md":      "---\ntype: gotcha\ntitle: A\ngenerated: { by: claude-code, at: 2026-08-23 }\n---\n\nbody\n",
		"versioned.md": "---\ntype: gotcha\ntitle: B\ngenerated: { by: claude-code/opus-5, at: 2026-08-23 }\n---\n\nbody\n",
		// The historical form: the producer is known, the version is not, and
		// "unknown" says so in the convention rather than dropping the field.
		"unknown.md": "---\ntype: gotcha\ntitle: F\ngenerated: { by: claude-code/unknown, at: 2026-08-23 }\n---\n\nbody\n",
		"human.md":   "---\ntype: gotcha\ntitle: C\ngenerated: { by: human:gjoranv, at: 2026-08-23 }\n---\n\nbody\n",
		"process.md": "---\ntype: gotcha\ntitle: D\ngenerated: { by: process:migration, at: 2026-08-23 }\n---\n\nbody\n",
		"absent.md":  "---\ntype: gotcha\ntitle: E\n---\n\nbody\n",
		// A trailing slash is the half-finished edit the rule aims at, not a version.
		"truncated.md": "---\ntype: gotcha\ntitle: G\ngenerated: { by: claude-code/, at: 2026-08-23 }\n---\n\nbody\n",
	}, nil)
	got := byRule["actor-version"]
	if len(got) != 2 {
		t.Fatalf("the bare producer and the truncated version should be flagged, got %v", got)
	}
	for _, f := range got {
		if f.Severity != SeverityWarning {
			t.Errorf("an out-of-convention actor is a warning, got %q", f.Severity)
		}
		if !strings.Contains(f.Message, "<producer>/<version>") {
			t.Errorf("message should name the convention: %q", f.Message)
		}
	}
}

// A source on a surface the deployment declared ephemeral is warned: the link
// would stop answering before the entry stops being read. Matching is
// case-insensitive, since the same host in mixed case is the same surface.
func TestEphemeralSourceLinkWarns(t *testing.T) {
	files := map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: A\nsources:\n" +
			"  - resource: https://github.com/acme/widget/pull/12\n" +
			"  - resource: https://Ci.example.com/pipeline/acme/run/01HRUN\n---\n\nbody\n",
	}
	byRule := runEphemeral(t, files, []string{"ci.example.com/pipeline/*/run/"})
	got := byRule["ephemeral-link"]
	if len(got) != 1 {
		t.Fatalf("want the run link flagged and the PR link left alone, got %v", got)
	}
	if got[0].Severity != SeverityWarning {
		t.Errorf("an expiring source link is a warning, got %q", got[0].Severity)
	}
	// The message has to name the offending item and the pattern that matched, or
	// the fixer cannot tell which source to re-cite.
	for _, want := range []string{"Ci.example.com/pipeline/acme/run/01HRUN", "ci.example.com/pipeline/*/run/", "issue or record", "body"} {
		if !strings.Contains(got[0].Message, want) {
			t.Errorf("message should name %q: %q", want, got[0].Message)
		}
	}

	// The same bundle with no declared patterns: durability goes unchecked rather
	// than guessed at.
	if got := run(t, files, nil)["ephemeral-link"]; len(got) != 0 {
		t.Errorf("no configured patterns means no check, got %v", got)
	}
}

func TestEphemeralPatternMatching(t *testing.T) {
	tests := []struct {
		name    string
		link    string
		pattern string
		matches bool
	}{
		{
			name:    "literal substring remains compatible",
			link:    "https://CI.example.com/pipeline/acme/run/42",
			pattern: "ci.example.com/pipeline/",
			matches: true,
		},
		{
			name:    "wildcard spans variable path segments",
			link:    "https://CI.example.com/stack/team/service/run/42",
			pattern: "ci.example.com/stack/*/run/",
			matches: true,
		},
		{
			name:    "wildcard can match no characters",
			link:    "https://ci.example.com/stack//run/42",
			pattern: "ci.example.com/stack/*/run/",
			matches: true,
		},
		{
			name:    "multiple wildcards preserve order",
			link:    "https://ci.example.com/stack/team/run/42/log/summary",
			pattern: "ci.example.com/*/run/*/log/",
			matches: true,
		},
		{
			name:    "question marks match literally",
			link:    "https://ci.example.com/runs?state",
			pattern: "ci.example.com/runs?state",
			matches: true,
		},
		{
			name:    "question marks are not wildcards",
			link:    "https://ci.example.com/runsXstate",
			pattern: "ci.example.com/runs?state",
			matches: false,
		},
		{
			name:    "character classes match literally",
			link:    "https://ci.example.com/run[0-9]",
			pattern: "ci.example.com/run[0-9]",
			matches: true,
		},
		{
			name:    "character classes are literal",
			link:    "https://ci.example.com/run7",
			pattern: "ci.example.com/run[0-9]",
			matches: false,
		},
		{
			name:    "regular expression syntax is literal",
			link:    "https://ci.example.com/run/42",
			pattern: `ci\.example\.com/run/\d+`,
			matches: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pattern, got := matchEphemeral(test.link, []string{test.pattern})
			if got != test.matches {
				t.Fatalf("matchEphemeral(%q, %q) = %v, want %v", test.link, test.pattern, got, test.matches)
			}
			if got && pattern != test.pattern {
				t.Errorf("matched pattern = %q, want %q", pattern, test.pattern)
			}
		})
	}
}

// The tripwire reads provenance only. A pointer's `resource` is the source of
// truth the entry defers to, not evidence of how it was derived, and whether that
// may be an expiring surface is a different question this check does not answer.
func TestEphemeralCheckReadsSourcesOnly(t *testing.T) {
	byRule := runEphemeral(t, map[string]string{
		"a.md": "---\ntype: pointer\ntitle: A\nresource: https://ci.example.com/pipeline/acme/run/01HRUN\n---\n\nbody\n",
	}, []string{"ci.example.com/pipeline/"})
	if got := byRule["ephemeral-link"]; len(got) != 0 {
		t.Errorf("the check is scoped to sources, got %v", got)
	}
}

// A `resource` under `metadata:` comes from the externally owned staging shape
// the parser tolerates on read, not from author-declared frontmatter, so the
// check reads the top-level key set only.
func TestNestedResourceIsNotFlagged(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: process\ntitle: A\nmetadata:\n  resource: https://example.test/spec\n---\n\nbody\n",
	}, nil)
	if len(byRule["resource"]) != 0 {
		t.Errorf("a nested resource is read, not reported, got %v", byRule["resource"])
	}
}

// runCatalogs lints a catalogs: generated bundle, the only mode where the catalog
// check applies.
func runCatalogs(t *testing.T, files map[string]string) map[string][]Finding {
	t.Helper()
	provider, sc := bundle(t, files)
	sc.Catalogs = "generated"
	cfg := &config.Config{Sources: []config.Source{sc}}
	findings, err := Run([]Target{{Provider: provider, Config: sc}}, []source.Source{provider}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	byRule := map[string][]Finding{}
	for _, f := range findings {
		byRule[f.Rule] = append(byRule[f.Rule], f)
	}
	return byRule
}

// The catalog check is a staleness check over every entry-bearing directory: a
// stale table, a directory with no catalog section, and one with no index.md at all
// are all states `daim catalog` would change, so lint reports each under one rule.
func TestCatalogStalenessCoversMissingSectionsAndFiles(t *testing.T) {
	byRule := runCatalogs(t, map[string]string{
		"index.md": "# bundle\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n" +
			"| [nofile](nofile/) |  |\n| [nosection](nosection/) | prose only |\n| [stale](stale/) |  |\n\n" +
			"## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n",
		"stale/index.md":     "# stale\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [gone.md](gone.md) | gotcha | gone |\n",
		"stale/a.md":         "---\ntype: gotcha\ntitle: A\ndescription: d\n---\n\nbody\n",
		"nosection/index.md": "# nosection\n\nprose only\n",
		"nosection/b.md":     "---\ntype: gotcha\ntitle: B\ndescription: d\n---\n\nbody\n",
		"nofile/c.md":        "---\ntype: gotcha\ntitle: C\ndescription: d\n---\n\nbody\n",
	})
	if len(byRule["catalog"]) != 3 {
		t.Fatalf("want a catalog finding per changed state, got %v", byRule)
	}
	for _, f := range byRule["catalog"] {
		if f.Severity != SeverityError {
			t.Errorf("a stale catalog that daim catalog would rewrite is an error, got %q", f.Severity)
		}
	}
}

// A bundle whose catalogs are all current has no catalog findings, so a clean lint
// means index is a no-op.
func TestFreshCatalogsLintClean(t *testing.T) {
	byRule := runCatalogs(t, map[string]string{
		"index.md": "# bundle\n\n## Subdirectories\n\n| Directory | About |\n|---|---|\n| [x](x/) | About x. |\n\n" +
			"## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n",
		"x/index.md": "# x\n\nAbout x.\n\n## Entries\n\n| Entry | Type | Summary |\n|---|---|---|\n| [a.md](a.md) | gotcha | d |\n",
		"x/a.md":     "---\ntype: gotcha\ntitle: a.md\ndescription: d\n---\n\nbody\n",
	})
	if len(byRule["catalog"]) != 0 {
		t.Errorf("fresh catalogs should be clean, got %v", byRule["catalog"])
	}
}

// An entry that documents the format quotes markdown inside markdown, so the outer
// fence is the longer one. Ending it at the inner fence exposed the example and
// reported the wikilinks and links it deliberately shows as defects in the entry
// itself, which is a hard error on legitimate content.
func TestNestedFenceKeepsExamplesOutOfTheChecks(t *testing.T) {
	body := "Documenting what an entry body may not use:\n\n````markdown\n" +
		"```\n[[wikilink]]\n```\n\nAnd a link that does not resolve: [gone](nowhere.md)\n" +
		"````\n\nDone.\n"
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n" + body,
	}, nil)
	if len(byRule) != 0 {
		t.Errorf("content inside a four-backtick fence should not be checked, got %v", byRule)
	}
}

// The skip is bounded: a wikilink in real prose is still a finding, so the fence
// handling cannot be used to hide one.
func TestWikilinkOutsideFencesStillFlagged(t *testing.T) {
	byRule := run(t, map[string]string{
		"a.md": "---\ntype: gotcha\ntitle: T\n---\n\n````markdown\n```\n[[shown]]\n```\n````\n\nBut [[real]] here.\n",
	}, nil)
	if len(byRule["wikilink"]) != 1 {
		t.Fatalf("want only the prose wikilink flagged, got %v", byRule["wikilink"])
	}
	if !strings.Contains(byRule["wikilink"][0].Message, "real") {
		t.Errorf("the flagged wikilink should be the one in prose: %q", byRule["wikilink"][0].Message)
	}
}
