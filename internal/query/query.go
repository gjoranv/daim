// Package query runs keyword/type/applies-to retrieval across all configured
// sources and ranks the hits. Ranking is deliberately crude in phase 1:
// keyword score first, then curation status, source preference, staleness
// and recency as tiebreaks. The engine is swappable by construction;
// this is the zero-infra baseline.
package query

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/kljensen/snowball/english"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
	"github.com/gjoranv/daim/internal/source"
)

// Filter parameterizes a query.
type Filter struct {
	// Keywords are the query tokens. The first pass requires them all to be
	// present somewhere in an entry (AND); if that yields nothing, a second
	// pass matches any token (OR), ranked by IDF-weighted score. Empty matches
	// all entries (browsing with structural filters only).
	Keywords []string
	// Type, if set, restricts to entries of that exact type.
	Type string
	// AppliesTo, if set, restricts to entries whose applies-to contains this
	// substring.
	AppliesTo string
	// IncludePrefs includes preference/feedback entries, which are hidden by
	// default.
	IncludePrefs bool
	// Ungrouped returns the flat chunk list instead of collapsing sibling plan
	// chunks behind their highest-scoring one. It is the drill-down into one
	// issue's chunks; see collapse.
	Ungrouped bool
	// Limit caps the number of returned hits (0 = no limit).
	Limit int
}

// Result is one ranked hit.
type Result struct {
	Entry entry.Entry
	Score float64
	// Full reports that the entry matched every query term (the AND pass). A
	// false value marks an OR near-miss: a partial match surfaced either by the
	// zero-AND fallback or by the top-up that fills an underfull
	// result page. With no query terms (a structural browse) every
	// entry trivially matches, so Full is true.
	Full bool
	// SiblingCount is how many further chunks of the same parent document this
	// hit stands for, collapsed behind it by grouping. Zero when the hit
	// represents only itself, which is every file entry and every plan chunk
	// whose siblings did not match.
	SiblingCount int
	// Parent is the document a plan chunk belongs to, the reference a reader
	// escalates to when the chunk looks central. Set on plan hits in the grouped
	// list; empty for file entries, which have no multi-chunk parent, and under
	// Filter.Ungrouped, which is already the view of one issue's chunks.
	Parent string
}

// Results is a ranked, limited hit list plus the metadata a caller needs to
// interpret it: the total number of matches before truncation and
// which recall mode produced the hits.
type Results struct {
	// Diagnostics describe skipped sources and rejected files, for stderr.
	Diagnostics []error
	// Types and AppliesTo count fields in the safe corpus before filtering.
	Types, AppliesTo map[string]int
	// Hits are the ranked hits, truncated to Filter.Limit.
	Hits []Result
	// Total is the number of matching chunks before grouping and the limit were
	// applied, so a caller can tell a capped subset from the whole set. It counts
	// every matching chunk, including the siblings collapsed behind a
	// representative, which is why it can exceed Groups.
	Total int
	// Groups is the length of the ranked list the limit windows: the hit count
	// after sibling collapsing, equal to Total when nothing collapsed. It is the
	// count a truncation notice must compare against, since raising the limit can
	// only reveal more groups, never the chunks folded behind one.
	Groups int
	// Fallback reports that the strict AND pass matched nothing so the OR
	// (any-token) fallback pass ran. Any hits present come from that pass, ranked
	// by IDF-weighted score, but the flag records that the pass ran, not that it
	// found something: it is true even when the fallback rescues nothing, so a
	// zero-hit query recovered by loosening is distinguishable in the log from one
	// that never needed to loosen (a clean AND match).
	Fallback bool
	// ToppedUp reports that the AND pass underfilled the result page and
	// OR-ranked near-misses were appended below the full matches to restore
	// recall. Mutually exclusive with Fallback.
	ToppedUp bool
}

