package output

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/entry"
	"github.com/gjoranv/daim/internal/query"
)

func result(id string) query.Result {
	return query.Result{Entry: entry.Entry{ID: id, Title: "T", Audience: "operator", Role: "plans"}, Score: 1}
}

func TestEntryJSONIncludesGenerated(t *testing.T) {
	// Drill-down must not be thinner than the hit list: a fetched entry
	// carries the same actor and RFC3339 content time the hit exposed.
	var b bytes.Buffer
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e := entry.Entry{ID: "x:a.md", Title: "A", Audience: "team", Role: "bundle", GeneratedBy: "claude-code", Timestamp: ts}
	if err := Entry(&b, e, true); err != nil {
		t.Fatal(err)
	}
	var got fullEntry
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Generated == nil {
		t.Fatal("get --json should carry generated")
	}
	if got.Generated.By != "claude-code" || got.Generated.At != "2026-01-02T03:04:05Z" {
		t.Errorf("generated = %+v, want claude-code at RFC3339", *got.Generated)
	}
}

func TestEntryJSONCarriesProvenanceAndTrust(t *testing.T) {
	// sources, resource, verified, and stale_after are the fields the v0.2
	// format names, so a fetched entry must expose all of them.
	var b bytes.Buffer
	e := entry.Entry{
		ID: "x:a.md", Title: "A", Audience: "team", Role: "bundle",
		Resource:   "https://example.test/spec",
		Sources:    []entry.Source{{Resource: "https://example.test/pr/1", Title: "The PR", Author: "human:someone"}},
		Verified:   []entry.Verification{{By: "human:reviewer", At: "2026-07-29"}},
		StaleAfter: "2026-12-01",
		Supersedes: []string{"x:older.md"},
	}
	if err := Entry(&b, e, true); err != nil {
		t.Fatal(err)
	}
	var got fullEntry
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Resource != "https://example.test/spec" {
		t.Errorf("resource = %q", got.Resource)
	}
	if len(got.Sources) != 1 || got.Sources[0].Resource != "https://example.test/pr/1" ||
		got.Sources[0].Title != "The PR" || got.Sources[0].Author != "human:someone" {
		t.Errorf("sources = %+v", got.Sources)
	}
	if len(got.Verified) != 1 || got.Verified[0].By != "human:reviewer" || got.Verified[0].At != "2026-07-29" {
		t.Errorf("verified = %+v", got.Verified)
	}
	if got.StaleAfter != "2026-12-01" {
		t.Errorf("stale_after = %q", got.StaleAfter)
	}
	if len(got.Supersedes) != 1 || got.Supersedes[0] != "x:older.md" {
		t.Errorf("supersedes = %v", got.Supersedes)
	}
}

func TestEntryHumanShowsProvenanceAndTrust(t *testing.T) {
	// The human render is the reader's view of the same facts, so it must not
	// silently drop provenance or a verification.
	var b bytes.Buffer
	e := entry.Entry{
		ID: "x:a.md", Title: "A", Audience: "team", Role: "bundle",
		Resource:   "https://example.test/spec",
		Sources:    []entry.Source{{Resource: "https://example.test/pr/1", Author: "human:someone"}},
		Verified:   []entry.Verification{{By: "human:reviewer", At: "2026-07-29"}},
		StaleAfter: "2026-12-01",
		Body:       "---\ntype: gotcha\nsources:\n  - resource: https://example.test/pr/1\n---\n\nThe knowledge.",
	}
	if err := Entry(&b, e, false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	// Each label is the frontmatter field's own name, so a reader can find the
	// field a line summarizes in the frontmatter the body prints verbatim. No
	// invented spellings: `stale_after`, not a hyphenated one.
	for _, want := range []string{
		"resource:  https://example.test/spec",
		"sources:   https://example.test/pr/1, by human:someone",
		"stale_after: 2026-12-01",
		"verified:  human:reviewer at 2026-07-29",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("human output missing %q, got:\n%s", want, out)
		}
	}
	// The header digests one fact per line; the frontmatter a reader would copy
	// is the body's own, printed verbatim below it. The header is deliberately
	// not that block: a flat `sources: <url>` line is not the list of mappings
	// the field takes, and two of them would be a duplicate YAML key.
	if !strings.Contains(out, e.Body) {
		t.Errorf("human output must print the body verbatim, got:\n%s", out)
	}
}

func hits(rs ...query.Result) query.Results {
	return query.Results{Hits: rs}
}

