package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gjoranv/daim/internal/cache/cachetest"
	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/output"
	"github.com/gjoranv/daim/internal/scaffold"
)

// These integration tests drive the wired CLI (config -> sources -> query ->
// output + log) over the committed testdata/corpus. The four retrieval scenarios are
// named cases here rather than separate fixtures: session-start recall,
// plan-creation lookup, and ad hoc query are the same code path today
// (daim query <keywords>), differing only in caller and keywords, and browsing
// is query --type. Where the scenarios genuinely diverge (caller attribution
// and the follow-up fetch) gets its own test below.

// setupEnv writes a temp config over testdata/corpus and returns its path plus
// the query-log path. It isolates DAIM_CALLER so caller defaults are
// deterministic.
func setupEnv(t *testing.T) (cfgPath, logPath string) {
	t.Helper()
	t.Setenv("DAIM_CALLER", "")
	corpus, err := filepath.Abs(filepath.Join("testdata", "corpus"))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	logPath = filepath.Join(tmp, "queries.jsonl")
	cacheDir := filepath.Join(tmp, "cache")
	publishIssueFixture(t, cacheDir)
	cfg := "cache_dir: " + cacheDir + "\n" +
		"query_log: " + logPath + "\n" +
		"sources:\n" +
		"  - {name: common, audience: team, role: bundle, path: " + filepath.Join(corpus, "common") + ", catalogs: generated}\n" +
		"  - {name: personal, audience: operator, role: bundle, path: " + filepath.Join(corpus, "personal") + "}\n" +
		"  - {name: inbox, audience: operator, role: staging, path: " + filepath.Join(corpus, "inbox") + "}\n" +
		"  - {name: plans, audience: operator, role: plans, repo: acme/notes}\n"
	cfgPath = filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath, logPath
}

// publishIssueFixture publishes the committed issue files as the "plans"
// mirror of acme/notes, as a successful daim sync would, into a temporary
// cache that tests may change freely.
func publishIssueFixture(t *testing.T, cacheDir string) {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "corpus", "issues"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(data)
	}
	cachetest.Publish(t, cacheDir, config.Source{Name: "plans", Repo: "acme/notes", State: "all"}, files)
}

// copyTree recursively copies src into dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func runQ(t *testing.T, cfgPath string, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	full := append([]string{"--config", cfgPath}, args...)
	if err := runQuery(full, &buf); err != nil {
		t.Fatalf("runQuery(%v): %v", args, err)
	}
	return buf.String()
}

func TestIntegrationRetrievesUnsupportedOKFBundle(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "newer-bundle")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.md"), []byte("---\nokf_version: \"0.3\"\n---\n\n# Newer bundle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "future.md"), []byte("---\ntype: gotcha\ntitle: Future format retrieval\n---\n\nnewer format remains searchable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(base, "config.yaml")
	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\nquery_log: " + filepath.Join(base, "queries.jsonl") + "\nsources:\n  - {name: newer, audience: world, role: bundle, path: " + root + ", reviewed: false}\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runQ(t, cfgPath, "future", "format"); !strings.Contains(got, "newer:future.md") {
		t.Errorf("unsupported bundle should remain retrievable, got:\n%s", got)
	}
}

func readLog(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, ln := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if ln == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ln), &m); err != nil {
			t.Fatalf("parse log line %q: %v", ln, err)
		}
		out = append(out, m)
	}
	return out
}

func TestIntegrationQueryScenarios(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	cases := []struct {
		name         string
		args         []string
		wantContains []string
		wantAbsent   []string
	}{
		{
			name:         "session-start recall (agent, task keywords)",
			args:         []string{"--caller", "agent", "widget", "cache"},
			wantContains: []string{"personal:widget-cache-ttl.md"},
			wantAbsent:   []string{"gadget-timeout"},
		},
		{
			name:         "plan-creation lookup (mirrored plan issue)",
			args:         []string{"retrieval", "design"},
			wantContains: []string{"notes#12/body"},
		},
		{
			name:         "ad hoc query (human)",
			args:         []string{"tls"},
			wantContains: []string{"common:net/tls-termination.md"},
		},
		{
			name:         "human browsing by type",
			args:         []string{"--type", "gotcha"},
			wantContains: []string{"personal:widget-cache-ttl.md", "inbox:gadget-timeout.md"},
			wantAbsent:   []string{"tls-termination", "notes#12"},
		},
		{
			name:       "preferences hidden by default",
			args:       []string{"model"},
			wantAbsent: []string{"model-pref"},
		},
		{
			name:         "preferences surfaced with --include-prefs",
			args:         []string{"--include-prefs", "model"},
			wantContains: []string{"inbox:model-pref.md"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := runQ(t, cfgPath, c.args...)
			for _, w := range c.wantContains {
				if !strings.Contains(out, w) {
					t.Errorf("want %q in output:\n%s", w, out)
				}
			}
			for _, w := range c.wantAbsent {
				if strings.Contains(out, w) {
					t.Errorf("did not want %q in output:\n%s", w, out)
				}
			}
		})
	}
}