// field weights for keyword scoring.
const (
	wTitle     = 5
	wAppliesTo = 3
	wDesc      = 3
	wType      = 2
	wProject   = 2
	wBody      = 1
)

// BM25-style term-frequency saturation and length normalization:
// verbose legacy copies that repeat a term stop dominating concise curated
// entries. k1 sets how fast term frequency saturates; b how strongly a
// longer-than-average entry is discounted.
const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// precision multipliers, now multiplicative so they compose with
// saturation instead of swamping it: a title or exact-phrase match lifts the
// relevance base rather than adding a large constant to it.
const (
	multTitlePhrase = 1.6  // whole query appears contiguously in the title
	multAllInTitle  = 1.3  // every query token appears in the title (any order)
	multPhraseOther = 1.15 // whole query appears contiguously in desc/body
)

// score factors: validity and curation are score factors, not just
// tiebreaks, so a keyword-dense superseded or unreviewed copy cannot outrank
// the concise curated entry that replaced it on term frequency alone.
const (
	supersededFactor = 0.25 // superseded-by set, or past stale_after
	reviewedFactor   = 1.3  // reviewed (curated) entry
	preferenceStep   = 0.1  // per-tier source discount (operator bundle highest)
	minSourceFactor  = 0.1  // floor, so a future vocabulary stays positive
)

// top-up floor: a topped-up near-miss earns a page slot only if it matches at
// least one distinctive query term. Matching only common terms never justifies a
// slot, however many of them; a single distinctive term always does. This keeps
// the top-up from filling a long query's page with tail entries that share only
// generic tokens (e.g. "cloud"/"search"); an empty slot beats an off-topic hit
// that costs reader trust and tokens.
//
// distinctiveDocDivisor is the one tuned constant: a term counts as distinctive
// only if it occurs in at most 1/distinctiveDocDivisor of the candidate pool. 3
// (~one third) was chosen analytically, not fit to data: a term in more than a
// third of the pool is too common to make a partial on-topic on its own.
// Document frequency is counted across every source, not per-source, over the
// candidate pool after any structural (--type/--applies-to) filter, so under a
// filter distinctiveness is relative to the filtered set. The floor applies to
// top-up only, never to the zero-match OR fallback, where a weak partial is the
// only recall left.
const distinctiveDocDivisor = 3

// Run gathers entries from all sources, applies the structural filters, then
// scores and ranks by keyword. Matching is AND-first with two recall recoveries:
// if no entry contains every keyword, an OR fallback ranks entries containing
// any keyword by IDF-weighted score, so a stray out-of-vocabulary token no
// longer zeroes an otherwise-good query; otherwise the full matches
// are followed by a partial tier of OR-ranked near-misses, so a concise curated
// entry matching most terms is not hidden by one verbose chunk matching all of
// them. match builds the whole ranked list; Total counts it, and
// Filter.Limit then windows it, so a bounded result is always a prefix of the
// unbounded one.
func Run(sources []source.Source, f Filter) (Results, error) {
	result := Results{Types: map[string]int{}, AppliesTo: map[string]int{}}
	usable := 0
	var candidates []entry.Entry
	for _, s := range sources {
		var entries []entry.Entry
		var rejected []error
		var err error
		if scanner, ok := s.(source.RecallScanner); ok {
			entries, rejected, err = scanner.ScanForRecall()
		} else if err = s.CheckAvailability(); err == nil {
			entries, err = s.Scan()
		}
		result.Diagnostics = append(result.Diagnostics, rejected...)
		if err != nil {
			result.Diagnostics = append(result.Diagnostics, err)
			continue
		}
		usable++
		countFields(entries, result.Types, result.AppliesTo)
		for _, e := range entries {
			if keep(e, f) {
				candidates = append(candidates, e)
			}
		}
	}
	if usable == 0 {
		return result, errors.New("no usable sources; repair or configure a source before querying")
	}

	now := time.Now()
	m := match(candidates, f.Keywords, now)
	rank(m.hits, now)
	total := len(m.hits)
	hits := m.hits
	if !f.Ungrouped {
		hits = collapse(hits)
	}
	groups := len(hits)
	if f.Limit > 0 && len(hits) > f.Limit {
		hits = hits[:f.Limit]
	}
	// ToppedUp means a partial near-miss survived into the returned window.
	// rank keeps full matches first, so a partial can only be the last hit; a
	// fallback list (all partial) is a separate mode, never a top-up.
	toppedUp := !m.fallback && len(hits) > 0 && !hits[len(hits)-1].Full
	result.Hits, result.Total, result.Groups = hits, total, groups
	result.Fallback, result.ToppedUp = m.fallback, toppedUp
	return result, nil
}

