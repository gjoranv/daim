package querylog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	if c, err := Normalize(""); err != nil || c != Human {
		t.Errorf("empty: got (%v,%v), want (human,nil)", c, err)
	}
	if c, err := Normalize("agent"); err != nil || c != Agent {
		t.Errorf("agent: got (%v,%v)", c, err)
	}
	if _, err := Normalize("robot"); err == nil {
		t.Error("unknown caller must be rejected, not mapped to human")
	}
}

func TestNormalizePurpose(t *testing.T) {
	if p, err := NormalizePurpose(""); err != nil || p != Recall {
		t.Errorf("empty: got (%v,%v), want (recall,nil)", p, err)
	}
	if p, err := NormalizePurpose("diagnostic"); err != nil || p != Diagnostic {
		t.Errorf("diagnostic: got (%v,%v)", p, err)
	}
	if _, err := NormalizePurpose("verification"); err == nil {
		t.Error("unknown purpose must be rejected, not mapped to recall")
	}
}

// TestAppendAlwaysRecordsPurpose pins the schema contract recall-frequency
// ranking depends on: every record carries a purpose, so a genuine recall is
// distinguishable from a record predating the field (which carries none).
func TestAppendAlwaysRecordsPurpose(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.jsonl")
	// Purpose left unset: the write boundary fills in the default rather than
	// emitting an empty string, which no consumer could interpret.
	if err := New(p).Append(Event{Caller: Agent, Action: "query", Query: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := New(p).Append(Event{Caller: Agent, Purpose: Diagnostic, Action: "query", Query: "x"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 records, got %d", len(lines))
	}
	want := []string{"recall", "diagnostic"}
	for i, ln := range lines {
		var ev map[string]any
		if err := json.Unmarshal([]byte(ln), &ev); err != nil {
			t.Fatal(err)
		}
		if ev["purpose"] != want[i] {
			t.Errorf("record %d purpose = %v, want %s", i, ev["purpose"], want[i])
		}
	}
}

// writeLines writes raw JSONL records, so a test can construct records the
// current Append never would: pre-purpose history, a malformed line, or an
// explicit time.
func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRecallsRanksAndFiltersByPurpose(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.jsonl")
	writeLines(t, p,
		// Two genuine recalls credit a.md; the second is the later one.
		`{"time":"2026-01-01T00:00:00Z","caller":"agent","purpose":"recall","action":"query","result_count":2,"result_ids":["a.md","b.md"]}`,
		`{"time":"2026-01-02T00:00:00Z","caller":"agent","purpose":"recall","action":"query","result_count":1,"result_ids":["a.md"]}`,
		// A diagnostic query must credit nothing: this is the pollution the
		// purpose field exists to keep out of the ranking.
		`{"time":"2026-01-03T00:00:00Z","caller":"agent","purpose":"diagnostic","action":"query","result_count":1,"result_ids":["c.md"]}`,
		// Pre-purpose history carries no field, so it cannot be trusted as a
		// recall and is ignored.
		`{"time":"2025-12-01T00:00:00Z","caller":"agent","action":"query","result_count":1,"result_ids":["d.md"]}`,
		// A fetch is not a hit-list appearance, so it does not count either.
		`{"time":"2026-01-04T00:00:00Z","caller":"agent","purpose":"recall","action":"fetch","fetch_id":"e.md"}`,
		// A truncated write must not fail the whole aggregation.
		`{"time":"2026-01-05T00:00:00Z","caller":"agent","purpose":"recall","act`,
	)
	got, err := New(p).Recalls(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("counted ids = %v, want only a.md and b.md", got)
	}
	if got[0].ID != "a.md" || got[0].Count != 2 {
		t.Errorf("top row = %+v, want a.md count 2", got[0])
	}
	if want := "2026-01-02T00:00:00Z"; got[0].Last.UTC().Format(time.RFC3339) != want {
		t.Errorf("a.md last = %v, want %s (the most recent recall)", got[0].Last, want)
	}
	if got[1].ID != "b.md" || got[1].Count != 1 {
		t.Errorf("second row = %+v, want b.md count 1", got[1])
	}
}

// TestRecallsReadsUnboundedRecords pins that no record is too long to count. A
// query record carries one id per returned hit, so `query --limit 0` over a
// large corpus writes a line of unbounded length. Any fixed read ceiling would
// make that one query fail the whole ranking, not just skip the record.
func TestRecallsReadsUnboundedRecords(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.jsonl")
	const n = 30000
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("personal:project-%d/some-entry-name-%d.md", i, i)
	}
	// Written through Append, so the record is exactly what daim itself logs.
	if err := New(p).Append(Event{
		Caller: Agent, Purpose: Recall, Action: "query", Query: "everything",
		ResultCount: n, ResultIDs: ids, Total: n,
	}); err != nil {
		t.Fatal(err)
	}
	// A short record after the long one must still be counted, proving the read
	// resumed rather than aborting the file.
	if err := New(p).Append(Event{
		Caller: Agent, Purpose: Recall, Action: "query", Query: "tls",
		ResultCount: 1, ResultIDs: []string{ids[0]},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := New(p).Recalls(nil)
	if err != nil {
		t.Fatalf("a large record must not fail the ranking: %v", err)
	}
	if len(got) != n {
		t.Fatalf("counted %d ids, want %d", len(got), n)
	}
	if got[0].ID != ids[0] || got[0].Count != 2 {
		t.Errorf("top row = %+v, want %s counted twice", got[0], ids[0])
	}
}

func TestRecallsFiltersBySourceAndMissingLog(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "q.jsonl")
	writeLines(t, p,
		`{"time":"2026-01-01T00:00:00Z","purpose":"recall","action":"query","result_count":2,"result_ids":["personal:a.md","common:b.md"]}`,
	)
	got, err := New(p).Recalls(func(id string) bool { return strings.HasPrefix(id, "common:") })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "common:b.md" {
		t.Errorf("filtered recalls = %v, want only common:b.md", got)
	}

	// A log that does not exist yet means nothing has been recalled, not an error.
	got, err = New(filepath.Join(dir, "absent.jsonl")).Recalls(nil)
	if err != nil || len(got) != 0 {
		t.Errorf("absent log: got (%v,%v), want (empty,nil)", got, err)
	}
}

func TestAppendRecordsZeroHits(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.jsonl")
	l := New(p)
	if err := l.Append(Event{Caller: Human, Action: "query", Query: "x", ResultCount: 0}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &ev); err != nil {
		t.Fatal(err)
	}
	if _, ok := ev["result_count"]; !ok {
		t.Error("result_count must be present for a zero-hit query (phase-2 trigger instrument)")
	}
}