func TestHitsShortensHumanID(t *testing.T) {
	var b bytes.Buffer
	short := func(id string) string { return strings.Replace(id, "acme/notes#", "notes#", 1) }
	if err := Hits(&b, hits(result("acme/notes#54/body")), HitOptions{ShortenID: short}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, "notes#54/body") || strings.Contains(out, "acme/notes#54/body") {
		t.Errorf("human output should show the short id, got:\n%s", out)
	}
}

func TestHitsJSONKeepsCanonicalID(t *testing.T) {
	var b bytes.Buffer
	short := func(id string) string { return "SHORT" }
	if err := Hits(&b, hits(result("acme/notes#54/body")), HitOptions{JSON: true, ShortenID: short}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Hits) != 1 || got.Hits[0].ID != "acme/notes#54/body" {
		t.Errorf("--json id = %+v, want canonical acme/notes#54/body", got.Hits)
	}
}

func TestHitsJSONIncludesAboutnessAndLifecycle(t *testing.T) {
	// The --json hit must carry applies-to, sources, superseded-by, and
	// generated, so agent callers see aboutness, provenance, and lifecycle state.
	var b bytes.Buffer
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r := query.Result{Entry: entry.Entry{
		ID:           "x:a.md",
		Title:        "A",
		Audience:     "team",
		Role:         "bundle",
		AppliesTo:    []string{"widget"},
		Sources:      []entry.Source{{Resource: "https://example.test/pr/1", Author: "human:someone"}},
		SupersededBy: "x:b.md",
		Supersedes:   []string{"x:older.md"},
		Timestamp:    ts,
	}}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}}, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	h := got.Hits[0]
	if h.Audience != "team" || h.Role != "bundle" {
		t.Errorf("audience/role = %q/%q", h.Audience, h.Role)
	}
	if len(h.AppliesTo) != 1 || h.AppliesTo[0] != "widget" {
		t.Errorf("applies_to = %v", h.AppliesTo)
	}
	if len(h.Sources) != 1 || h.Sources[0].Resource != "https://example.test/pr/1" || h.Sources[0].Author != "human:someone" {
		t.Errorf("sources = %+v", h.Sources)
	}
	if h.SupersededBy != "x:b.md" {
		t.Errorf("superseded_by = %q", h.SupersededBy)
	}
	if len(h.Supersedes) != 1 || h.Supersedes[0] != "x:older.md" {
		t.Errorf("supersedes = %v", h.Supersedes)
	}
	if h.Generated == nil || h.Generated.At != "2026-01-02T03:04:05Z" {
		t.Errorf("generated = %+v", h.Generated)
	}
}

func TestHitsJSONOmitsEmptyLifecycleFields(t *testing.T) {
	// The new fields are omit-when-absent: a hit with none set must not emit them.
	var b bytes.Buffer
	if err := Hits(&b, hits(result("x:a.md")), HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"superseded_by", "supersedes", "sources", "resource", "verified", "stale_after", "generated"} {
		if strings.Contains(b.String(), absent) {
			t.Errorf("empty field %q should be omitted, got:\n%s", absent, b.String())
		}
	}
}

func TestHitsJSONReportsFallback(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Fallback: true}
	if err := Hits(&b, res, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Fallback {
		t.Errorf("--json should report fallback: %s", b.String())
	}
}

func TestHitsJSONMarksTopUpAndMatchCompleteness(t *testing.T) {
	// A topped-up query sets topped_up and labels each hit full or partial,
	// so an agent can tell the exact matches from the near-misses.
	var b bytes.Buffer
	res := query.Results{
		Hits: []query.Result{
			{Entry: entry.Entry{ID: "full", Title: "T", Audience: "team", Role: "bundle"}, Full: true},
			{Entry: entry.Entry{ID: "near", Title: "T", Audience: "team", Role: "bundle"}, Full: false},
		},
		Total:    2,
		ToppedUp: true,
	}
	if err := Hits(&b, res, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.ToppedUp {
		t.Errorf("--json should report topped_up: %s", b.String())
	}
	if got.Hits[0].Matched != "full" || got.Hits[1].Matched != "partial" {
		t.Errorf("matched = %q/%q, want full/partial", got.Hits[0].Matched, got.Hits[1].Matched)
	}
}

func TestHitsJSONOmitsRawScore(t *testing.T) {
	// Full and partial hits are scored on incomparable scales, so a raw score can
	// contradict the rank order (a partial outscoring a full above it). The score
	// is deliberately not emitted; the rank order and matched carry the signal.
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Total: 1}
	if err := Hits(&b, res, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `"score"`) {
		t.Errorf("--json hit must not carry a raw score, got:\n%s", b.String())
	}
}