// collapse folds sibling chunks of one document behind the highest-scoring one,
// so a page is a set of documents rather than one issue's chunk list. A dedicated
// plan issue is legitimately the most term-dense material for a query about its
// subject, which is how thirteen chunks of one issue came to occupy thirteen of
// eighteen slots and bury the curated entries on the same topic. Ranking is not
// the problem and is left alone: the representative is whichever chunk ranked
// highest, and the slots the siblings vacate go to other documents.
//
// It runs on the ranked list before the limit, which is what frees those slots;
// running after would only shorten the page. The grouping key is the entry's
// declared Parent, set only by a source that chunks one artifact into several
// entries, so a whole-document entry passes through untouched by construction
// rather than by a consumer's reading of its id.
func collapse(hits []Result) []Result {
	out := make([]Result, 0, len(hits))
	rep := map[string]int{}
	for _, h := range hits {
		parent := h.Entry.Parent
		if parent == "" {
			out = append(out, h)
			continue
		}
		if i, seen := rep[parent]; seen {
			// Ranked order means the representative already recorded is the
			// highest-scoring chunk of this parent, so a later sibling only counts.
			out[i].SiblingCount++
			continue
		}
		h.Parent = parent
		rep[parent] = len(out)
		out = append(out, h)
	}
	return out
}

// matchOutcome carries the complete ranked list and whether it is a fallback
// list. fallback means the AND pass was empty so the OR any-token pass ran; any
// hits present are its partial matches, but the flag records that the pass ran,
// not that it produced hits (it is true even when the fallback rescues nothing).
// Otherwise the list is the full-match tier followed by the partial (near-miss)
// tier. Whether near-misses actually reach the caller (ToppedUp) is a property
// of the window, decided in Run after truncation.
type matchOutcome struct {
	hits     []Result
	fallback bool
}