// TestIntegrationCallerAttributionAndFetchFlow covers where the scenarios
// genuinely differ: the caller is recorded, and a follow-up fetch references an
// id the query returned (the compact-index-then-fetch loop).
func TestIntegrationCallerAttributionAndFetchFlow(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	_ = runQ(t, cfgPath, "--caller", "agent", "tls")

	var buf bytes.Buffer
	err := runGet([]string{"--config", cfgPath, "--caller", "agent", "common:net/tls-termination.md"}, &buf)
	if err != nil {
		t.Fatalf("runGet: %v", err)
	}
	if !strings.Contains(buf.String(), "Terminate TLS") {
		t.Errorf("fetched entry body missing:\n%s", buf.String())
	}

	events := readLog(t, logPath)
	if len(events) != 2 {
		t.Fatalf("want 2 log events (query, fetch), got %d: %v", len(events), events)
	}
	q, f := events[0], events[1]
	if q["action"] != "query" || q["caller"] != "agent" {
		t.Errorf("query event = %v", q)
	}
	if f["action"] != "fetch" || f["caller"] != "agent" {
		t.Errorf("fetch event = %v", f)
	}
	if f["fetch_id"] != "common:net/tls-termination.md" {
		t.Errorf("fetch_id = %v", f["fetch_id"])
	}
	// The fetched id must be one the query returned; the log pivots on it.
	ids, _ := q["result_ids"].([]any)
	found := false
	for _, id := range ids {
		if id == "common:net/tls-termination.md" {
			found = true
		}
	}
	if !found {
		t.Errorf("fetched id not among query result_ids: %v", ids)
	}
}

// TestIntegrationLogRecordsFallback pins the recall-miss signal: a query
// recovered by the OR fallback is logged as fallback, distinct from a clean
// AND match, with the pre-limit total alongside the returned count.
func TestIntegrationLogRecordsFallback(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	// "tls" matches; "zzznope" is out of vocabulary, so AND zeroes and the OR
	// fallback recovers the tls entry.
	_ = runQ(t, cfgPath, "tls", "zzznope")
	events := readLog(t, logPath)
	if len(events) != 1 {
		t.Fatalf("want 1 event, got %d", len(events))
	}
	e := events[0]
	if e["fallback"] != true {
		t.Errorf("fallback query must log fallback:true, got %v", e["fallback"])
	}
	if e["result_count"].(float64) < 1 {
		t.Errorf("fallback recovered hits, result_count should be >0: %v", e["result_count"])
	}

	// A clean AND match must not carry the fallback flag.
	cfgPath2, logPath2 := setupEnv(t)
	_ = runQ(t, cfgPath2, "tls")
	only := readLog(t, logPath2)[0]
	if _, present := only["fallback"]; present {
		t.Errorf("clean AND match should omit fallback, got %v", only["fallback"])
	}
}

// TestIntegrationQuotedPhraseEqualsSeparateArgs pins the tokenization fix: a
// quoted multi-word query splits on whitespace, so `daim query "a b c"` is
// identical to `daim query a b c`. The terms need not appear contiguously in an
// entry: "gateway" and "tls" both occur in the tls entry but never adjacent, so
// before the fix the single "gateway tls" token satisfied neither the AND pass
// (a contiguous substring) nor the OR pass, and the query silently returned zero.
func TestIntegrationQuotedPhraseEqualsSeparateArgs(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	quoted := runQ(t, cfgPath, "gateway tls")
	if !strings.Contains(quoted, "common:net/tls-termination.md") {
		t.Errorf("quoted multi-word query returned zero hits (the bug):\n%s", quoted)
	}

	separate := runQ(t, cfgPath, "gateway", "tls")
	if quoted != separate {
		t.Errorf("quoted phrase must equal separate args:\nquoted:\n%s\nseparate:\n%s", quoted, separate)
	}
}

// TestIntegrationFallbackRescuingNothingIsLogged pins the rider: when the AND
// pass zeroes and the OR fallback also finds nothing, the query still logs
// fallback:true, so the miss classification can tell "fallback rescued nothing"
// from "fallback not attempted" (a clean AND match, which omits the flag).
func TestIntegrationFallbackRescuingNothingIsLogged(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	// Both terms are out of vocabulary: the AND pass and the OR fallback both
	// return nothing, but the fallback pass still ran.
	out := runQ(t, cfgPath, "zzznope", "zzznada")
	if strings.Contains(out, ".md") || strings.Contains(out, "#") {
		t.Fatalf("expected no hits, got:\n%s", out)
	}
	e := readLog(t, logPath)[0]
	if e["fallback"] != true {
		t.Errorf("a fallback that rescued nothing must still log fallback:true, got %v", e["fallback"])
	}
	if e["result_count"].(float64) != 0 {
		t.Errorf("result_count = %v, want 0", e["result_count"])
	}
}

