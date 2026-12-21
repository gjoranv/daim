package query

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/gjoranv/daim/internal/entry"
	"github.com/gjoranv/daim/internal/source"
)

// stubSource returns a fixed entry set for ranking/filter tests.
type stubSource struct{ entries []entry.Entry }

func (s stubSource) Name() string                 { return "stub" }
func (s stubSource) CheckAvailability() error     { return nil }
func (s stubSource) Scan() ([]entry.Entry, error) { return s.entries, nil }
func (s stubSource) Owns(id string) bool          { return false }
func (s stubSource) Get(id string) (entry.Entry, bool, error) {
	return entry.Entry{}, false, nil
}

func sources(es ...entry.Entry) []source.Source {
	return []source.Source{stubSource{entries: es}}
}

// paddedSources returns es plus enough non-matching filler entries to bring the
// candidate pool to size n, so document-frequency ratios (the top-up
// distinctiveness floor) can be set independently of how many entries match. A
// term a near-miss shares with the full match has df >= 2, so it is distinctive
// only once n >= ~3*df; padding supplies that headroom. The filler title
// "zzfiller" matches no query term used in these tests.
func paddedSources(n int, es ...entry.Entry) []source.Source {
	all := append([]entry.Entry(nil), es...)
	for i := len(all); i < n; i++ {
		all = append(all, entry.Entry{ID: "filler" + strconv.Itoa(i), Title: "zzfiller", Reviewed: true})
	}
	return sources(all...)
}