// match runs the AND pass, then builds the rest of the ranked list. With no full
// match it returns the OR fallback. Otherwise it returns the full
// matches followed by the OR-ranked partial tier of near-misses. The
// whole list is always built so Total reflects it regardless of the caller's
// limit; the limit windows the list in Run. The final score is the keyword
// relevance (saturated, length-normalized) scaled by the precision, validity,
// curation, and source factors.
func match(candidates []entry.Entry, keywords []string, now time.Time) matchOutcome {
	kws := normalizeKeywords(keywords)
	fls := make([]fields, len(candidates))
	totalLen := 0
	for i, e := range candidates {
		fls[i] = lower(e)
		totalLen += fls[i].length
	}
	avgLen := 0.0
	if len(candidates) > 0 {
		avgLen = float64(totalLen) / float64(len(candidates))
	}

	// AND pass: the full matches, containing every query term (or, for a
	// keyword-less browse, every entry). isFull tracks them by index so the
	// partial tier can exclude them from the near-miss set without rescoring.
	var full []Result
	isFull := make([]bool, len(candidates))
	for i, e := range candidates {
		if base, ok := scoreAND(fls[i], kws, avgLen); ok {
			score := base * precisionMult(fls[i], kws) * scoreFactors(e, now)
			full = append(full, Result{Entry: e, Score: score, Full: true})
			isFull[i] = true
		}
	}

	// No full match: recover with the OR fallback over any single term. Its
	// hits are all partial, and the distinctiveness floor is off here (last arg
	// false): with no full matches, a weak partial is the only recall left.
	// fallback records that this recovery pass ran, not that it found something:
	// a keyworded query whose AND set was empty always took the fallback path, so
	// the flag is true even when the OR pass rescues nothing. That keeps the
	// query-log miss classification able to tell "fallback rescued nothing" from
	// "fallback not attempted" (a clean AND match, which never reaches here). A
	// keyword-less browse never depends on the fallback, so an empty-corpus browse
	// (len(kws) == 0) is not mislabeled.
	if len(full) == 0 {
		or := scoreOR(candidates, fls, kws, avgLen, now, nil, false)
		return matchOutcome{hits: or, fallback: len(kws) > 0}
	}

	// A keyword-less browse has no partial tier (every entry is a full match).
	if len(kws) == 0 {
		return matchOutcome{hits: full}
	}

	// Append the partial tier: the OR-ranked near-misses (entries missing some
	// query terms, excluded via isFull so full matches are not double-listed).
	// The floor is on here (last arg true): a near-miss must clear minPartialTerms
	// or match a distinctive lone term, so one generic token cannot fill a slot.
	// Built unconditionally, even when the full matches would fill a small
	// window, so Total is the whole ranked-list length and a capped window is
	// never mistaken for the whole set. rank keeps full matches above
	// partial ones; the blended score orders within each tier.
	near := scoreOR(candidates, fls, kws, avgLen, now, isFull, true)
	return matchOutcome{hits: append(full, near...)}
}

// kword is a query token carried alongside its Snowball stem,
// so both the substring and the stem branch of matching are available without
// re-folding per candidate.
type kword struct {
	raw  string
	stem string
}

// normalizeKeywords lowercases the query tokens, drops empty ones, and attaches
// each token's stem. A multi-word token (a quoted phrase) is left unstemmed: it
// is matched as a contiguous substring, and folding a whole phrase to one stem
// would never equal a single field token anyway. The CLI splits keywords on
// whitespace, so it never produces a space-containing token today; this branch
// is the reserved substrate for an explicit --phrase flag (exact-phrase search
// gets explicit syntax rather than overloading shell quoting). Its semantics are
// pinned by TestPhraseTokenMatchesOnlyContiguous.
func normalizeKeywords(keywords []string) []kword {
	out := make([]kword, 0, len(keywords))
	for _, kw := range keywords {
		kw = strings.ToLower(kw)
		if kw == "" {
			continue
		}
		s := kw
		if !strings.ContainsRune(kw, ' ') {
			s = stemToken(kw)
		}
		out = append(out, kword{raw: kw, stem: s})
	}
	return out
}

// stem reduces a lowercased word to its morphological root so that
// singular/plural and -ing/-ed inflections of the same word collapse to a
// common form at match time. It uses the Snowball (Porter2) English
// stemmer, a small, dependency-free algorithm library rather than a framework.
// The true flag stems stop words too; with
// it off english.Stem returns them verbatim, so inflected stop words (having ->
// have) would not fold. Stemming everything keeps one uniform rule. The
// substring branch of matching (see tField.count) covers the prefix hits Porter
// does not, e.g. config/configuration.
func stem(w string) string {
	return english.Stem(w, true)
}

// stemToken stems a token after trimming leading and trailing non-alphanumeric
// runes, so a word at a clause boundary ("tags.", "(tags)", "tagging,") folds to
// the same stem as its bare form. english.Stem leaves such tokens
// unchanged, which would otherwise make the stem branch of matching miss every
// inflected form adjacent to markdown punctuation. Only the stem is trimmed; the
// raw token is kept intact for the substring and raw-phrase branches.
func stemToken(tok string) string {
	return stem(strings.TrimFunc(tok, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}))
}