// TestIntegrationLogRecordsTopUp pins the recall-miss signal: a query
// whose AND set underfills the page and is topped up with near-misses logs
// topped_up, distinct from both a clean AND match and a zero-AND fallback.
func TestIntegrationLogRecordsTopUp(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	// "widget cache ttl" fully matches the personal gotcha (all three terms) and
	// partially matches the TLS decision (widget, via applies-to). The two are
	// separate documents, so the near-miss keeps its own slot; a near-miss that is
	// a sibling of the full match would be collapsed into it instead, and then no
	// near-miss reaches the page (see TestIntegrationGroupingAbsorbsSiblingTopUp).
	// --include-prefs widens the candidate pool to 6 entries, so "widget" (df 2)
	// is distinctive (2 <= 6/3) and the near-miss clears the top-up floor.
	_ = runQ(t, cfgPath, "--include-prefs", "widget", "cache", "ttl")
	e := readLog(t, logPath)[0]
	if e["topped_up"] != true {
		t.Errorf("topped-up query must log topped_up:true, got %v", e["topped_up"])
	}
	if _, present := e["fallback"]; present {
		t.Errorf("a top-up is not a fallback; fallback must be omitted, got %v", e["fallback"])
	}

	// A clean AND match that needs no near-misses must omit topped_up.
	cfgPath2, logPath2 := setupEnv(t)
	_ = runQ(t, cfgPath2, "tls")
	only := readLog(t, logPath2)[0]
	if _, present := only["topped_up"]; present {
		t.Errorf("clean AND match should omit topped_up, got %v", only["topped_up"])
	}
}

// TestIntegrationGroupsSiblingPlanChunks pins the page-diversity behavior: two
// chunks of one issue occupy one slot, annotated with the sibling count, and
// --ungrouped restores the flat chunk list.
func TestIntegrationGroupsSiblingPlanChunks(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	grouped := runQ(t, cfgPath, "retrieval", "design")
	if !strings.Contains(grouped, "+1 more chunk in this issue") {
		t.Errorf("grouped hit should annotate its sibling count, got:\n%s", grouped)
	}
	if strings.Contains(grouped, "notes#12/body") && strings.Contains(grouped, "notes#12/comment-555") {
		t.Errorf("both chunks of one issue should not occupy two slots, got:\n%s", grouped)
	}

	flat := runQ(t, cfgPath, "--ungrouped", "retrieval", "design")
	if !strings.Contains(flat, "notes#12/body") || !strings.Contains(flat, "notes#12/comment-555") {
		t.Errorf("--ungrouped should list every chunk, got:\n%s", flat)
	}
	if strings.Contains(flat, "more chunk") {
		t.Errorf("--ungrouped must not annotate sibling counts, got:\n%s", flat)
	}
}

// TestIntegrationGroupingFreesPageSlots pins the point of grouping: the slot a
// collapsed sibling vacates goes to another document rather than shortening the
// page, which is why collapsing runs before the limit.
func TestIntegrationGroupingFreesPageSlots(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	// A keyword-less browse ranks the two chunks of issue 12 third and fourth.
	// With a page of four, the flat list spends its last two slots on that one
	// issue and never reaches the fifth entry; grouped, the freed slot does.
	flat := runQ(t, cfgPath, "--ungrouped", "--limit", "4")
	grouped := runQ(t, cfgPath, "--limit", "4")
	if strings.Count(flat, "notes#12") != 2 {
		t.Fatalf("expected the flat page to hold both chunks, got:\n%s", flat)
	}
	if strings.Contains(flat, "gadget-timeout") {
		t.Fatalf("the flat page should not reach the fifth entry, got:\n%s", flat)
	}
	if got := strings.Count(grouped, "notes#12"); got != 1 {
		t.Errorf("grouped page should hold one representative, got %d:\n%s", got, grouped)
	}
	if !strings.Contains(grouped, "gadget-timeout") {
		t.Errorf("the freed slot should go to another document, got:\n%s", grouped)
	}
}

