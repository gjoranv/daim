// Package output renders query hits and full entries for humans and machines
// (--json). The compact list is the token-frugal index: enough to choose what to
// read, which is a title, a description, and the id and classification that
// attribute it. Provenance and the rest of an entry's frontmatter belong to the
// full text, fetched selectively by id; --json carries them on a hit too, since a
// machine caller pays no reading cost for a field it ignores.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gjoranv/daim/internal/config"
	"github.com/gjoranv/daim/internal/entry"
	"github.com/gjoranv/daim/internal/lint"
	"github.com/gjoranv/daim/internal/query"
	"github.com/gjoranv/daim/internal/querylog"
)

// hitList is the machine-readable envelope for a query. It carries the hits plus
// the metadata a caller needs to interpret them: three counts that between them
// say how much matched, how much survived grouping, and how much the limit let
// through, plus whether the OR fallback fired and whether near-miss top-up fired.
type hitList struct {
	Hits  []compactHit `json:"hits"`
	Total int          `json:"total"`
	// Groups is how many hits the ranked list held after sibling plan chunks were
	// collapsed, so a caller can tell a windowed page from a complete one: total
	// counts every matching chunk, including the collapsed siblings, and so
	// exceeds returned even when nothing was truncated.
	Groups   int  `json:"groups"`
	Returned int  `json:"returned"`
	Fallback bool `json:"fallback"`
	ToppedUp bool `json:"topped_up"`
}

// SourceSummary describes one source and its available backend view. Audience
// and role classify the source; backend editability is a separate capability.
type SourceSummary struct {
	Name     string `json:"name"`
	Audience string `json:"audience"`
	Role     string `json:"role"`
	Path     string `json:"path,omitempty"`
	Glob     string `json:"glob,omitempty"`
	Checkout string `json:"checkout,omitempty"`
	Subpath  string `json:"subpath,omitempty"`
	// Location is the configured file-tree location. It is present for both a
	// single path, checkout binding, and glob so an unavailable source remains
	// actionable.
	Location        string     `json:"location,omitempty"`
	Repo            string     `json:"repo,omitempty"`
	Content         string     `json:"content,omitempty"`
	Backend         string     `json:"backend,omitempty"`
	Editable        bool       `json:"editable"`
	ReadPath        string     `json:"read_path,omitempty"`
	Revision        string     `json:"revision,omitempty"`
	WorkingTree     string     `json:"working_tree,omitempty"`
	RefreshedAt     *time.Time `json:"refreshed_at,omitempty"`
	CacheAgeSeconds *int64     `json:"cache_age_seconds,omitempty"`
	Reviewed        bool       `json:"reviewed"`
	Catalogs        string     `json:"catalogs,omitempty"`
	Status          string     `json:"status"`
	Error           string     `json:"error,omitempty"`
	// Count is nil when the source could not be scanned. A ready empty source
	// carries a pointer to zero, which distinguishes it from an unknown count.
	Count *int `json:"count,omitempty"`
}

// Sources renders configured source discovery. Human output intentionally
// keeps the original name/count shape; JSON exposes semantic and location
// metadata for agent callers.
func Sources(w io.Writer, sources []SourceSummary, asJSON bool) error {
	if asJSON {
		if sources == nil {
			sources = []SourceSummary{}
		}
		return writeJSON(w, sources)
	}
	for _, source := range sources {
		if source.Status == "ready" {
			fmt.Fprintf(w, "%-16s %d %s\n", source.Name, *source.Count, plural(*source.Count, "entry", "entries"))
			continue
		}
		fmt.Fprintf(w, "%-16s %s: %s\n", source.Name, source.Status, source.Error)
	}
	if len(sources) > 0 {
		fmt.Fprintln(w)
	}
	printSourceAggregate(w, sources)
	return nil
}

func printSourceAggregate(w io.Writer, sources []SourceSummary) {
	roles := map[string]int{}
	audiences := map[string]int{}
	total := 0
	unavailable := 0
	for _, source := range sources {
		if source.Count == nil {
			unavailable++
			continue
		}
		total += *source.Count
		roles[source.Role] += *source.Count
		audiences[source.Audience] += *source.Count
	}

	if unavailable == 0 {
		fmt.Fprintf(w, "Total: %d %s\n", total, plural(total, "entry", "entries"))
		printSourceBreakdown(w, "By role", roles, sourceRoleOrder)
		printSourceBreakdown(w, "By audience", audiences, config.ValidAudiences)
		return
	}

	fmt.Fprintf(w, "Known total: %d %s; %d %s unavailable\n",
		total, plural(total, "entry", "entries"), unavailable, plural(unavailable, "source", "sources"))
	printSourceBreakdown(w, "By role (ready)", roles, sourceRoleOrder)
	printSourceBreakdown(w, "By audience (ready)", audiences, config.ValidAudiences)
}