// FieldValues tallies the distinct type and applies-to values observed across
// every entry in the given sources. It backs the discovery hint shown when a
// --type/--applies-to filter names a value no entry carries, so a
// caller can tell "no entry has that value" from a broken filter.
func FieldValues(sources []source.Source) (types, appliesTo map[string]int, err error) {
	types = map[string]int{}
	appliesTo = map[string]int{}
	for _, s := range sources {
		entries, err := s.Scan()
		if err != nil {
			return nil, nil, err
		}
		countFields(entries, types, appliesTo)
	}
	return types, appliesTo, nil
}

func countFields(entries []entry.Entry, types, appliesTo map[string]int) {
	for _, e := range entries {
		if e.Type != "" {
			types[e.Type]++
		}
		for _, a := range e.AppliesTo {
			if a != "" {
				appliesTo[a]++
			}
		}
	}
}

// keep applies the structural (non-keyword) filters.
func keep(e entry.Entry, f Filter) bool {
	if e.IsPref() && !f.IncludePrefs && !strings.EqualFold(f.Type, e.Type) {
		return false
	}
	if f.Type != "" && !strings.EqualFold(f.Type, e.Type) {
		return false
	}
	if f.AppliesTo != "" && !appliesToMatch(e.AppliesTo, f.AppliesTo) {
		return false
	}
	return true
}

func appliesToMatch(list []string, want string) bool {
	want = strings.ToLower(want)
	for _, a := range list {
		if strings.Contains(strings.ToLower(a), want) {
			return true
		}
	}
	return false
}

// tField is one searchable field lowercased once and tokenized once, so scoring
// across many keywords (and across the AND and OR passes) does not re-lowercase
// or re-tokenize. raw is the lowercased text (for contiguous-phrase matching);
// toks are its whitespace-split tokens with stems the parallel Snowball
// stems; stem is the stems rejoined, for stemmed-phrase matching.
type tField struct {
	raw   string
	stem  string
	toks  []string
	stems []string
}

func newTField(s string) tField {
	raw := strings.ToLower(s)
	toks := strings.Fields(raw)
	stems := make([]string, len(toks))
	for i, t := range toks {
		stems[i] = stemToken(t)
	}
	return tField{raw: raw, stem: strings.Join(stems, " "), toks: toks, stems: stems}
}

// count returns how many of this field's tokens match the keyword. A token
// matches if it contains the raw keyword (the original substring behavior, kept
// intact so prefix hits like "config" in "configuration" still count) or if its
// Snowball stem equals the keyword's stem. The stem branch only
// adds tokens the substring branch missed, so morphological folding widens
// matching without changing the score of entries that already matched.
func (t tField) count(kw kword) int {
	n := strings.Count(t.raw, kw.raw)
	for i, tok := range t.toks {
		if t.stems[i] == kw.stem && !strings.Contains(tok, kw.raw) {
			n++
		}
	}
	return n
}

// fields holds an entry's searchable text prepared for matching. length is the
// entry's token count, used for length normalization.
type fields struct {
	title, desc, typ, project, applies, body tField
	length                                   int
}

func lower(e entry.Entry) fields {
	f := fields{
		title:   newTField(e.Title),
		desc:    newTField(e.Description),
		typ:     newTField(e.Type),
		project: newTField(e.Project),
		applies: newTField(strings.Join(e.AppliesTo, " ")),
		body:    newTField(e.Body),
	}
	f.length = len(f.title.toks) + len(f.desc.toks) + len(f.typ.toks) +
		len(f.project.toks) + len(f.applies.toks) + len(f.body.toks)
	return f
}

// score returns the field-weighted match count of one keyword in the entry.
// Zero means the keyword is absent.
func (fl fields) score(kw kword) int {
	return wTitle*fl.title.count(kw) +
		wAppliesTo*fl.applies.count(kw) +
		wDesc*fl.desc.count(kw) +
		wType*fl.typ.count(kw) +
		wProject*fl.project.count(kw) +
		wBody*fl.body.count(kw)
}