// TestIntegrationGroupingJSONStaysAdditive pins the skills contract: the
// envelope keeps one hit per group with the additive sibling fields, `total`
// still counts every matching chunk, and `groups` says how many hits the limit
// windowed, so a caller can tell a capped page from a complete one.
func TestIntegrationGroupingJSONStaysAdditive(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	out := runQ(t, cfgPath, "--json", "retrieval", "design")
	var env struct {
		Hits []struct {
			ID           string `json:"id"`
			SiblingCount int    `json:"sibling_count"`
			Parent       string `json:"parent"`
		} `json:"hits"`
		Total    int `json:"total"`
		Groups   int `json:"groups"`
		Returned int `json:"returned"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("parse --json: %v\n%s", err, out)
	}
	if len(env.Hits) != 1 || env.Returned != 1 || env.Groups != 1 {
		t.Fatalf("grouped envelope = %+v, want one hit/group", env)
	}
	if env.Total != 2 {
		t.Errorf("total = %d, want 2 (every matching chunk, siblings included)", env.Total)
	}
	h := env.Hits[0]
	if h.SiblingCount != 1 {
		t.Errorf("sibling_count = %d, want 1", h.SiblingCount)
	}
	if h.Parent != "acme/notes#12" {
		t.Errorf("parent = %q, want the canonical issue ref", h.Parent)
	}

	// A file entry has no multi-chunk parent, so neither field is emitted.
	solo := runQ(t, cfgPath, "--json", "tls")
	if strings.Contains(solo, "sibling_count") || strings.Contains(solo, "parent") {
		t.Errorf("a file hit must omit the grouping fields, got:\n%s", solo)
	}
}

// TestIntegrationGroupingAbsorbsSiblingTopUp pins the interaction between
// grouping and the near-miss announcement: a near-miss collapsed into its own
// group's representative never reaches the page, so the top-up banner (which
// promises hits marked partial below) must not be printed.
func TestIntegrationGroupingAbsorbsSiblingTopUp(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	// Full match: the plan comment chunk. Near-miss: the plan body chunk, its
	// sibling, which the group absorbs.
	out := runQ(t, cfgPath, "--include-prefs", "retrieval", "design", "ranking")
	if strings.Contains(out, "(partial)") || strings.Contains(out, "near-misses shown below") {
		t.Errorf("no near-miss reached the page, so none may be announced, got:\n%s", out)
	}
	if e := readLog(t, logPath)[0]; e["topped_up"] != nil {
		t.Errorf("topped_up describes the returned page; got %v", e["topped_up"])
	}
}

// TestIntegrationPurposeMarksDiagnosticQueries pins the recall-ranking
// instrument: a verification query marks itself diagnostic on both logging
// commands, an unmarked one records recall, and an unknown value fails rather
// than mislabeling the record.
func TestIntegrationPurposeMarksDiagnosticQueries(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	_ = runQ(t, cfgPath, "tls")
	_ = runQ(t, cfgPath, "--purpose", "diagnostic", "tls")
	var buf bytes.Buffer
	getArgs := []string{"--config", cfgPath, "--purpose", "diagnostic", "common:net/tls-termination.md"}
	if err := runGet(getArgs, &buf); err != nil {
		t.Fatalf("runGet: %v", err)
	}

	events := readLog(t, logPath)
	if len(events) != 3 {
		t.Fatalf("want 3 events, got %d", len(events))
	}
	want := []string{"recall", "diagnostic", "diagnostic"}
	for i, e := range events {
		if e["purpose"] != want[i] {
			t.Errorf("event %d (%v) purpose = %v, want %s", i, e["action"], e["purpose"], want[i])
		}
	}

	if err := runQuery([]string{"--config", cfgPath, "--purpose", "verification", "tls"}, &buf); err == nil {
		t.Error("unknown --purpose must be an error, not a silent recall")
	}
}

// TestIntegrationRecallsRanksLoggedRecalls drives the wired recalls command
// over a log the CLI itself wrote: a repeated recall outranks a single one, a
// diagnostic query contributes nothing, and --source narrows to one source's
// entries. It also pins that reading the ranking does not append to the log.
func TestIntegrationRecallsRanksLoggedRecalls(t *testing.T) {
	cfgPath, logPath := setupEnv(t)

	// tls (common) recalled twice, widget cache (personal) once, plus a
	// diagnostic query on tls that must not lift its count to three.
	_ = runQ(t, cfgPath, "tls")
	_ = runQ(t, cfgPath, "tls")
	_ = runQ(t, cfgPath, "widget", "cache")
	_ = runQ(t, cfgPath, "--purpose", "diagnostic", "tls")
	before := len(readLog(t, logPath))

	rows := recallsJSON(t, cfgPath)
	if len(rows) < 2 {
		t.Fatalf("want at least two ranked entries, got %v", rows)
	}
	if rows[0].ID != "common:net/tls-termination.md" || rows[0].Count != 2 {
		t.Errorf("top row = %+v, want the twice-recalled tls entry with count 2", rows[0])
	}
	if rows[0].Last == "" {
		t.Error("row must carry a last-recalled timestamp")
	}

	// --source narrows to one source's entries.
	personal := recallsJSON(t, cfgPath, "--source", "personal")
	if len(personal) != 1 || personal[0].ID != "personal:widget-cache-ttl.md" {
		t.Errorf("--source personal = %v, want only the personal entry", personal)
	}
	if err := runRecalls([]string{"--config", cfgPath, "--source", "nope"}, &bytes.Buffer{}); err == nil {
		t.Error("unknown --source should error")
	}

	// Reading the ranking must leave the dataset it ranks untouched.
	if after := len(readLog(t, logPath)); after != before {
		t.Errorf("recalls wrote %d log record(s); it must not log", after-before)
	}
}

// recallsJSON drives `daim recalls --json` and decodes its rows.
func recallsJSON(t *testing.T, cfgPath string, args ...string) []struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
	Last  string `json:"last_recalled"`
} {
	t.Helper()
	var buf bytes.Buffer
	full := append([]string{"--config", cfgPath, "--json"}, args...)
	if err := runRecalls(full, &buf); err != nil {
		t.Fatalf("runRecalls(%v): %v", args, err)
	}
	var rows []struct {
		ID    string `json:"id"`
		Count int    `json:"count"`
		Last  string `json:"last_recalled"`
	}
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatalf("parse recalls --json: %v\n%s", err, buf.String())
	}
	return rows
}

// TestIntegrationRecallsEmptyAndPositional pins the edges: no counted recalls
// renders an empty JSON array (not null), and a stray positional argument is
// an error rather than being silently ignored.
func TestIntegrationRecallsEmptyAndPositional(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	var buf bytes.Buffer
	if err := runRecalls([]string{"--config", cfgPath, "--json"}, &buf); err != nil {
		t.Fatalf("runRecalls on an unwritten log: %v", err)
	}
	if strings.TrimSpace(buf.String()) != "[]" {
		t.Errorf("empty recalls --json = %q, want []", buf.String())
	}
	if err := runRecalls([]string{"--config", cfgPath, "personal"}, &bytes.Buffer{}); err == nil {
		t.Error("a positional argument should error (--source takes the name)")
	}
}

func TestIntegrationDefaultCallerIsHuman(t *testing.T) {
	cfgPath, logPath := setupEnv(t)
	_ = runQ(t, cfgPath, "tls")
	events := readLog(t, logPath)
	if events[0]["caller"] != "human" {
		t.Errorf("default caller = %v, want human", events[0]["caller"])
	}
}

// TestIntegrationJSONHitShape pins the --json object contract where step-5
// skills will consume it: an envelope with a hits array plus query metadata.
func TestIntegrationJSONHitShape(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	var buf bytes.Buffer
	if err := runQuery([]string{"--config", cfgPath, "--json", "tls"}, &buf); err != nil {
		t.Fatalf("runQuery --json: %v", err)
	}
	var env struct {
		Hits     []map[string]any `json:"hits"`
		Total    int              `json:"total"`
		Returned int              `json:"returned"`
		Fallback bool             `json:"fallback"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("parse --json output: %v", err)
	}
	if len(env.Hits) == 0 {
		t.Fatal("expected at least one hit")
	}
	if env.Fallback {
		t.Error("exact-match query should not report a fallback")
	}
	if env.Total != len(env.Hits) || env.Returned != len(env.Hits) {
		t.Errorf("total/returned = %d/%d, want %d each", env.Total, env.Returned, len(env.Hits))
	}
	h := env.Hits[0]
	for _, k := range []string{"id", "title", "audience", "role", "reviewed", "location", "matched"} {
		if _, ok := h[k]; !ok {
			t.Errorf("json hit missing field %q: %v", k, h)
		}
	}
	// Raw scores are deliberately not emitted: full and partial hits are on
	// incomparable scales, so a displayed score could contradict the rank order.
	if _, ok := h["score"]; ok {
		t.Errorf("json hit should not carry a raw score, got: %v", h)
	}
	if h["id"] != "common:net/tls-termination.md" {
		t.Errorf("id = %v, want canonical file id", h["id"])
	}
	if h["audience"] != "team" || h["role"] != "bundle" {
		t.Errorf("audience/role = %v/%v, want team/bundle", h["audience"], h["role"])
	}
	if h["reviewed"] != true {
		t.Errorf("reviewed = %v, want true", h["reviewed"])
	}
}