func TestKeywordANDAndScoring(t *testing.T) {
	// The AND pass defines the full-match tier. Here each single-term near-miss
	// matches only a common term (each query term is in 2 of 3 entries), so the
	// top-up floor suppresses it and only the full match remains. The strict AND
	// set is recoverable by keeping matched: full.
	es := sources(
		entry.Entry{ID: "1", Title: "tls config", Body: "about tls", Reviewed: true},
		entry.Entry{ID: "2", Title: "tls only", Body: "no other term", Reviewed: true},
		entry.Entry{ID: "3", Title: "config only", Body: "unrelated", Reviewed: true},
	)
	res, err := Run(es, Filter{Keywords: []string{"tls", "config"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Error("AND match should not report a fallback")
	}
	if res.Hits[0].Entry.ID != "1" || !res.Hits[0].Full {
		t.Fatalf("full AND match should rank first and be marked full: %+v", ids(res))
	}
	if got := fullIDs(res); !reflect.DeepEqual(got, []string{"1"}) {
		t.Errorf("strict AND set (matched: full) = %v, want [1]", got)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("single common-term near-misses should be floored out: %v", ids(res))
	}
}

func TestORFallbackWhenANDZeroes(t *testing.T) {
	// "widget" is common (all three), "nonesuch" is out of vocabulary. AND over
	// both zeroes; the OR fallback should recover the widget entries and flag it.
	es := sources(
		entry.Entry{ID: "cache", Title: "widget cache", Body: "widget widget", Reviewed: true},
		entry.Entry{ID: "timeout", Title: "widget timeout", Body: "widget timeout steps", Reviewed: true},
		entry.Entry{ID: "tls", Title: "tls", Body: "unrelated", Reviewed: true},
	)
	res, err := Run(es, Filter{Keywords: []string{"widget", "nonesuch"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback {
		t.Fatal("expected OR fallback to be reported")
	}
	if len(res.Hits) != 2 {
		t.Fatalf("want 2 fallback hits, got %v", ids(res))
	}
	for _, r := range res.Hits {
		if r.Entry.ID == "tls" {
			t.Errorf("entry matching no keyword should not appear: %v", ids(res))
		}
	}
}

func TestORFallbackRanksRareTermHigher(t *testing.T) {
	// "widget" appears everywhere (low IDF); "gadget" is rare (high IDF). With
	// no entry containing both, the fallback should rank the gadget entry above
	// entries that only carry the common term.
	es := sources(
		entry.Entry{ID: "common1", Title: "a", Body: "widget notes", Reviewed: true},
		entry.Entry{ID: "common2", Title: "b", Body: "widget notes", Reviewed: true},
		entry.Entry{ID: "common3", Title: "c", Body: "widget notes", Reviewed: true},
		entry.Entry{ID: "rare", Title: "d", Body: "gadget setup", Reviewed: true},
	)
	res, _ := Run(es, Filter{Keywords: []string{"widget", "gadget"}})
	if !res.Fallback || len(res.Hits) == 0 {
		t.Fatalf("expected fallback hits, got %v (fallback=%v)", ids(res), res.Fallback)
	}
	if res.Hits[0].Entry.ID != "rare" {
		t.Errorf("rare-term entry should rank first under IDF weighting, got %v", ids(res))
	}
}

func TestFallbackReportedWhenItRescuesNothing(t *testing.T) {
	// A keyworded query whose AND pass is empty took the fallback path even when
	// the OR pass finds nothing either. The flag records that the pass ran, so the
	// query-log miss classification can tell "fallback rescued nothing" from
	// "fallback not attempted" (a clean AND match, which never reaches the pass).
	es := sources(entry.Entry{ID: "a", Title: "tls", Body: "tls", Reviewed: true})
	res, _ := Run(es, Filter{Keywords: []string{"zzznope"}})
	if len(res.Hits) != 0 {
		t.Fatalf("want no hits, got %v", ids(res))
	}
	if !res.Fallback {
		t.Error("a keyworded zero-hit query must still report the fallback pass ran")
	}
}

func TestBrowseOverEmptyCorpusIsNotFallback(t *testing.T) {
	// A keyword-less browse never depends on the OR fallback, so an empty result
	// (nothing survives the structural filter) must not be mislabeled a fallback,
	// which would conflate it with a loosened keyword query in the log.
	es := sources(entry.Entry{ID: "a", Title: "tls", Type: "gotcha", Reviewed: true})
	res, _ := Run(es, Filter{Type: "nosuchtype"})
	if len(res.Hits) != 0 {
		t.Fatalf("want no hits, got %v", ids(res))
	}
	if res.Fallback {
		t.Error("a keyword-less browse must never report a fallback")
	}
}

func TestPhraseTokenMatchesOnlyContiguous(t *testing.T) {
	// Reserved hook for a future --phrase flag: normalizeKeywords leaves a single
	// space-containing keyword unstemmed and matches it as a contiguous substring,
	// so it lands only where the whole phrase appears verbatim, never where its
	// words merely co-occur. The CLI splits keywords on whitespace and so never
	// produces such a token today; this pins the engine-level exact-phrase
	// semantics that an explicit --phrase syntax would build on.
	es := sources(
		entry.Entry{ID: "contiguous", Title: "widget cache tuning", Reviewed: true},
		entry.Entry{ID: "scattered", Title: "widget sizing and cache limits", Reviewed: true},
	)
	res, err := Run(es, Filter{Keywords: []string{"widget cache"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Error("a contiguous phrase token is a full AND match, not a fallback")
	}
	if got := ids(res); !reflect.DeepEqual(got, []string{"contiguous"}) {
		t.Fatalf("phrase token should match only where the phrase is contiguous, got %v", got)
	}
}

func TestPrefEntriesHiddenByDefault(t *testing.T) {
	es := sources(
		entry.Entry{ID: "k", Title: "widget knowledge", Type: "decision", Reviewed: true},
		entry.Entry{ID: "p", Title: "widget preference", Type: "user", Reviewed: true},
	)
	res, _ := Run(es, Filter{Keywords: []string{"widget"}})
	if len(res.Hits) != 1 || res.Hits[0].Entry.ID != "k" {
		t.Fatalf("pref entry should be hidden: %v", ids(res))
	}
	// Explicit --type user surfaces it.
	res, _ = Run(es, Filter{Keywords: []string{"widget"}, Type: "user"})
	if len(res.Hits) != 1 || res.Hits[0].Entry.ID != "p" {
		t.Fatalf("--type user should surface pref entry: %v", ids(res))
	}
	// --include-prefs surfaces both.
	res, _ = Run(es, Filter{Keywords: []string{"widget"}, IncludePrefs: true})
	if len(res.Hits) != 2 {
		t.Fatalf("--include-prefs should show both: %v", ids(res))
	}
}

func TestTitlePhraseOutranksScatteredBody(t *testing.T) {
	// An exact-title match must beat plan bodies that only
	// repeat one of the terms. Query "widget cache".
	es := sources(
		entry.Entry{ID: "plan1", Title: "Migration plan", Body: "widget widget widget widget cache", Reviewed: true},
		entry.Entry{ID: "plan2", Title: "Rollout", Body: "widget widget widget cache widget", Reviewed: true},
		entry.Entry{ID: "cache", Title: "Widget cache", Body: "how we cache the widget", Reviewed: true},
	)
	res, _ := Run(es, Filter{Keywords: []string{"widget", "cache"}})
	if len(res.Hits) < 1 || res.Hits[0].Entry.ID != "cache" {
		t.Fatalf("exact-title match should rank first, got %v", ids(res))
	}
}

func TestUnknownSourceMetadataRanksLast(t *testing.T) {
	// An entry with metadata outside the known vocabulary (built outside the
	// config-validated path) must rank below known sources, never win the top
	// slot on the preference tiebreak.
	es := sources(
		entry.Entry{ID: "unknown", Title: "tls", Reviewed: true, Audience: "bogus", Role: "bogus"},
		entry.Entry{ID: "known", Title: "tls", Reviewed: true, Audience: "operator", Role: "bundle"},
	)
	res, _ := Run(es, Filter{Keywords: []string{"tls"}})
	if len(res.Hits) != 2 {
		t.Fatalf("want 2 hits, got %d", len(res.Hits))
	}
	if res.Hits[0].Entry.ID != "known" || res.Hits[1].Entry.ID != "unknown" {
		t.Errorf("unknown source metadata should rank last, got %v", ids(res))
	}
}

func TestAudienceRoleReproduceLegacyPreferenceOrder(t *testing.T) {
	es := sources(
		entry.Entry{ID: "operator-bundle", Title: "tls", Reviewed: true, Audience: "operator", Role: "bundle"},
		entry.Entry{ID: "team-bundle", Title: "tls", Reviewed: true, Audience: "team", Role: "bundle"},
		entry.Entry{ID: "docs", Title: "tls", Reviewed: true, Audience: "team", Role: "docs"},
		entry.Entry{ID: "records", Title: "tls", Reviewed: true, Audience: "team", Role: "records"},
		entry.Entry{ID: "plans", Title: "tls", Reviewed: true, Audience: "team", Role: "plans"},
		entry.Entry{ID: "staging", Title: "tls", Reviewed: true, Audience: "operator", Role: "staging"},
	)
	res, _ := Run(es, Filter{Keywords: []string{"tls"}})
	want := []string{"operator-bundle", "team-bundle", "docs", "records", "plans", "staging"}
	if got := ids(res); !reflect.DeepEqual(got, want) {
		t.Errorf("source preference = %v, want %v", got, want)
	}
}

func TestSupersededDenseCopyRanksBelowLiveReplacement(t *testing.T) {
	// A keyword-dense superseded stub must rank below the
	// concise live entry that replaced it, despite much higher term frequency.
	dense := "widget cache field widget cache field widget cache field " +
		"propagation checklist of places to update"
	es := sources(
		entry.Entry{
			ID:           "stub",
			Title:        "Widget cache field propagation checklist",
			Description:  "checklist of places to update a widget cache field",
			Body:         dense,
			Reviewed:     false,
			Audience:     "operator",
			Role:         "staging",
			SupersededBy: "common:gadget/widget-cache-fields.md",
		},
		entry.Entry{
			ID:          "pointer",
			Title:       "Widget cache fields",
			Description: "pointer to the widget cache field checklist",
			Body:        "See the source of truth.",
			Reviewed:    true,
			Audience:    "team",
			Role:        "bundle",
		},
	)
	res, _ := Run(es, Filter{Keywords: []string{"widget", "cache", "field"}})
	if len(res.Hits) != 2 {
		t.Fatalf("want 2 hits, got %v", ids(res))
	}
	if res.Hits[0].Entry.ID != "pointer" {
		t.Errorf("live curated pointer must outrank the superseded dense stub, got %v", ids(res))
	}
}

func TestSupersededStillSurfacesWhenTargeted(t *testing.T) {
	// Superseded entries are deprioritized, not buried. A query aimed
	// straight at one still surfaces it as the top hit when nothing else is a
	// better match; the penalty only reorders it relative to live competitors.
	es := sources(
		entry.Entry{ID: "old", Title: "Zathras protocol handshake", Body: "zathras handshake",
			Reviewed: true, Audience: "team", Role: "bundle", SupersededBy: "common:zathras-v2.md"},
		entry.Entry{ID: "unrelated", Title: "widget cache", Body: "widget", Reviewed: true, Audience: "team", Role: "bundle"},
	)
	res, _ := Run(es, Filter{Keywords: []string{"zathras"}})
	if len(res.Hits) < 1 || res.Hits[0].Entry.ID != "old" {
		t.Fatalf("a superseded entry aimed straight at should surface as top hit, got %v", ids(res))
	}
}

func TestReviewedConciseRanksAboveUnreviewedDense(t *testing.T) {
	// Same source preference and validity, unequal term frequency: a concise reviewed
	// entry outranks a longer, keyword-denser unreviewed one. Curation plus
	// length normalization beat raw repetition.
	es := sources(
		entry.Entry{
			ID:       "dense",
			Title:    "ref",
			Body:     "widget widget widget alpha beta gamma delta epsilon zeta eta theta iota",
			Reviewed: false,
			Audience: "team",
			Role:     "bundle",
		},
		entry.Entry{ID: "curated", Title: "ref", Body: "widget.", Reviewed: true, Audience: "team", Role: "bundle"},
	)
	res, _ := Run(es, Filter{Keywords: []string{"widget"}})
	if len(res.Hits) != 2 {
		t.Fatalf("want 2 hits, got %v", ids(res))
	}
	if res.Hits[0].Entry.ID != "curated" {
		t.Errorf("concise reviewed entry should outrank dense unreviewed, got %v", ids(res))
	}
}

func TestTopUpSurfacesNearMissWhenOneChunkMatchesAllTerms(t *testing.T) {
	// An agent query carries many terms; one verbose plan
	// chunk contains all of them, while the concise curated pointer whose
	// when-to-consult is exactly this scenario matches only most. Under strict
	// AND the chunk was the sole hit and the pointer was absent entirely. Top-up
	// must surface the pointer as a partial near-miss below the full-match chunk.
	kws := []string{"ecommerce", "cloud", "search", "studio",
		"orchestration", "rules", "synonym", "faceting"}
	// Padded to n=6 so the pointer's distinctive terms (ecommerce, studio; df=2)
	// clear the 1/3 floor and it survives the top-up.
	es := paddedSources(6,
		entry.Entry{
			ID:    "notes#52/comment",
			Title: "Design comment",
			Body: "Ecommerce cloud search studio: orchestration rules, " +
				"synonym expansion and faceting across verticals, plus a long " +
				"narrative of implementation notes and rollout steps.",
			Reviewed: false,
			Audience: "operator",
			Role:     "plans",
		},
		entry.Entry{
			ID:          "personal:ecommerce-search-studio.md",
			Title:       "Ecommerce search studio",
			Description: "Pointer for resuming cloud/ecommerce work.",
			Body:        "See the source of truth.",
			Reviewed:    true,
			Audience:    "team",
			Role:        "bundle",
			AppliesTo:   []string{"cloud/ecommerce"},
		},
	)
	res, err := Run(es, Filter{Keywords: kws, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Error("a full-match chunk exists: this is a top-up, not a zero-AND fallback")
	}
	if !res.ToppedUp {
		t.Error("expected top-up to be reported when the AND set underfills the page")
	}
	if len(res.Hits) != 2 {
		t.Fatalf("want the chunk plus the topped-up pointer, got %v", ids(res))
	}
	// AND precision stays at the top: the full-match chunk ranks first, marked
	// full; the pointer surfaces below it, marked partial.
	if res.Hits[0].Entry.ID != "notes#52/comment" || !res.Hits[0].Full {
		t.Errorf("full-match chunk should rank first and be marked full, got %+v", ids(res))
	}
	if res.Hits[1].Entry.ID != "personal:ecommerce-search-studio.md" || res.Hits[1].Full {
		t.Errorf("curated pointer should surface as a partial near-miss, got %+v", ids(res))
	}
}

func TestWindowIsPrefixOfUnbounded(t *testing.T) {
	// A query defines one ranked list (full tier, then partial tier); --limit N
	// is a window onto it, so results(N) is always a prefix of results(0). An
	// unbounded query tops up the near-miss; a window filled by full matches
	// shows the same leading hit without one. Padded to n=6 so the near-miss's
	// shared terms (alpha, beta; df=2) are distinctive and it clears the floor.
	es := paddedSources(6,
		entry.Entry{ID: "full", Title: "alpha beta gamma", Reviewed: true},
		entry.Entry{ID: "near", Title: "alpha beta", Reviewed: true},
	)
	all, _ := Run(es, Filter{Keywords: []string{"alpha", "beta", "gamma"}})
	if !all.ToppedUp || !reflect.DeepEqual(ids(all), []string{"full", "near"}) {
		t.Fatalf("unbounded query should top up the near-miss: %v (topped=%v)", ids(all), all.ToppedUp)
	}
	one, _ := Run(es, Filter{Keywords: []string{"alpha", "beta", "gamma"}, Limit: 1})
	if !reflect.DeepEqual(ids(one), []string{"full"}) {
		t.Fatalf("limit 1 should be the one-element prefix of the unbounded list: %v", ids(one))
	}
	if one.ToppedUp {
		t.Error("a window the full matches already fill should not report a top-up")
	}
}

func TestTotalCountsWholeListRegardlessOfWindow(t *testing.T) {
	// Total is the length of the whole ranked list, never the
	// window. Two full matches plus a near-miss total 3 at every limit, so a
	// caller capped at the two full matches still learns a third hit exists (the
	// truncation footer fires) and the query log's total does not drift with the
	// caller's window size. Padded to n=9 so the near-miss's shared terms (alpha,
	// beta; df=3 with two full matches) are distinctive and it clears the floor.
	es := paddedSources(9,
		entry.Entry{ID: "full1", Title: "alpha beta gamma", Reviewed: true},
		entry.Entry{ID: "full2", Title: "alpha beta gamma delta", Reviewed: true},
		entry.Entry{ID: "near", Title: "alpha beta", Reviewed: true},
	)
	kws := []string{"alpha", "beta", "gamma"}
	capped, _ := Run(es, Filter{Keywords: kws, Limit: 2})
	if capped.Total != 3 {
		t.Errorf("total = %d, want 3 (whole list) even when the window holds only full matches", capped.Total)
	}
	if len(capped.Hits) != 2 || capped.ToppedUp {
		t.Errorf("a window filled by full matches shows no near-miss: hits=%v topped=%v", ids(capped), capped.ToppedUp)
	}
	unbounded, _ := Run(es, Filter{Keywords: kws})
	if unbounded.Total != 3 {
		t.Errorf("unbounded total = %d, want 3 (window-independent)", unbounded.Total)
	}
	if !unbounded.ToppedUp {
		t.Error("unbounded query should surface the near-miss")
	}
}

func TestTopUpFloorRequiresADistinctiveTerm(t *testing.T) {
	// Issue's live cases for the unified rule: a topped-up partial earns a slot
	// only if it matches at least one distinctive term, regardless of how many
	// terms it matches. Padded to n=9 so that, against the 8-term query, "cloud"
	// (df 5) and "search" (df 4) are common while "ecommerce" (df 3), "studio",
	// "orchestration", "synonym", "faceting" (df 2) are distinctive.
	kws := []string{"ecommerce", "cloud", "search", "studio",
		"orchestration", "rules", "synonym", "faceting"}
	es := paddedSources(9,
		// Full match: every term.
		entry.Entry{ID: "chunk", Title: "Design comment", Reviewed: false, Audience: "operator", Role: "plans",
			Body: "Ecommerce cloud search studio orchestration rules synonym faceting rollout notes."},
		// Distinctive (ecommerce, studio) -> survives.
		entry.Entry{ID: "ecommerce-search-studio", Title: "Ecommerce search studio", Reviewed: true, Audience: "team", Role: "bundle",
			Description: "Pointer for resuming cloud/ecommerce work.", AppliesTo: []string{"cloud/ecommerce"}},
		// Common terms only (cloud, search) -> dropped, however many.
		entry.Entry{ID: "logging", Title: "Logging", Body: "cloud search log aggregation",
			Reviewed: true, Audience: "team", Role: "docs"},
		entry.Entry{ID: "logging-quickref", Title: "Logging quick reference", Body: "cloud search quick reference",
			Reviewed: true, Audience: "team", Role: "docs"},
		// Distinctive (orchestration) -> survives.
		entry.Entry{ID: "orchestrator-cluster-controller", Title: "Orchestrator cluster controller", Body: "orchestration in the cloud",
			Reviewed: true, Audience: "team", Role: "docs"},
		// Distinctive (ecommerce, synonym, faceting) -> survives (a lexical floor
		// keeps these; excluding them is the phase-2 semantic layer's job).
		entry.Entry{ID: "rpm", Title: "RPM package listing", Body: "ecommerce synonym faceting jars",
			Reviewed: true, Audience: "team", Role: "docs"},
	)
	res, err := Run(es, Filter{Keywords: kws, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	got := ids(res)
	for _, keep := range []string{"chunk", "ecommerce-search-studio", "orchestrator-cluster-controller", "rpm"} {
		if !containsID(got, keep) {
			t.Errorf("entry with a distinctive term %q must surface: %v", keep, got)
		}
	}
	for _, drop := range []string{"logging", "logging-quickref"} {
		if containsID(got, drop) {
			t.Errorf("common-terms-only partial %q must be floored out: %v", drop, got)
		}
	}
}

func TestTopUpFloorSingleTermDistinctivenessBoundary(t *testing.T) {
	// A single-term near-miss is admitted iff its lone term occurs in at most 1/3
	// of the corpus. Pin the boundary at n=9: df=3 (exactly 1/3) is distinctive
	// and surfaces; df=4 (just over) is floored. df counts the full match too.
	build := func(alphaOnly int) []source.Source {
		es := []entry.Entry{{ID: "full", Title: "alpha beta", Reviewed: true}}
		for i := 0; i < alphaOnly; i++ {
			es = append(es, entry.Entry{ID: "a" + strconv.Itoa(i), Title: "alpha", Reviewed: true})
		}
		for len(es) < 9 {
			es = append(es, entry.Entry{ID: "f" + strconv.Itoa(len(es)), Title: "gamma", Reviewed: true})
		}
		return sources(es...)
	}
	kws := []string{"alpha", "beta"}
	// df(alpha) = 1 full + 2 partials = 3, n = 9 -> exactly 1/3 -> distinctive.
	at, _ := Run(build(2), Filter{Keywords: kws, Limit: 20})
	if !containsID(ids(at), "a0") || !containsID(ids(at), "a1") {
		t.Errorf("at the 1/3 threshold (df=3, n=9), single-term partials should surface: %v", ids(at))
	}
	// df(alpha) = 1 full + 3 partials = 4, n = 9 -> just over 1/3 -> floored.
	over, _ := Run(build(3), Filter{Keywords: kws, Limit: 20})
	for _, id := range []string{"a0", "a1", "a2"} {
		if containsID(ids(over), id) {
			t.Errorf("just over the 1/3 threshold (df=4, n=9), partial %q should be floored: %v", id, ids(over))
		}
	}
}

func TestTopUpFloorLeavesSingleKeywordQueriesUntouched(t *testing.T) {
	// A one-term query has no partials: every match contains the sole term, so it
	// is a full match. The floor never applies, and a common term still returns
	// all its (full) matches.
	es := sources(
		entry.Entry{ID: "a", Title: "cloud one", Reviewed: true},
		entry.Entry{ID: "b", Title: "cloud two", Reviewed: true},
		entry.Entry{ID: "c", Title: "cloud three", Reviewed: true},
		entry.Entry{ID: "d", Title: "unrelated", Reviewed: true},
	)
	res, _ := Run(es, Filter{Keywords: []string{"cloud"}, Limit: 20})
	if len(res.Hits) != 3 {
		t.Fatalf("single common term should return all 3 full matches, got %v", ids(res))
	}
	for _, r := range res.Hits {
		if !r.Full {
			t.Errorf("single-term matches must be full, not partial: %v", r.Entry.ID)
		}
	}
	if res.ToppedUp {
		t.Error("a single-term query has no partials to top up")
	}
}

func TestRankReviewedAndSuperseded(t *testing.T) {
	es := sources(
		entry.Entry{ID: "unrev", Title: "tls", Reviewed: false, Audience: "operator", Role: "staging"},
		entry.Entry{ID: "old", Title: "tls", Reviewed: true, Audience: "team", Role: "bundle", SupersededBy: "new"},
		entry.Entry{ID: "cur", Title: "tls", Reviewed: true, Audience: "team", Role: "bundle"},
	)
	res, _ := Run(es, Filter{Keywords: []string{"tls"}})
	if len(res.Hits) != 3 {
		t.Fatalf("want 3, got %d", len(res.Hits))
	}
	// Same score: live+reviewed first, superseded before unreviewed? live wins:
	// cur (live,reviewed) > old (superseded,reviewed) vs unrev (live,unreviewed).
	if res.Hits[0].Entry.ID != "cur" {
		t.Errorf("current reviewed entry should rank first, got %q", res.Hits[0].Entry.ID)
	}
}

// TestStaleAfterPenalizesButKeeps pins the expiry ranking input on the field the
// format now names: a stale entry is deprioritized against an otherwise
// identical live one, and still returned. The legacy name reads the same way, so
// an unmigrated entry keeps its expiry.
func TestStaleAfterPenalizesButKeeps(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stale entry.Entry
	}{
		{"stale_after", entry.Entry{ID: "stale", Title: "tls", Reviewed: true, Audience: "team", Role: "bundle", StaleAfter: "2020-01-01"}},
		{"legacy valid-until", parsed(t, "---\ntype: decision\ntitle: tls\nvalid-until: 2020-01-01\n---\n\nbody\n", "stale")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stale := tc.stale
			stale.Reviewed, stale.Audience, stale.Role = true, "team", "bundle"
			es := sources(stale, entry.Entry{ID: "live", Title: "tls", Reviewed: true, Audience: "team", Role: "bundle"})
			res, err := Run(es, Filter{Keywords: []string{"tls"}})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Hits) != 2 {
				t.Fatalf("a stale entry stays retrievable; got %v", ids(res))
			}
			if res.Hits[0].Entry.ID != "live" {
				t.Errorf("live entry should outrank the stale one, got %v", ids(res))
			}
		})
	}
}

// parsed builds an entry from frontmatter, so a ranking test can assert on what
// the tolerant parser actually produces rather than on a hand-set field.
func parsed(t *testing.T, src, id string) entry.Entry {
	t.Helper()
	e := entry.ParseMarkdown([]byte(src))
	e.ID = id
	return e
}

func TestPluralSingularMatch(t *testing.T) {
	// A query for "tagging" must match an entry saying "tags", and
	// vice versa, so pre-capture reconciliation does not falsely conclude "no
	// related entries". Stemming collapses both to a common stem.
	es := sources(
		entry.Entry{ID: "tags", Title: "How we handle tags", Body: "notes on tags", Reviewed: true},
		entry.Entry{ID: "unrelated", Title: "networking", Body: "tls", Reviewed: true},
	)
	for _, q := range []string{"tagging", "tag", "tagged", "tags"} {
		res, err := Run(es, Filter{Keywords: []string{q}})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Hits) != 1 || res.Hits[0].Entry.ID != "tags" {
			t.Fatalf("query %q should match the tags entry, got %v", q, ids(res))
		}
		if res.Fallback {
			t.Errorf("query %q should match in the AND pass, not the OR fallback", q)
		}
	}
}

func TestStemMatchesAcrossPunctuation(t *testing.T) {
	// An inflected form at a clause boundary carries trailing
	// punctuation after whitespace tokenization ("tags."), which the stemmer
	// leaves unchanged. Edge punctuation must be trimmed before stemming so the
	// match still lands; markdown prose puts a large share of tokens there.
	es := sources(
		entry.Entry{ID: "period", Title: "Conventions", Body: "notes on tags.", Reviewed: true},
		entry.Entry{ID: "paren", Title: "More", Body: "see the list (tags), below", Reviewed: true},
	)
	for _, id := range []string{"period", "paren"} {
		res, err := Run(es, Filter{Keywords: []string{"tagging"}})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range res.Hits {
			if r.Entry.ID == id {
				found = true
			}
		}
		if !found {
			t.Errorf("query tagging should match entry %q despite adjacent punctuation, got %v", id, ids(res))
		}
	}
}

func TestMultiTermPluralAND(t *testing.T) {
	// A query for "guard axes" missed a title containing "guards ... axes".
	// Both terms must fold and land in the full-match tier despite the plural
	// "guards"; the "guard"-only entry is a partial near-miss below it.
	es := sources(
		entry.Entry{ID: "hit", Title: "Rotating guards along failure axes", Reviewed: true},
		entry.Entry{ID: "miss", Title: "guards only", Reviewed: true},
	)
	res, err := Run(es, Filter{Keywords: []string{"guard", "axes"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback {
		t.Error("both terms present after folding: should be an AND match, not a fallback")
	}
	if res.Hits[0].Entry.ID != "hit" || !res.Hits[0].Full {
		t.Fatalf("AND over inflected terms should put 'hit' first as a full match: %v", ids(res))
	}
	if got := fullIDs(res); !reflect.DeepEqual(got, []string{"hit"}) {
		t.Errorf("strict AND set = %v, want [hit]", got)
	}
}

func TestStemDoesNotOverMatch(t *testing.T) {
	// Guard against over-stemming surprises: the stemmer must not
	// conflate distinct words. "cats" folds to "cat" but "cattle" does not, and
	// "running" folds to "run" while "runner" stays distinct, so a query for one
	// must not drag in an entry that only carries the other.
	es := sources(
		entry.Entry{ID: "cattle", Title: "Herding cattle", Body: "cattle notes", Reviewed: true},
		entry.Entry{ID: "runner", Title: "A lone runner", Body: "runner notes", Reviewed: true},
	)
	res, _ := Run(es, Filter{Keywords: []string{"cats"}})
	if len(res.Hits) != 0 {
		t.Errorf("cats must not match cattle via over-stemming: %v", ids(res))
	}
	res, _ = Run(es, Filter{Keywords: []string{"running"}})
	if len(res.Hits) != 0 {
		t.Errorf("running must not match runner via over-stemming: %v", ids(res))
	}
}

func TestStemEquivalenceClasses(t *testing.T) {
	// The property matching relies on: inflections of one word share a stem, and
	// distinct words do not. Asserted as (in)equalities rather than exact stem
	// strings, so the test tracks the contract, not the library's internal forms.
	same := [][]string{
		{"tag", "tags", "tagging", "tagged"},
		{"guard", "guards"},
		{"plan", "plans", "planning", "planned"},
		{"review", "reviews", "reviewed"},
		{"cache", "caches", "cached", "caching"},
		{"string", "strings"}, // short word not mangled; both fold together
	}
	for _, group := range same {
		want := stem(group[0])
		for _, w := range group[1:] {
			if got := stem(w); got != want {
				t.Errorf("stem(%q)=%q and stem(%q)=%q should be equal", group[0], want, w, got)
			}
		}
	}
	distinct := [][2]string{
		{"cats", "cattle"},
		{"running", "runner"},
		{"string", "thing"},
	}
	for _, pair := range distinct {
		if stem(pair[0]) == stem(pair[1]) {
			t.Errorf("stem(%q) and stem(%q) should differ, both %q", pair[0], pair[1], stem(pair[0]))
		}
	}
}

func TestAppliesToFilter(t *testing.T) {
	es := sources(
		entry.Entry{ID: "a", Title: "x", AppliesTo: []string{"widget"}, Reviewed: true},
		entry.Entry{ID: "b", Title: "x", AppliesTo: []string{"gadget"}, Reviewed: true},
	)
	res, _ := Run(es, Filter{Keywords: []string{"x"}, AppliesTo: "widget"})
	if len(res.Hits) != 1 || res.Hits[0].Entry.ID != "a" {
		t.Fatalf("applies-to filter failed: %v", ids(res))
	}
}

func TestNoKeywordsBrowsing(t *testing.T) {
	es := sources(
		entry.Entry{ID: "a", Title: "x", Type: "decision", Reviewed: true, Timestamp: time.Now()},
		entry.Entry{ID: "b", Title: "y", Type: "gotcha", Reviewed: true},
	)
	res, _ := Run(es, Filter{Type: "decision"})
	if len(res.Hits) != 1 || res.Hits[0].Entry.ID != "a" {
		t.Fatalf("browse-by-type failed: %v", ids(res))
	}
}

func TestFieldValues(t *testing.T) {
	es := sources(
		entry.Entry{ID: "a", Type: "plan", AppliesTo: []string{"widget"}},
		entry.Entry{ID: "b", Type: "plan", AppliesTo: []string{"widget", "gadget"}},
		entry.Entry{ID: "c", Type: "reference"},
		entry.Entry{ID: "d"}, // no type, no applies-to
	)
	types, applies, err := FieldValues(es)
	if err != nil {
		t.Fatal(err)
	}
	if types["plan"] != 2 || types["reference"] != 1 || len(types) != 2 {
		t.Errorf("types = %v, want plan:2 reference:1", types)
	}
	if applies["widget"] != 2 || applies["gadget"] != 1 || len(applies) != 2 {
		t.Errorf("applies = %v, want widget:2 gadget:1", applies)
	}
}

func ids(res Results) []string {
	out := make([]string, len(res.Hits))
	for i, r := range res.Hits {
		out[i] = r.Entry.ID
	}
	return out
}

// fullIDs returns the ids of the full-match hits: the strict AND set recovered
// by filtering the result list to matched: full.
func fullIDs(res Results) []string {
	var out []string
	for _, r := range res.Hits {
		if r.Full {
			out = append(out, r.Entry.ID)
		}
	}
	return out
}

// containsID reports whether id is in the id list.
func containsID(list []string, id string) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// planChunk is one chunk of a mirrored plan issue, the only entry shape that has
// siblings to group. Parent is the fact the plan source stamps on every chunk of
// an issue; grouping keys on it, never on the id.
func planChunk(repo string, number int, chunk, title string) entry.Entry {
	ref := repo + "#" + strconv.Itoa(number)
	return entry.Entry{
		ID:       ref + "/" + chunk,
		Parent:   ref,
		Title:    title,
		Type:     "plan",
		Audience: "operator",
		Role:     "plans",
		Reviewed: true,
	}
}

// One parent document must not consume the page. The highest-scoring chunk
// represents its siblings and the slots they vacate go to other documents, which
// is why collapsing runs on the ranked list before the limit rather than on the
// window.
func TestSiblingChunksCollapseAndFreeSlots(t *testing.T) {
	es := sources(
		planChunk("acme/notes", 12, "body", "tagging alpha"),
		planChunk("acme/notes", 12, "comment-1", "tagging alpha beta"),
		planChunk("acme/notes", 12, "comment-2", "tagging alpha gamma"),
		entry.Entry{ID: "common:tagging.md", Title: "tagging", Reviewed: true},
	)
	res, err := Run(es, Filter{Keywords: []string{"tagging"}, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); len(got) != 2 || !containsID(got, "common:tagging.md") {
		t.Errorf("hits = %v, want one plan representative plus the curated entry", got)
	}
	var rep Result
	for _, r := range res.Hits {
		if r.Parent != "" {
			rep = r
		}
	}
	if rep.Parent != "acme/notes#12" {
		t.Errorf("parent = %q, want acme/notes#12", rep.Parent)
	}
	if rep.SiblingCount != 2 {
		t.Errorf("sibling_count = %d, want 2", rep.SiblingCount)
	}
	// Total counts chunks; Groups counts the list the limit windows.
	if res.Total != 4 || res.Groups != 2 {
		t.Errorf("total/groups = %d/%d, want 4/2", res.Total, res.Groups)
	}
}

// The representative is whichever chunk ranked highest, so grouping changes the
// page's composition without touching the ranking.
func TestGroupRepresentativeIsTheHighestScoringChunk(t *testing.T) {
	es := sources(
		planChunk("acme/notes", 12, "body", "unrelated"),
		planChunk("acme/notes", 12, "comment-1", "tagging tagging tagging"),
	)
	res, err := Run(es, Filter{Keywords: []string{"tagging"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); len(got) != 1 || got[0] != "acme/notes#12/comment-1" {
		t.Errorf("hits = %v, want the term-dense chunk as representative", got)
	}
}

// Chunks of different issues are different documents, and a files entry has no
// multi-chunk parent at all, so neither is collapsed.
func TestGroupingIsPerParentAndSkipsFileEntries(t *testing.T) {
	es := sources(
		planChunk("acme/notes", 12, "body", "tagging one"),
		planChunk("acme/notes", 13, "body", "tagging two"),
		planChunk("other/notes", 12, "body", "tagging three"),
		entry.Entry{ID: "common:tagging.md", Title: "tagging four", Reviewed: true},
	)
	res, err := Run(es, Filter{Keywords: []string{"tagging"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 4 {
		t.Errorf("hits = %v, want all four kept", ids(res))
	}
	for _, r := range res.Hits {
		if r.SiblingCount != 0 {
			t.Errorf("%s collapsed a sibling it does not have", r.Entry.ID)
		}
	}
}

// Ungrouped is the drill-down into one issue's chunks: the flat list, with no
// sibling counts and no parent, and Groups equal to Total.
func TestUngroupedRestoresTheFlatList(t *testing.T) {
	es := sources(
		planChunk("acme/notes", 12, "body", "tagging alpha"),
		planChunk("acme/notes", 12, "comment-1", "tagging beta"),
	)
	res, err := Run(es, Filter{Keywords: []string{"tagging"}, Ungrouped: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("hits = %v, want both chunks", ids(res))
	}
	if res.Groups != res.Total || res.Total != 2 {
		t.Errorf("total/groups = %d/%d, want 2/2", res.Total, res.Groups)
	}
	for _, r := range res.Hits {
		if r.SiblingCount != 0 || r.Parent != "" {
			t.Errorf("%s carries grouping fields in the flat list: %+v", r.Entry.ID, r)
		}
	}
}

// A sibling near-miss is absorbed by its group, so no partial hit reaches the
// page and ToppedUp (which promises hits marked partial) stays false.
func TestGroupingAbsorbsASiblingNearMiss(t *testing.T) {
	es := paddedSources(9,
		planChunk("acme/notes", 12, "comment-1", "alpha beta gamma"),
		planChunk("acme/notes", 12, "body", "alpha beta"),
	)
	kws := []string{"alpha", "beta", "gamma"}
	grouped, err := Run(es, Filter{Keywords: kws})
	if err != nil {
		t.Fatal(err)
	}
	if grouped.ToppedUp {
		t.Errorf("no near-miss reached the page, so ToppedUp must be false: %v", ids(grouped))
	}
	flat, err := Run(es, Filter{Keywords: kws, Ungrouped: true})
	if err != nil {
		t.Fatal(err)
	}
	if !flat.ToppedUp {
		t.Errorf("the flat list does show the near-miss: %v", ids(flat))
	}
}

// A files entry is never grouped, however its id reads. A relative path can
// contain anything a filesystem allows, including a segment that looks like an
// issue ref, so grouping keys on the declared parent: a files source sets none,
// and two files that would share a parsed "parent" stay two hits.
func TestFileEntriesAreNeverGroupedHoweverTheirIDsRead(t *testing.T) {
	es := sources(
		entry.Entry{ID: "personal:notes#12/body.md", Title: "tagging one", Audience: "operator", Role: "bundle"},
		entry.Entry{ID: "personal:notes#12/steps.md", Title: "tagging two", Audience: "operator", Role: "bundle"},
	)
	res, err := Run(es, Filter{Keywords: []string{"tagging"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("hits = %v, want both files kept", ids(res))
	}
	for _, r := range res.Hits {
		if r.SiblingCount != 0 || r.Parent != "" {
			t.Errorf("%s was grouped: %+v", r.Entry.ID, r)
		}
	}
}