// saturate applies BM25-style term-frequency saturation and length
// normalization to a field-weighted count: repeated terms give diminishing
// returns, and a longer-than-average entry is discounted so verbose copies do
// not dominate concise ones.
func saturate(tf, docLen, avgLen float64) float64 {
	if tf == 0 {
		return 0
	}
	norm := 1.0
	if avgLen > 0 {
		norm = 1 - bm25B + bm25B*docLen/avgLen
	}
	return tf * (bm25K1 + 1) / (tf + bm25K1*norm)
}

// precisionMult rewards title and contiguous-phrase matches so a precise hit
// (title is the query, or the query appears verbatim) outranks scattered body
// tokens. It multiplies the relevance base in both passes. Presence
// and phrase checks are stem-aware, so an inflected title ("tagging
// notes" for query "tags notes") earns the same precision boost as an exact one.
func precisionMult(fl fields, kws []kword) float64 {
	if len(kws) == 0 {
		return 1
	}
	allInTitle := true
	for _, kw := range kws {
		if fl.title.count(kw) == 0 {
			allInTitle = false
			break
		}
	}
	if len(kws) >= 2 {
		rawP := rawPhrase(kws)
		stemP := stemPhrase(kws)
		if phraseIn(fl.title, rawP, stemP) {
			return multTitlePhrase
		}
		if allInTitle {
			return multAllInTitle
		}
		if phraseIn(fl.desc, rawP, stemP) || phraseIn(fl.body, rawP, stemP) {
			return multPhraseOther
		}
		return 1
	}
	if allInTitle {
		return multAllInTitle
	}
	return 1
}

// phraseIn reports whether the query phrase appears contiguously in the field,
// either as the raw query terms or as their stems against the field's stemmed
// text.
func phraseIn(t tField, raw, stem string) bool {
	return strings.Contains(t.raw, raw) || strings.Contains(t.stem, stem)
}

func rawPhrase(kws []kword) string {
	parts := make([]string, len(kws))
	for i, kw := range kws {
		parts[i] = kw.raw
	}
	return strings.Join(parts, " ")
}

func stemPhrase(kws []kword) string {
	parts := make([]string, len(kws))
	for i, kw := range kws {
		parts[i] = kw.stem
	}
	return strings.Join(parts, " ")
}

// scoreFactors is the multiplicative validity/curation/source weight:
// a superseded or expired entry is penalized, a reviewed one boosted, and
// preferred sources higher, so these signals shape the score rather
// than only breaking ties.
func scoreFactors(e entry.Entry, now time.Time) float64 {
	f := 1.0
	if !live(e, now) {
		f *= supersededFactor
	}
	if e.Reviewed {
		f *= reviewedFactor
	}
	f *= sourceFactor(e.Audience, e.Role)
	return f
}

// scoreAND returns the saturated, length-normalized relevance base and whether
// every keyword is present (AND semantics). With no keywords, every entry
// matches with a neutral base of 1 so the score factors still order a browse.
func scoreAND(fl fields, kws []kword, avgLen float64) (float64, bool) {
	if len(kws) == 0 {
		return 1, true
	}
	var base float64
	for _, kw := range kws {
		s := fl.score(kw)
		if s == 0 {
			return 0, false
		}
		base += saturate(float64(s), float64(fl.length), avgLen)
	}
	return base, true
}