// TestIntegrationQueryJSONCarriesPromotion pins the sieve's read path on the
// retrieval side too: a hit on a marked entry carries its disposition, so
// candidates can be skipped and counted without opening every file.
func TestIntegrationQueryJSONCarriesPromotion(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	var buf bytes.Buffer
	if err := runQuery([]string{"--config", cfgPath, "--json", "widget", "cache"}, &buf); err != nil {
		t.Fatalf("runQuery --json: %v", err)
	}
	var env struct {
		Hits []map[string]any `json:"hits"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("parse --json output: %v", err)
	}
	found := false
	for _, h := range env.Hits {
		if h["id"] != "personal:widget-cache-ttl.md" {
			continue
		}
		found = true
		if h["promotion"] != "never" {
			t.Errorf("promotion = %v, want never", h["promotion"])
		}
	}
	if !found {
		t.Fatalf("marked entry not among hits: %v", env.Hits)
	}
}

// TestIntegrationTruncationFooter checks the truncation signal: a capped human
// list gets a "showing N of M" footer, and --json carries total/returned.
func TestIntegrationTruncationFooter(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	// An empty query matches every non-pref entry; cap it to force truncation.
	out := runQ(t, cfgPath, "--limit", "1")
	if !strings.Contains(out, "showing 1 of ") {
		t.Errorf("expected truncation footer in:\n%s", out)
	}

	var buf bytes.Buffer
	if err := runQuery([]string{"--config", cfgPath, "--json", "--limit", "1"}, &buf); err != nil {
		t.Fatalf("runQuery --json --limit 1: %v", err)
	}
	var env struct {
		Hits     []map[string]any `json:"hits"`
		Total    int              `json:"total"`
		Returned int              `json:"returned"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("parse --json: %v", err)
	}
	if env.Returned != 1 || env.Total <= 1 {
		t.Errorf("total/returned = %d/%d, want returned 1 and total > 1", env.Total, env.Returned)
	}
}

// TestIntegrationAbsentFilterValueHint checks the discovery hint: filtering on
// a --type/--applies-to value that no entry carries lists the observed values
// instead of a bare "no matches".
func TestIntegrationAbsentFilterValueHint(t *testing.T) {
	cfgPath, _ := setupEnv(t)

	// "decision" is absent from the corpus; the hint should list observed types.
	out := runQ(t, cfgPath, "--type", "nosuchtype")
	if !strings.Contains(out, "observed types:") {
		t.Errorf("expected observed-types hint for an absent type, got:\n%s", out)
	}

	// No observed applies-to value contains "nowhere", so the filter can never
	// match; the hint should list what applies-to values do exist.
	out = runQ(t, cfgPath, "--applies-to", "nowhere", "tls")
	if !strings.Contains(out, "observed applies-to:") {
		t.Errorf("expected applies-to hint, got:\n%s", out)
	}

	// A present type that simply yields no keyword hits must NOT trigger the
	// hint: the filter value is valid, so listing types would mislead.
	out = runQ(t, cfgPath, "--type", "gotcha", "zzznomatch")
	if strings.Contains(out, "observed types:") {
		t.Errorf("valid type with no hits should not show the discovery hint, got:\n%s", out)
	}
}