func TestHitsHumanMarksToppedUpNearMisses(t *testing.T) {
	// The human list flags a topped-up near-miss as (partial); the full match is
	// left unmarked.
	var b bytes.Buffer
	res := query.Results{
		Hits: []query.Result{
			{Entry: entry.Entry{ID: "full", Title: "Full title", Audience: "team", Role: "bundle", Reviewed: true}, Full: true},
			{Entry: entry.Entry{ID: "near", Title: "Near title", Audience: "team", Role: "bundle", Reviewed: true}, Full: false},
		},
		ToppedUp: true,
	}
	if err := Hits(&b, res, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	// The marks trail the title, which keeps every title flush left and scannable.
	out := b.String()
	if !strings.Contains(out, "Near title (partial)") {
		t.Errorf("near-miss should be marked (partial), got:\n%s", out)
	}
	if strings.Contains(out, "Full title (partial)") {
		t.Errorf("full match must not be marked partial, got:\n%s", out)
	}
}

func TestHitsJSONEmptyIsArrayNotNull(t *testing.T) {
	// A zero-hit query must serialize hits as [] (not null): a nil-slice
	// refactor would silently break agent parsers expecting an array.
	var b bytes.Buffer
	if err := Hits(&b, query.Results{}, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"hits": []`) {
		t.Errorf("empty --json hits must be [] not null, got:\n%s", b.String())
	}
}

func TestHitsHumanFooterWhenTruncated(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Total: 42, Groups: 42}
	if err := Hits(&b, res, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "showing 1 of 42") {
		t.Errorf("expected truncation footer, got:\n%s", b.String())
	}
}

func TestHitsHumanNoFooterWhenComplete(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Total: 1, Groups: 1}
	if err := Hits(&b, res, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "showing") {
		t.Errorf("no footer expected when nothing is truncated, got:\n%s", b.String())
	}
}

// The truncation notice counts groups, not chunks. A complete page whose hits
// stand for more chunks than they number must not offer --limit for material
// that raising it cannot produce.
func TestHitsHumanNoFooterWhenOnlySiblingsExceedThePage(t *testing.T) {
	var b bytes.Buffer
	r := result("acme/notes#12/body")
	r.SiblingCount = 12
	res := query.Results{Hits: []query.Result{r}, Total: 13, Groups: 1}
	if err := Hits(&b, res, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "showing") {
		t.Errorf("collapsed siblings are not truncation, got:\n%s", out)
	}
	if !strings.Contains(out, "+12 more chunks in this issue") {
		t.Errorf("the group should name its collapsed siblings, got:\n%s", out)
	}
}

// The sibling annotation is a count of chunks, so one of them reads as one.
func TestHitsHumanSingularSiblingReads(t *testing.T) {
	var b bytes.Buffer
	r := result("acme/notes#12/body")
	r.SiblingCount = 1
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 2, Groups: 1}, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "+1 more chunk in this issue") {
		t.Errorf("want a singular annotation, got:\n%s", b.String())
	}
}

func TestHitsJSONCarriesGroupingFields(t *testing.T) {
	var b bytes.Buffer
	r := result("acme/notes#12/body")
	r.SiblingCount = 12
	r.Parent = "acme/notes#12"
	res := query.Results{Hits: []query.Result{r, result("x:a.md")}, Total: 14, Groups: 2}
	if err := Hits(&b, res, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 14 || got.Groups != 2 || got.Returned != 2 {
		t.Errorf("total/groups/returned = %d/%d/%d, want 14/2/2", got.Total, got.Groups, got.Returned)
	}
	if got.Hits[0].SiblingCount != 12 || got.Hits[0].Parent != "acme/notes#12" {
		t.Errorf("grouping fields = %d/%q", got.Hits[0].SiblingCount, got.Hits[0].Parent)
	}
	// An ungrouped hit omits both rather than carrying a zero and an empty string.
	if got.Hits[1].SiblingCount != 0 || got.Hits[1].Parent != "" {
		t.Errorf("solo hit carries grouping fields: %+v", got.Hits[1])
	}
}

func TestHitsJSONCarriesTotal(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Total: 42}
	if err := Hits(&b, res, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 42 || got.Returned != 1 {
		t.Errorf("total/returned = %d/%d, want 42/1", got.Total, got.Returned)
	}
}

func TestSourcesHumanAggregate(t *testing.T) {
	count := func(n int) *int { return &n }
	tests := []struct {
		name    string
		sources []SourceSummary
		want    string
	}{
		{
			name: "all ready omits zero groups and orders records before plans",
			sources: []SourceSummary{
				{Name: "common", Audience: "team", Role: "bundle", Status: "ready", Count: count(2)},
				{Name: "docs", Audience: "operator", Role: "docs", Status: "ready", Count: count(1)},
				{Name: "records", Audience: "team", Role: "records", Status: "ready", Count: count(3)},
				{Name: "plans", Audience: "operator", Role: "plans", Status: "ready", Count: count(4)},
				{Name: "empty", Audience: "world", Role: "staging", Status: "ready", Count: count(0)},
			},
			want: "\nTotal: 10 entries\n" +
				"By role: bundle 2, docs 1, records 3, plans 4\n" +
				"By audience: operator 5, team 5\n",
		},
		{
			name: "one unavailable source uses ready scope and singular nouns",
			sources: []SourceSummary{
				{Name: "docs", Audience: "operator", Role: "docs", Status: "ready", Count: count(1)},
				{Name: "missing", Audience: "team", Role: "bundle", Status: "missing"},
			},
			want: "\nKnown total: 1 entry; 1 source unavailable\n" +
				"By role (ready): docs 1\n" +
				"By audience (ready): operator 1\n",
		},
		{
			name: "multiple unavailable sources use plural noun",
			sources: []SourceSummary{
				{Name: "missing-one", Audience: "operator", Role: "docs", Status: "missing"},
				{Name: "missing-two", Audience: "team", Role: "bundle", Status: "error"},
			},
			want: "\nKnown total: 0 entries; 2 sources unavailable\n",
		},
		{
			name: "zero sources",
			want: "Total: 0 entries\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := Sources(&out, test.sources, false); err != nil {
				t.Fatal(err)
			}
			if len(test.sources) == 0 && out.String() != test.want {
				t.Errorf("zero-source output = %q, want %q", out.String(), test.want)
				return
			}
			if !strings.HasSuffix(out.String(), test.want) {
				t.Errorf("aggregate footer =\n%s\nwant suffix:\n%s", out.String(), test.want)
			}
		})
	}
}

func TestSourcesHumanUsesSingularEntryRows(t *testing.T) {
	count := 1
	for _, test := range []struct {
		name   string
		source SourceSummary
		want   string
	}{
		{
			name:   "ordinary source",
			source: SourceSummary{Name: "single", Audience: "operator", Role: "docs", Status: "ready", Count: &count},
			want: "single           1 entry\n\n" +
				"Total: 1 entry\nBy role: docs 1\nBy audience: operator 1\n",
		},
		{
			name:   "checkout source",
			source: SourceSummary{Name: "bound", Audience: "operator", Role: "docs", Status: "ready", Count: &count, Checkout: "service", Path: "/tmp/service"},
			want: "bound            1 entry\n\n" +
				"Total: 1 entry\nBy role: docs 1\nBy audience: operator 1\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := Sources(&out, []SourceSummary{test.source}, false); err != nil {
				t.Fatal(err)
			}
			if out.String() != test.want {
				t.Errorf("source output =\n%s\nwant:\n%s", out.String(), test.want)
			}
		})
	}
}

func TestHitsHumanAnnouncesFallback(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Fallback: true}
	if err := Hits(&b, res, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "all terms") {
		t.Errorf("human output should announce the fallback, got:\n%s", b.String())
	}
}

// The hit layout leads with the title, keeps the id subordinate, and spends at
// most three lines per hit. It shows neither the issue URL nor the file path: the
// id is the fetch handle, and `daim get` prints the location.
func TestHitsHumanLayoutIsTitleFirst(t *testing.T) {
	var b bytes.Buffer
	r := query.Result{Entry: entry.Entry{
		ID:          "common:net/tls-termination.md",
		Title:       "Terminate TLS at the edge",
		Description: "All ingress traffic terminates TLS at the gateway.",
		Type:        "decision",
		Audience:    "team",
		Role:        "bundle",
		AppliesTo:   []string{"widget"},
		Reviewed:    true,
		Sources:     []entry.Source{{Resource: "https://example.test/pr/1"}},
		Location:    "/somewhere/local/net/tls-termination.md",
	}, Full: true}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{
		"Terminate TLS at the edge",
		"  All ingress traffic terminates TLS at the gateway.",
		"  common:net/tls-termination.md · decision · team/bundle · applies-to widget",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("layout =\n%q\nwant\n%q", lines, want)
	}
}

// A hit with no description spends two lines rather than an empty one, which is
// what makes omitting a noise description (see entry.FirstProse) read well.
func TestHitsHumanOmitsTheDescriptionLineWhenAbsent(t *testing.T) {
	var b bytes.Buffer
	r := query.Result{Entry: entry.Entry{
		ID: "acme/notes#12/body", Title: "Retrieval design",
		Type: "plan", Audience: "operator", Role: "plans", Reviewed: false,
	}, Full: true}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "Retrieval design\n  acme/notes#12/body · plan · operator/plans\n"
	if b.String() != want {
		t.Errorf("layout = %q, want %q", b.String(), want)
	}
}

// Styling is opt-in and per invocation. Without it the bytes are plain, so pipes,
// redirects, and NO_COLOR runs are unaffected by the palette.
func TestHitsHumanPlainByDefault(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Total: 9, Groups: 9, ToppedUp: true}
	if err := Hits(&b, res, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\x1b[") {
		t.Errorf("unstyled output must carry no escape sequences, got %q", b.String())
	}
}

// With styling on, the title is emphasized, the id and classification dimmed, and
// each marker carries its own color, so a hit's parts are told apart at a glance.
// Every escape is closed, so no styling leaks past the hit that set it.
func TestHitsHumanStylesTheHitParts(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{
		Hits: []query.Result{
			// A team bundle is expected curated, so declaring otherwise is the caution.
			{Entry: entry.Entry{
				ID: "common:a.md", Title: "A title", Type: "gotcha",
				Audience: "team", Role: "bundle", Reviewed: false,
			}, Full: true},
			// An operator bundle is not, so a confirmed one is the affirmation.
			{Entry: entry.Entry{
				ID: "personal:b.md", Title: "B title", Type: "decision",
				Audience: "operator", Role: "bundle", Reviewed: true,
			}, Full: false},
		},
		Total: 4, Groups: 4, ToppedUp: true,
	}
	if err := Hits(&b, res, HitOptions{Color: true}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		ansiBold + "A title" + ansiReset,
		ansiYellow + "(unreviewed)" + ansiReset,
		ansiGreen + "(reviewed)" + ansiReset,
		ansiCyan + "(partial)" + ansiReset,
		ansiDim + "common:a.md · gotcha · team/bundle" + ansiReset,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("styled output missing %q, got %q", want, out)
		}
	}
	if strings.Count(out, "\x1b[") != 2*strings.Count(out, ansiReset) {
		t.Errorf("every styled run must be reset, got %q", out)
	}
}

// The review mark reports a deviation from what the source class implies, not the
// raw flag. An entry whose status is ordinary for its class is left unmarked,
// which is what keeps whole pages of staging or personal entries clean; deviation
// in either direction is marked.
func TestHitsHumanMarksOnlyUnexpectedReviewStatus(t *testing.T) {
	cases := []struct {
		audience, role string
		reviewed       bool
		want           string
	}{
		// Ordinary for the class: no mark either way.
		{"team", "bundle", true, ""},
		{"world", "bundle", true, ""},
		{"operator", "bundle", false, ""},
		{"operator", "staging", false, ""},
		{"team", "docs", true, ""},
		{"team", "records", true, ""},
		{"operator", "plans", false, ""},
		// Deviations, both directions.
		{"team", "bundle", false, " (unreviewed)"},
		{"operator", "plans", true, " (reviewed)"},
		{"operator", "staging", true, " (reviewed)"},
		{"operator", "bundle", true, " (reviewed)"},
	}
	for _, c := range cases {
		var b bytes.Buffer
		r := query.Result{Entry: entry.Entry{
			ID: "x:a.md", Title: "T", Audience: c.audience, Role: c.role, Reviewed: c.reviewed,
		}, Full: true}
		if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
			t.Fatal(err)
		}
		title := strings.SplitN(b.String(), "\n", 2)[0]
		if want := "T" + c.want; title != want {
			t.Errorf("%s/%s reviewed=%v rendered %q, want %q", c.audience, c.role, c.reviewed, title, want)
		}
	}
}

// --json is never styled: the same invocation that colors a human list must emit
// parseable bytes here, since a terminal-attached agent still reads JSON.
func TestHitsJSONIsNeverStyled(t *testing.T) {
	var b bytes.Buffer
	res := query.Results{Hits: []query.Result{result("x:a.md")}, Total: 1, Groups: 1}
	if err := Hits(&b, res, HitOptions{JSON: true, Color: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\x1b[") {
		t.Errorf("--json must carry no escape sequences, got:\n%s", b.String())
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatalf("styled --json did not parse: %v", err)
	}
}

// An entry whose source declares only part of its classification renders what it
// has, never a bare separator standing for a missing label.
func TestHitsHumanClassificationDegradesGracefully(t *testing.T) {
	for _, c := range []struct{ audience, role, want string }{
		{"operator", "bundle", "operator/bundle"},
		{"operator", "", "operator"},
		{"", "bundle", "bundle"},
	} {
		var b bytes.Buffer
		r := query.Result{Entry: entry.Entry{ID: "x:a.md", Title: "T", Audience: c.audience, Role: c.role, Reviewed: false}}
		if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
			t.Fatal(err)
		}
		want := "T\n  x:a.md · " + c.want + "\n"
		if b.String() != want {
			t.Errorf("audience/role %q/%q rendered %q, want %q", c.audience, c.role, b.String(), want)
		}
	}
	var b bytes.Buffer
	r := query.Result{Entry: entry.Entry{ID: "x:a.md", Title: "T"}}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if b.String() != "T\n  x:a.md\n" {
		t.Errorf("an unclassified entry rendered %q", b.String())
	}
}

// Frontmatter is YAML, so a block scalar carries real newlines into a title or
// description. The hit layout gives each one line, so they are folded onto it:
// printed as declared, one hit would spread over five unindented lines and the
// three-line shape would be gone.
func TestHitsHumanFoldsMultilineValuesOntoOneLine(t *testing.T) {
	var b bytes.Buffer
	r := query.Result{Entry: entry.Entry{
		ID:          "common:a.md",
		Title:       "A title\nspilling over\n",
		Description: "Line one.\nLine two.\n  Line three.\n",
		Type:        "decision",
		Audience:    "team",
		Role:        "bundle",
		Reviewed:    true,
	}, Full: true}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "A title spilling over\n" +
		"  Line one. Line two. Line three.\n" +
		"  common:a.md · decision · team/bundle\n"
	if b.String() != want {
		t.Errorf("layout = %q, want %q", b.String(), want)
	}
}

// A description of nothing but whitespace is no description: folding it leaves the
// empty string, so the line is omitted rather than printed blank.
func TestHitsHumanOmitsAWhitespaceOnlyDescription(t *testing.T) {
	var b bytes.Buffer
	r := query.Result{Entry: entry.Entry{
		ID: "common:a.md", Title: "T", Description: "\n  \n", Audience: "team", Role: "bundle", Reviewed: true,
	}, Full: true}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{}); err != nil {
		t.Fatal(err)
	}
	if b.String() != "T\n  common:a.md · team/bundle\n" {
		t.Errorf("layout = %q", b.String())
	}
}

// `daim list` is one line per entry too, so it folds a block-scalar title for the
// same reason the hit list does.
func TestEntriesHumanFoldsMultilineTitle(t *testing.T) {
	var b bytes.Buffer
	es := []entry.Entry{{ID: "common:a.md", Title: "A title\nspilling over\n"}}
	if err := Entries(&b, es, false); err != nil {
		t.Fatal(err)
	}
	if b.String() != "common:a.md — A title spilling over\n" {
		t.Errorf("list line = %q", b.String())
	}
}

// Folding is display only: --json carries the value the author declared, newlines
// and all, so a machine consumer round-trips the frontmatter.
func TestHitsJSONKeepsDeclaredNewlines(t *testing.T) {
	var b bytes.Buffer
	r := query.Result{Entry: entry.Entry{
		ID: "common:a.md", Title: "A title\nspilling over", Description: "One.\nTwo.",
		Audience: "team", Role: "bundle", Reviewed: true,
	}}
	if err := Hits(&b, query.Results{Hits: []query.Result{r}, Total: 1, Groups: 1}, HitOptions{JSON: true}); err != nil {
		t.Fatal(err)
	}
	var got hitList
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Hits[0].Title != "A title\nspilling over" || got.Hits[0].Description != "One.\nTwo." {
		t.Errorf("--json must carry declared newlines, got %+v", got.Hits[0])
	}
}