// scoreOR ranks every entry that contains at least one keyword by IDF-weighted,
// saturated field score, so rare, discriminating terms drive the ranking and a
// common or out-of-vocabulary term contributes little. IDF is computed over the
// full candidate pool (post structural filters), so corpus rarity is unaffected
// by skip. The precision and score factors are applied here too, consistent with
// the AND pass. Its hits are partial (Full is false).
//
// It backs both OR recoveries: the zero-AND fallback (skip nil, floor false) and
// the top-up (skip flags the full matches, which are already scored by the AND
// pass and must not be double-listed; floor true gates weak near-misses). df is
// the global document frequency of each term across the whole candidate pool
// (all sources), which drives both IDF and the top-up distinctiveness floor.
func scoreOR(candidates []entry.Entry, fls []fields, kws []kword, avgLen float64, now time.Time, skip []bool, floor bool) []Result {
	n := len(candidates)
	df := make([]int, len(kws))
	for _, fl := range fls {
		for j, kw := range kws {
			if fl.score(kw) > 0 {
				df[j]++
			}
		}
	}
	idf := make([]float64, len(kws))
	for j := range kws {
		// Smoothed IDF, always positive; rarer term (smaller df) => larger weight.
		idf[j] = math.Log(float64(n+1)/float64(df[j]+1)) + 1
	}

	var out []Result
	for i, fl := range fls {
		if skip != nil && skip[i] {
			continue
		}
		var base float64
		matched := 0
		distinct := false
		for j, kw := range kws {
			if s := fl.score(kw); s > 0 {
				base += idf[j] * saturate(float64(s), float64(fl.length), avgLen)
				matched++
				if distinctive(df[j], n) {
					distinct = true
				}
			}
		}
		if matched == 0 {
			continue
		}
		// Top-up floor: a near-miss earns a slot only if at least one matched term
		// is distinctive. Matching only common terms never qualifies, however many;
		// one distinctive term always does. Off in the fallback pass, where any
		// match is worth surfacing.
		if floor && !distinct {
			continue
		}
		score := base * precisionMult(fl, kws) * scoreFactors(candidates[i], now)
		out = append(out, Result{Entry: candidates[i], Score: score})
	}
	return out
}

// distinctive reports whether a term is rare enough that a lone match justifies
// a top-up page slot: it occurs in at most 1/distinctiveDocDivisor of the
// candidate pool. df is the term's document frequency across the pool; n is the
// pool size. Integer form of df/n <= 1/distinctiveDocDivisor, exact at the
// boundary.
func distinctive(df, n int) bool {
	return df*distinctiveDocDivisor <= n
}

// sourceFactor is the multiplicative source-preference weight.
// PreferenceRank derives the legacy ordering from audience and role while
// keeping both semantic features intact for attribution and phase 2.
func sourceFactor(audience, role string) float64 {
	f := 1.0 - preferenceStep*float64(config.PreferenceRank(audience, role))
	if f < minSourceFactor {
		return minSourceFactor
	}
	return f
}

// rank sorts results: full matches before partial near-misses,
// then score desc, then live-before-superseded, curated before unreviewed,
// source preference, then recency. The full-first tier keeps AND precision at
// the top and topped-up near-misses below it, and lets the two passes' scores
// (AND base vs IDF-weighted OR base) stay on their own scales without one tier
// interleaving into the other. The remaining factors are already folded into
// the score; they remain here only as deterministic tiebreaks.
func rank(results []Result, now time.Time) {
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.Full != b.Full {
			return a.Full
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if la, lb := live(a.Entry, now), live(b.Entry, now); la != lb {
			return la
		}
		if a.Entry.Reviewed != b.Entry.Reviewed {
			return a.Entry.Reviewed
		}
		if ra, rb := config.PreferenceRank(a.Entry.Audience, a.Entry.Role), config.PreferenceRank(b.Entry.Audience, b.Entry.Role); ra != rb {
			return ra < rb
		}
		return a.Entry.Timestamp.After(b.Entry.Timestamp)
	})
}

// live reports whether an entry is current (not superseded, not stale).
// Superseded and stale entries stay retrievable but rank low. The stale_after
// comparison stays with the field parser, which applies canonical instant
// semantics while retaining the documented legacy date-only fallback.
func live(e entry.Entry, now time.Time) bool {
	if e.SupersededBy != "" {
		return false
	}
	return !entry.Stale(e.StaleAfter, now)
}