// TestIntegrationSources covers the one wired command otherwise untested.
func TestIntegrationSources(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	var buf bytes.Buffer
	if err := runSources([]string{"--config", cfgPath}, &buf); err != nil {
		t.Fatalf("runSources: %v", err)
	}
	// inbox counts both entries (the pref is filtered at query time, not scan
	// time); the plan issue yields a body chunk plus one comment chunk.
	want := map[string]int{"common": 1, "personal": 1, "inbox": 2, "plans": 2}
	for name, n := range want {
		unit := "entries"
		if n == 1 {
			unit = "entry"
		}
		if row := fmt.Sprintf("%-16s %d %s\n", name, n, unit); !strings.Contains(buf.String(), row) {
			t.Errorf("source %q row missing %q:\n%s", name, row, buf.String())
		}
	}
	if strings.Contains(buf.String(), "(ready)") || !strings.Contains(buf.String(), "\n\nTotal: 6 entries\n") {
		t.Errorf("sources output should use plain rows and a separated footer:\n%s", buf.String())
	}
}

func TestIntegrationSourcesJSON(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	var buf bytes.Buffer
	if err := runSources([]string{"--config", cfgPath, "--json"}, &buf); err != nil {
		t.Fatalf("runSources --json: %v", err)
	}
	if bytes.Contains(buf.Bytes(), []byte(`"kind"`)) {
		t.Fatalf("sources --json must not expose removed kind field:\n%s", buf.String())
	}
	var got []output.SourceSummary
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("sources = %d, want 4", len(got))
	}
	if got[0].Name != "common" || got[0].Audience != "team" || got[0].Role != "bundle" || got[0].Path == "" || !got[0].Reviewed || got[0].Catalogs != "generated" || got[0].Count == nil || *got[0].Count != 1 || got[0].Status != "ready" {
		t.Errorf("common source metadata = %+v", got[0])
	}
	if got[3].Role != "plans" || got[3].Repo != "acme/notes" || got[3].Reviewed || got[3].Count == nil || *got[3].Count != 2 || got[3].Status != "ready" {
		t.Errorf("plan source metadata = %+v", got[3])
	}
}

func TestSourcesShowsCheckoutBindingAndEffectivePath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "service")
	docs := filepath.Join(root, "docs")
	writeCorpusFile(t, filepath.Join(docs, "entry.md"), "---\ntype: reference\ntitle: Entry\n---\nbody\n")
	cfgPath := filepath.Join(base, "config.yaml")
	cfg := "checkouts:\n  service: " + root + "\nsources:\n" +
		"  - {name: service-docs, audience: team, role: docs, checkout: service, subpath: docs}\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var human bytes.Buffer
	if err := runSources([]string{"--config", cfgPath}, &human); err != nil {
		t.Fatal(err)
	}
	if row := fmt.Sprintf("%-16s 1 entry\n", "service-docs"); !strings.Contains(human.String(), row) {
		t.Errorf("sources output missing %q:\n%s", row, human.String())
	}
	for _, unwanted := range []string{"checkout", docs} {
		if strings.Contains(human.String(), unwanted) {
			t.Errorf("human sources output should not contain %q:\n%s", unwanted, human.String())
		}
	}

	var jsonOut bytes.Buffer
	if err := runSources([]string{"--config", cfgPath, "--json"}, &jsonOut); err != nil {
		t.Fatal(err)
	}
	var summaries []output.SourceSummary
	if err := json.Unmarshal(jsonOut.Bytes(), &summaries); err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 1 {
		t.Fatalf("sources = %d, want 1", len(summaries))
	}
	if got := summaries[0]; got.Checkout != "service" || got.Subpath != "docs" || got.Path != docs || got.Location != docs {
		t.Errorf("source summary = %+v", got)
	}
}