// sourceRoleOrder is a display order: records sit with docs before mutable plan
// narratives, matching daim's source preference and the human sources summary.
var sourceRoleOrder = []string{"bundle", "docs", "records", "plans", "staging"}

func printSourceBreakdown(w io.Writer, label string, counts map[string]int, order []string) {
	var groups []string
	for _, category := range order {
		if count := counts[category]; count > 0 {
			groups = append(groups, fmt.Sprintf("%s %d", category, count))
		}
	}
	if len(groups) > 0 {
		fmt.Fprintf(w, "%s: %s\n", label, strings.Join(groups, ", "))
	}
}

func plural(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

// listEntry is the machine-readable shape of one `daim list` entry: the id and
// resolved location plus the frontmatter fields carried by the entry, omitted
// when absent. It is deliberately thinner than compactHit (no ranking, audience,
// or role): list is mechanical enumeration, not retrieval.
type listEntry struct {
	ID          string     `json:"id"`
	Location    string     `json:"location"`
	Type        string     `json:"type,omitempty"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Generated   *generated `json:"generated,omitempty"`
	// Promotion is omitted when absent, which is the eligible case: the
	// candidate sieve reads the marked entries and needs no field for the rest.
	Promotion  string   `json:"promotion,omitempty"`
	Supersedes []string `json:"supersedes,omitempty"`
}

// generated is the machine-readable shape of who composed an entry and when.
// `at` is the entry's resolved content time, so it carries a source-provided
// fallback (a file mtime, an issue's update time) where frontmatter declared
// none; `by` is only ever the declared actor, absent when unknown.
type generated struct {
	By string `json:"by,omitempty"`
	At string `json:"at,omitempty"`
}

// generatedOf renders an entry's generation facts, or nil when it carries
// neither, so the field is omitted rather than emitted empty.
func generatedOf(e entry.Entry) *generated {
	g := generated{By: e.GeneratedBy}
	if !e.Timestamp.IsZero() {
		g.At = e.Timestamp.Format(time.RFC3339)
	}
	if g == (generated{}) {
		return nil
	}
	return &g
}

// verification is the machine-readable shape of one confirmation event. `at` is
// carried as declared, since a date-only value must not read back as midnight.
type verification struct {
	By string `json:"by"`
	At string `json:"at,omitempty"`
}

// provenance is the machine-readable shape of one entry in the `sources` list.
type provenance struct {
	ID       string `json:"id,omitempty"`
	Resource string `json:"resource,omitempty"`
	Title    string `json:"title,omitempty"`
	Author   string `json:"author,omitempty"`
}

func verifiedOf(vs []entry.Verification) []verification {
	if len(vs) == 0 {
		return nil
	}
	out := make([]verification, 0, len(vs))
	for _, v := range vs {
		out = append(out, verification{By: v.By, At: v.At})
	}
	return out
}

func sourcesOf(ss []entry.Source) []provenance {
	if len(ss) == 0 {
		return nil
	}
	out := make([]provenance, 0, len(ss))
	for _, s := range ss {
		out = append(out, provenance{ID: s.ID, Resource: s.Resource, Title: s.Title, Author: s.Author})
	}
	return out
}

// Entries renders a source's entry set for `daim list`. Human output is one
// line per entry (`id — title`), matching the compact style of query hits;
// --json carries the id, resolved location, and carried frontmatter fields for
// skill consumption. The entry order is the source's own scan order.
func Entries(w io.Writer, entries []entry.Entry, asJSON bool) error {
	if asJSON {
		list := make([]listEntry, len(entries))
		for i, e := range entries {
			list[i] = listEntry{
				ID:          e.ID,
				Location:    e.Location,
				Type:        e.Type,
				Title:       e.Title,
				Description: e.Description,
				Generated:   generatedOf(e),
				Promotion:   e.Promotion,
				Supersedes:  e.Supersedes,
			}
		}
		if list == nil {
			list = []listEntry{}
		}
		return writeJSON(w, list)
	}
	for _, e := range entries {
		// One line per entry, so a block-scalar title is folded onto it (see
		// oneLine); --json above carries the declared value.
		fmt.Fprintf(w, "%s — %s\n", e.ID, oneLine(e.Title))
	}
	return nil
}

// Lint renders lint findings. --json emits the findings array verbatim (an
// empty array when clean) for skill consumption; human output groups findings
// under the entry (or catalog file) they belong to. Rendering only: the caller
// owns the non-zero exit when findings exist.
func Lint(w io.Writer, findings []lint.Finding, asJSON bool) error {
	if asJSON {
		if findings == nil {
			findings = []lint.Finding{}
		}
		return writeJSON(w, findings)
	}
	if len(findings) == 0 {
		fmt.Fprintln(w, "no findings")
		return nil
	}
	lastRef := ""
	for _, f := range findings {
		ref := f.ID
		if ref == "" {
			ref = f.Location
		}
		if ref != lastRef {
			if f.ID != "" && f.Location != "" && f.ID != f.Location {
				fmt.Fprintf(w, "%s (%s)\n", f.ID, f.Location)
			} else {
				fmt.Fprintf(w, "%s\n", ref)
			}
			lastRef = ref
		}
		fmt.Fprintf(w, "  %s  %s: %s\n", f.Severity, f.Rule, f.Message)
	}
	return nil
}

// recallRow is the machine-readable shape of one recall-frequency row: the
// entry id, how many genuine recalls returned it, and when it was last
// returned. Deliberately no title or description: the ranking is derived from
// the log alone, so it neither scans sources nor claims the entry still exists.
type recallRow struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
	Last  string `json:"last_recalled"`
}

// Recalls renders recall-frequency rows for `daim recalls`. Human output is one
// line per entry, count first (the ranked quantity), with the last-recalled
// date; --json carries the same three fields, an empty array when the log holds
// no counted recalls.
func Recalls(w io.Writer, counts []querylog.RecallCount, asJSON bool) error {
	if asJSON {
		rows := make([]recallRow, 0, len(counts))
		for _, c := range counts {
			rows = append(rows, recallRow{ID: c.ID, Count: c.Count, Last: c.Last.Format(time.RFC3339)})
		}
		return writeJSON(w, rows)
	}
	if len(counts) == 0 {
		fmt.Fprintln(w, "no recalls logged")
		return nil
	}
	for _, c := range counts {
		fmt.Fprintf(w, "%5d  %s  (last %s)\n", c.Count, c.ID, c.Last.Format("2006-01-02"))
	}
	return nil
}

// compactHit is the machine-readable shape of one hit. It carries the aboutness,
// provenance, and lifecycle fields agent callers need (applies-to, sources,
// superseded-by, generated), so the --json path is not thinner than the text
// output or `daim get`.
type compactHit struct {
	ID           string         `json:"id"`
	Title        string         `json:"title"`
	Description  string         `json:"description,omitempty"`
	Type         string         `json:"type,omitempty"`
	Audience     string         `json:"audience"`
	Role         string         `json:"role"`
	Reviewed     bool           `json:"reviewed"`
	Verified     []verification `json:"verified,omitempty"`
	Promotion    string         `json:"promotion,omitempty"`
	AppliesTo    []string       `json:"applies_to,omitempty"`
	Resource     string         `json:"resource,omitempty"`
	Sources      []provenance   `json:"sources,omitempty"`
	SupersededBy string         `json:"superseded_by,omitempty"`
	Supersedes   []string       `json:"supersedes,omitempty"`
	StaleAfter   string         `json:"stale_after,omitempty"`
	Generated    *generated     `json:"generated,omitempty"`
	Location     string         `json:"location,omitempty"`
	// Matched is "full" when the hit contains every query term and "partial"
	// when it is an OR near-miss (a fallback hit or a topped-up near-miss),
	// so an agent can tell an exact match from a loosened one. It carries the
	// tier signal that the raw score cannot: full and partial hits are scored on
	// two different scales (the AND pass without IDF, the OR pass with it), so a
	// raw score is not comparable across tiers and is deliberately not emitted.
	// Rank order plus this field are the signal; a partial can show a larger raw
	// score than a full above it, which is why no score is shown.
	Matched string `json:"matched"`
	// SiblingCount is how many further chunks of Parent this hit stands for,
	// omitted when it stands only for itself. Parent names the document they
	// share, the reference to escalate to when the group looks central: reading
	// one issue beats fetching thirteen of its chunks.
	SiblingCount int    `json:"sibling_count,omitempty"`
	Parent       string `json:"parent,omitempty"`
}

func hitOf(r query.Result) compactHit {
	e := r.Entry
	return compactHit{
		ID:           e.ID,
		Title:        e.Title,
		Description:  e.Description,
		Type:         e.Type,
		Audience:     e.Audience,
		Role:         e.Role,
		Reviewed:     e.Reviewed,
		Verified:     verifiedOf(e.Verified),
		Promotion:    e.Promotion,
		AppliesTo:    e.AppliesTo,
		Resource:     e.Resource,
		Sources:      sourcesOf(e.Sources),
		SupersededBy: e.SupersededBy,
		Supersedes:   e.Supersedes,
		StaleAfter:   e.StaleAfter,
		Generated:    generatedOf(e),
		Location:     e.Location,
		Matched:      matchLabel(r.Full),
		SiblingCount: r.SiblingCount,
		Parent:       r.Parent,
	}
}

// matchLabel names a hit's match completeness for the --json contract.
func matchLabel(full bool) string {
	if full {
		return "full"
	}
	return "partial"
}

// HitOptions carries the rendering decisions Hits cannot make for itself: which
// shape the caller asked for, how to display ids, and whether the destination
// can render ANSI. They travel together because they are one caller's answer to
// "who is reading this".
type HitOptions struct {
	// JSON selects the machine-readable envelope over the human list.
	JSON bool
	// ShortenID maps a canonical id to its display form; nil leaves ids
	// unchanged. Human output only: --json always carries the canonical id.
	ShortenID func(string) string
	// Color styles the human list with ANSI. Only the caller knows whether the
	// destination is a terminal and whether the reader asked for plain bytes, so
	// the decision is made there and carried here rather than probed.
	Color bool
}

// Hits renders a ranked result list.
//
// The human list leads with the title, because that is what a reader scans; the
// id follows as the fetch handle, with the classification that says what kind of
// thing it is. Each hit is at most three lines, so a page reads as an answer
// rather than a log. Neither the issue URL nor the file path appears: for a plan
// chunk the id encodes the link, for a file entry the id is the path, and
// `daim get` prints the location either way.
//
// When res.Fallback is set, the AND pass matched nothing and these are OR
// (any-token) hits; that is announced so the caller knows the query was
// loosened. When res.ToppedUp is set, the full matches did not fill the page and
// OR near-misses were appended below them; those are marked "(partial)" so the
// caller can tell an exact hit from a near-miss.
func Hits(w io.Writer, res query.Results, opts HitOptions) error {
	if opts.JSON {
		hits := make([]compactHit, len(res.Hits))
		for i, r := range res.Hits {
			hits[i] = hitOf(r)
		}
		return writeJSON(w, hitList{
			Hits:     hits,
			Total:    res.Total,
			Groups:   res.Groups,
			Returned: len(res.Hits),
			Fallback: res.Fallback,
			ToppedUp: res.ToppedUp,
		})
	}
	if len(res.Hits) == 0 {
		fmt.Fprintln(w, "no matches")
		return nil
	}
	st := style{on: opts.Color}
	if res.Fallback {
		fmt.Fprintln(w, "no entry matched all terms; showing best partial (any-term) matches:")
	}
	if res.ToppedUp {
		fmt.Fprintln(w, "fewer entries matched all terms than requested; near-misses shown below marked (partial):")
	}
	shortenID := opts.ShortenID
	if shortenID == nil {
		shortenID = func(id string) string { return id }
	}
	for _, r := range res.Hits {
		fmt.Fprintf(w, "%s%s\n", st.emphasis(oneLine(r.Entry.Title)), marks(r, res.ToppedUp, st))
		if desc := oneLine(r.Entry.Description); desc != "" {
			fmt.Fprintf(w, "  %s\n", desc)
		}
		fmt.Fprintf(w, "  %s\n", attribution(r, shortenID, st))
	}
	// The notice counts groups, not chunks: raising the limit reveals more
	// groups, never the siblings folded behind a representative, so comparing
	// against the chunk total would promise a page that --limit cannot produce.
	if res.Groups > len(res.Hits) {
		fmt.Fprintf(w, "\n%s\n", st.subdued(fmt.Sprintf("showing %d of %d (use --limit to see more)", len(res.Hits), res.Groups)))
	}
	return nil
}

// oneLine folds a value onto the single line the layout gives it. A title or
// description is a display string here, but frontmatter is YAML: a block scalar
// (`description: |`) carries real newlines, and printed as-is one hit becomes five
// unindented lines and the layout's shape is gone. Every internal whitespace run,
// newlines included, collapses to one space.
//
// Only the rendering is folded. The entry keeps the value it declared, so `daim
// get` and --json still carry the author's line breaks; a hit list is an index,
// and an index entry is one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sep joins the parts of a hit's attribution line. One separator throughout
// makes the line read as a single fact rather than the bracket list it replaced,
// where every field looked equally important.
const sep = " · "

// marks are the caveats that qualify a hit as a whole, so they sit on the title
// line where the eye lands rather than in the dimmed suffix. They say different
// things: the review mark is about the content's standing, partial about how much
// of the query it answered.
func marks(r query.Result, toppedUp bool, st style) string {
	out := ""
	// A review mark is printed only when the entry's status differs from what its
	// class of source implies (see config.ReviewedDefault). Marking every merely
	// unreviewed entry would annotate whole pages with a fact the source
	// classification already carries: a staging entry is awaiting curation by
	// definition, so "(unreviewed)" on each of its hits says nothing. The
	// deviation is what deserves a reader's attention, in either direction, so
	// both are marked and the expected case is silent.
	if e := r.Entry; e.Reviewed != config.ReviewedDefault(e.Audience, e.Role) {
		if e.Reviewed {
			out += " " + st.affirm("(reviewed)")
		} else {
			out += " " + st.caution("(unreviewed)")
		}
	}
	// Only marked when the page mixes full and partial hits; a pure fallback list
	// is announced as all-partial by its banner, so per-hit marks would be noise.
	if toppedUp && !r.Full {
		out += " " + st.notice("(partial)")
	}
	return out
}

// attribution renders a hit's subordinate line: the id to fetch by, then what
// kind of entry it is and which source it speaks for. Dimmed, because a reader
// consults it only once a title has interested them.
func attribution(r query.Result, shortenID func(string) string, st style) string {
	e := r.Entry
	parts := []string{shortenID(e.ID)}
	if e.Type != "" {
		parts = append(parts, e.Type)
	}
	if c := classification(e.Audience, e.Role); c != "" {
		parts = append(parts, c)
	}
	if len(e.AppliesTo) > 0 {
		parts = append(parts, "applies-to "+strings.Join(e.AppliesTo, ","))
	}
	line := st.subdued(strings.Join(parts, sep))
	// The sibling count is not attribution but a size: this hit stands for a
	// document's worth of matching material. It keeps default weight so it stays
	// legible in a dimmed line.
	if m := siblingMark(r); m != "" {
		line += st.subdued(sep) + m
	}
	return line
}

// classification pairs the two source-derived labels as one fact: who may read
// the source over what it represents. Both are configured in practice; the pair
// degrades to whichever is present rather than rendering a bare slash.
func classification(audience, role string) string {
	switch {
	case audience != "" && role != "":
		return audience + "/" + role
	case audience != "":
		return audience
	default:
		return role
	}
}

// siblingMark annotates a grouped hit with the sibling chunks collapsed behind
// it, so a reader can tell one chunk from a whole document's worth of matching
// material and knows there is an issue to read rather than chunks to fetch.
func siblingMark(r query.Result) string {
	switch r.SiblingCount {
	case 0:
		return ""
	case 1:
		return "+1 more chunk in this issue"
	default:
		return fmt.Sprintf("+%d more chunks in this issue", r.SiblingCount)
	}
}

// Entry renders a full entry for fetch-by-id.
func Entry(w io.Writer, e entry.Entry, asJSON bool) error {
	if asJSON {
		return writeJSON(w, fullOf(e))
	}
	fmt.Fprintf(w, "# %s\n", e.Title)
	fmt.Fprintf(w, "id:        %s\n", e.ID)
	if e.Type != "" {
		fmt.Fprintf(w, "type:      %s\n", e.Type)
	}
	fmt.Fprintf(w, "audience:  %s\n", e.Audience)
	fmt.Fprintf(w, "role:      %s (%s)\n", e.Role, reviewedWord(e.Reviewed))
	if len(e.AppliesTo) > 0 {
		fmt.Fprintf(w, "applies-to: %s\n", strings.Join(e.AppliesTo, ", "))
	}
	if e.Resource != "" {
		fmt.Fprintf(w, "resource:  %s\n", e.Resource)
	}
	// The labels are the frontmatter fields' own names, so a reader can carry a
	// line here back to the field it summarizes in the frontmatter printed
	// verbatim in the body below. That is what rules out a prettier spelling:
	// `stale_after` keeps the format's underscore though the labels around it
	// are hyphenated, because the field has one and a reader searching the body
	// for it has to find it.
	//
	// The header is not itself a transcribable block, and does not try to be:
	// it is one line per fact, while `sources` is a list of mappings and
	// `applies-to` a list, so only the scalar fields share a shape with their
	// frontmatter. Frontmatter to copy is the body's, not this.
	for _, s := range e.Sources {
		fmt.Fprintf(w, "sources:   %s\n", sourceLine(s))
	}
	if e.SupersededBy != "" {
		fmt.Fprintf(w, "superseded-by: %s\n", e.SupersededBy)
	}
	if e.StaleAfter != "" {
		fmt.Fprintf(w, "stale_after: %s\n", e.StaleAfter)
	}
	if e.Promotion != "" {
		fmt.Fprintf(w, "promotion: %s\n", e.Promotion)
	}
	if g := generatedOf(e); g != nil {
		fmt.Fprintf(w, "generated: %s\n", actorLine(g.By, g.At))
	}
	for _, v := range e.Verified {
		fmt.Fprintf(w, "verified:  %s\n", actorLine(v.By, v.At))
	}
	if e.Location != "" {
		fmt.Fprintf(w, "location:  %s\n", e.Location)
	}
	fmt.Fprintf(w, "\n%s\n", e.Body)
	return nil
}

type fullEntry struct {
	ID           string         `json:"id"`
	Title        string         `json:"title"`
	Description  string         `json:"description,omitempty"`
	Type         string         `json:"type,omitempty"`
	Audience     string         `json:"audience"`
	Role         string         `json:"role"`
	Reviewed     bool           `json:"reviewed"`
	Verified     []verification `json:"verified,omitempty"`
	Promotion    string         `json:"promotion,omitempty"`
	AppliesTo    []string       `json:"applies_to,omitempty"`
	Resource     string         `json:"resource,omitempty"`
	Sources      []provenance   `json:"sources,omitempty"`
	SupersededBy string         `json:"superseded_by,omitempty"`
	Supersedes   []string       `json:"supersedes,omitempty"`
	StaleAfter   string         `json:"stale_after,omitempty"`
	Generated    *generated     `json:"generated,omitempty"`
	Location     string         `json:"location,omitempty"`
	Body         string         `json:"body"`
}

func fullOf(e entry.Entry) fullEntry {
	return fullEntry{
		ID:           e.ID,
		Title:        e.Title,
		Description:  e.Description,
		Type:         e.Type,
		Audience:     e.Audience,
		Role:         e.Role,
		Reviewed:     e.Reviewed,
		Verified:     verifiedOf(e.Verified),
		Promotion:    e.Promotion,
		AppliesTo:    e.AppliesTo,
		Resource:     e.Resource,
		Sources:      sourcesOf(e.Sources),
		SupersededBy: e.SupersededBy,
		Supersedes:   e.Supersedes,
		StaleAfter:   e.StaleAfter,
		Generated:    generatedOf(e),
		Location:     e.Location,
		Body:         e.Body,
	}
}

// sourceLine renders one provenance item on a `daim get` line: the resource it
// names, with the title and author that qualify it. A source that names no
// resource still shows its credit, which is the shape a legacy `origin` with no
// link reads as.
func sourceLine(s entry.Source) string {
	line := s.Resource
	if s.Title != "" {
		if line == "" {
			line = s.Title
		} else {
			line = fmt.Sprintf("%s (%s)", line, s.Title)
		}
	}
	if s.Author != "" {
		if line == "" {
			return "by " + s.Author
		}
		return line + ", by " + s.Author
	}
	return line
}

// actorLine renders an actor-and-time pair as "<actor> at <time>", omitting
// either half when absent so a partially declared fact still reads.
func actorLine(by, at string) string {
	switch {
	case by != "" && at != "":
		return fmt.Sprintf("%s at %s", by, at)
	case by != "":
		return by
	default:
		return at
	}
}

func reviewedWord(reviewed bool) string {
	if reviewed {
		return "reviewed"
	}
	return "unreviewed"
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