func TestCheckoutBundleSupportsCatalogAndLint(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "bundle")
	if _, err := scaffold.Bundle(scaffold.Options{
		Dir: root, Generator: "daim/test", Date: "2026-09-04T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(base, "config.yaml")
	cfg := "checkouts:\n  bundle: " + root + "\nsources:\n" +
		"  - {name: common, audience: team, role: bundle, checkout: bundle, catalogs: generated}\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var catalogOut bytes.Buffer
	if err := runCatalog([]string{"--config", cfgPath, "common"}, &catalogOut); err != nil {
		t.Fatalf("runCatalog: %v", err)
	}
	var lintOut bytes.Buffer
	if err := runLint([]string{"--config", cfgPath, "common"}, &lintOut); err != nil {
		t.Fatalf("runLint: %v\n%s", err, lintOut.String())
	}
}

func TestSourcesReportsUnavailableFileTreeSources(t *testing.T) {
	base := t.TempDir()
	ready := filepath.Join(base, "ready")
	if err := os.Mkdir(ready, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(base, "missing")
	notDirectory := filepath.Join(base, "not-a-directory")
	if err := os.WriteFile(notDirectory, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "sources:\n" +
		"  - name: ready\n" +
		"    audience: operator\n" +
		"    role: docs\n" +
		"    path: " + ready + "\n" +
		"  - name: missing\n" +
		"    audience: operator\n" +
		"    role: docs\n" +
		"    path: " + missing + "\n" +
		"  - name: file\n" +
		"    audience: operator\n" +
		"    role: docs\n" +
		"    path: " + notDirectory + "\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var human bytes.Buffer
	err := runSources([]string{"--config", cfgPath}, &human)
	if err == nil {
		t.Fatal("runSources() returned nil")
	}
	humanStatus := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(human.String()), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			humanStatus[fields[0]] = fields[1]
		}
	}
	if humanStatus["ready"] != "0" || !strings.Contains(human.String(), "ready            0 entries\n") {
		t.Errorf("ready source should report its count:\n%s", human.String())
	}
	if humanStatus["missing"] != "missing:" {
		t.Errorf("missing source should report missing status:\n%s", human.String())
	}
	if humanStatus["file"] != "error:" {
		t.Errorf("file source should report error status:\n%s", human.String())
	}
	for _, want := range []string{"cannot resolve root", "path is not a directory"} {
		if !strings.Contains(human.String(), want) {
			t.Errorf("unavailable source output missing actionable error %q:\n%s", want, human.String())
		}
	}

	var buf bytes.Buffer
	err = runSources([]string{"--config", cfgPath, "--json"}, &buf)
	if err == nil {
		t.Fatal("runSources() returned nil")
	}
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(buf.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 3 {
		t.Fatalf("raw sources = %d, want 3", len(raw))
	}
	if _, ok := raw[0]["count"]; !ok {
		t.Error("ready source omitted count")
	}
	for _, i := range []int{1, 2} {
		if _, ok := raw[i]["count"]; ok {
			t.Errorf("unavailable source %d included count: %s", i, raw[i]["count"])
		}
	}
	var got []output.SourceSummary
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("sources = %d, want 3", len(got))
	}
	if got[0].Status != "ready" || got[0].Count == nil || *got[0].Count != 0 {
		t.Errorf("ready summary = %+v", got[0])
	}
	if got[1].Status != "missing" || got[1].Count != nil || got[1].Location != missing || !strings.Contains(got[1].Error, "missing") {
		t.Errorf("missing summary = %+v", got[1])
	}
	if got[2].Status != "error" || got[2].Count != nil || got[2].Location != notDirectory || !strings.Contains(got[2].Error, "not a directory") {
		t.Errorf("file summary = %+v", got[2])
	}
}

func TestAddressedCommandsIgnoreUnrelatedUnavailableSource(t *testing.T) {
	base := t.TempDir()
	ready := filepath.Join(base, "ready")
	writeCorpusFile(t, filepath.Join(ready, "entry.md"), "---\ntype: gotcha\ntitle: Ready entry\n---\nbody\n")
	missing := filepath.Join(base, "missing")
	cfg := "query_log: " + filepath.Join(base, "queries.jsonl") + "\n" +
		"sources:\n" +
		"  - {name: ready, audience: operator, role: bundle, path: " + ready + ", catalogs: generated}\n" +
		"  - {name: missing, audience: operator, role: docs, path: " + missing + "}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, command := range []struct {
		name string
		run  func([]string, io.Writer) error
		args []string
	}{
		{"get", runGet, []string{"--config", cfgPath, "ready:entry.md"}},
		{"list", runList, []string{"--config", cfgPath, "ready"}},
		{"catalog", runCatalog, []string{"--config", cfgPath, "ready"}},
	} {
		t.Run(command.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := command.run(command.args, &out); err != nil {
				t.Fatalf("%s: %v", command.name, err)
			}
		})
	}
}

func TestLintChecksEverySourceForAvailability(t *testing.T) {
	base := t.TempDir()
	ready := filepath.Join(base, "ready")
	if err := os.Mkdir(ready, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(base, "missing")
	cfg := "sources:\n" +
		"  - {name: ready, audience: operator, role: docs, path: " + ready + "}\n" +
		"  - {name: missing, audience: operator, role: docs, path: " + missing + "}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := runLint([]string{"--config", cfgPath, "ready"}, &out)
	if err == nil || !strings.Contains(err.Error(), `source "missing"`) {
		t.Fatalf("runLint error = %v, want unavailable unrelated source", err)
	}
}

// emptyIssueListing is a complete GraphQL response for a repository without
// issues.
const emptyIssueListing = `{"data":{"repository":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`

func TestSyncIgnoresUnavailableFileSources(t *testing.T) {
	base := t.TempDir()
	bin := filepath.Join(base, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho '"+emptyIssueListing+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"sources:\n" +
		"  - {name: missing, audience: operator, role: docs, path: " + filepath.Join(base, "missing") + "}\n" +
		"  - {name: plans, audience: operator, role: plans, repo: acme/notes}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runSync([]string{"--config", cfgPath}, &out); err != nil {
		t.Fatalf("runSync: %v", err)
	}
	if !strings.Contains(out.String(), "synced plans (acme/notes): 0 issues") {
		t.Errorf("sync output = %q", out.String())
	}
}

func TestQueryRetainsHealthySourceWhenAnotherIsUnavailable(t *testing.T) {
	base := t.TempDir()
	ready := filepath.Join(base, "ready")
	writeCorpusFile(t, filepath.Join(ready, "entry.md"), "---\ntype: gotcha\ntitle: Present entry\n---\nbody\n")
	missing := filepath.Join(base, "missing")
	cfg := "query_log: " + filepath.Join(base, "queries.jsonl") + "\n" +
		"sources:\n" +
		"  - name: ready\n" +
		"    audience: operator\n" +
		"    role: docs\n" +
		"    path: " + ready + "\n" +
		"  - name: missing\n" +
		"    audience: operator\n" +
		"    role: docs\n" +
		"    path: " + missing + "\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf, diagnostics bytes.Buffer
	err := runQueryWithDiagnostics([]string{"--config", cfgPath, "--json", "present"}, &buf, &diagnostics)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(buf.Bytes()) || !strings.Contains(buf.String(), "ready:entry.md") {
		t.Errorf("safe results missing from JSON: %q", buf.String())
	}
	if !strings.Contains(diagnostics.String(), `source "missing"`) || !strings.Contains(diagnostics.String(), "correct or remove") {
		t.Errorf("missing actionable diagnostic: %q", diagnostics.String())
	}
}

// TestIntegrationLegacyProvenanceReadsAsSources drives the tolerant-content rule
// end to end: the corpus entry declares the retired `source` field, and the
// wired --json contract still reports it under the field name the format now
// uses. A plan chunk, whose provenance daim supplies rather than reads, must
// carry its issue URL the same way.
func TestIntegrationLegacyProvenanceReadsAsSources(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	for _, tc := range []struct{ id, want string }{
		{"common:net/tls-termination.md", "https://example.test/widget/pull/12"},
		{"notes#12/body", "https://example.test/acme/notes/issues/12"},
	} {
		var buf bytes.Buffer
		if err := runGet([]string{"--config", cfgPath, "--json", tc.id}, &buf); err != nil {
			t.Fatalf("runGet --json %s: %v", tc.id, err)
		}
		var got struct {
			Sources []struct {
				Resource string `json:"resource"`
			} `json:"sources"`
		}
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatalf("parse get --json: %v\n%s", err, buf.String())
		}
		if len(got.Sources) != 1 || got.Sources[0].Resource != tc.want {
			t.Errorf("%s sources = %+v, want the single resource %q", tc.id, got.Sources, tc.want)
		}
	}
}

// TestIntegrationShortFetchExpansion checks the human-facing loop: the compact
// list shows a short plan id, and get accepts that short form.
func TestIntegrationShortFetchExpansion(t *testing.T) {
	cfgPath, _ := setupEnv(t)
	out := runQ(t, cfgPath, "retrieval", "design")
	if !strings.Contains(out, "notes#12/body") {
		t.Fatalf("expected short plan id in list:\n%s", out)
	}
	var buf bytes.Buffer
	if err := runGet([]string{"--config", cfgPath, "notes#12/body"}, &buf); err != nil {
		t.Fatalf("runGet with short id: %v", err)
	}
	if !strings.Contains(buf.String(), "Retrieval design") {
		t.Errorf("short-id fetch body missing:\n%s", buf.String())
	}
}

// A failing mirror is reported while the others still refresh, and a fresh
// mirror is not fetched again until --force.
func TestSyncAttemptsEveryMirrorAndHonorsFreshness(t *testing.T) {
	base := t.TempDir()
	bin := filepath.Join(base, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	gh := "#!/bin/sh\ncase \"$*\" in *name=broken*) echo 'HTTP 404: Not Found' >&2; exit 1;; esac\necho '" + emptyIssueListing + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	cfg := "cache_dir: " + filepath.Join(base, "cache") + "\n" +
		"sources:\n" +
		"  - {name: broken, audience: operator, role: plans, repo: acme/broken}\n" +
		"  - {name: plans, audience: operator, role: plans, repo: acme/notes}\n"
	cfgPath := filepath.Join(base, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := runSync([]string{"--config", cfgPath}, &out)
	if err == nil || !strings.Contains(err.Error(), "sync broken") || !strings.Contains(err.Error(), "Not Found") {
		t.Fatalf("runSync error = %v, want the broken mirror reported", err)
	}
	if !strings.Contains(out.String(), "synced plans (acme/notes): 0 issues") {
		t.Fatalf("healthy mirror was not synced: %q", out.String())
	}
	out.Reset()
	runSync([]string{"--config", cfgPath}, &out)
	if !strings.Contains(out.String(), "fresh plans (acme/notes)") {
		t.Fatalf("second sync refetched a fresh mirror: %q", out.String())
	}
	out.Reset()
	runSync([]string{"--config", cfgPath, "--force"}, &out)
	if !strings.Contains(out.String(), "synced plans (acme/notes): 0 issues") {
		t.Fatalf("forced sync did not refresh: %q", out.String())
	}
}
