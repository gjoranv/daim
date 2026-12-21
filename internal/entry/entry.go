// Package entry defines the internal knowledge-entry model and a tolerant
// frontmatter parser. It normalizes two on-disk schemas into one model: the
// design's OKF-style frontmatter (top-level `type`, `applies-to`, ...) and the
// existing Claude Code runtime-memory schema (top-level `name`/`description`
// with fields nested under `metadata:`). Original type values are preserved,
// never remapped.
package entry

import (
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Entry is one unit of retrievable knowledge, from any source.
type Entry struct {
	// ID is a stable, provenance-bearing identifier. For file entries it is
	// "<source>:<relpath>"; for plan chunks "<repo>#<n>/body" or
	// "<repo>#<n>/comment-<numeric-id>". It survives re-scans and re-syncs so
	// the query log's fetched-id references stay meaningful.
	ID string
	// Title, Description are the compact-index fields.
	Title       string
	Description string
	// Type is the entry's declared type, preserved verbatim from frontmatter
	// (e.g. decision, gotcha, pointer, or legacy user/memory/project).
	Type string
	// AppliesTo lists the code the entry describes: repos, optionally
	// repo:path refs.
	AppliesTo []string
	// Resource is the underlying asset the entry describes, when it describes
	// one: the source of truth a pointer entry defers to. Provenance (how the
	// knowledge was arrived at) is Sources, a separate fact.
	Resource string
	// Sources is the entry's provenance: the artifacts the knowledge derives
	// from, each with the credit due it. Legacy `source` / `origin`
	// frontmatter reads into it (see ParseMarkdown).
	Sources []Source
	// SupersededBy / StaleAfter support lifecycle ranking.
	SupersededBy string
	StaleAfter   string
	// Supersedes is the other end of the supersede link: the entries this one
	// replaces. It carries no ranking weight (SupersededBy is the side ranking
	// reads), but it is a stored id reference, so it is parsed and validated.
	// A scalar or a list is accepted, since an entry may replace several.
	Supersedes []string
	// Promotion is the operator's per-entry promotion disposition, empty when
	// the entry is eligible. See ValidPromotions.
	Promotion string

	// Audience says who may read the source; Role says what the source
	// represents. Both are source-derived semantic labels used for attribution
	// and as independent ranking features.
	Audience string
	Role     string
	// GeneratedBy names the actor that composed the entry's text, in the actor
	// convention (`<producer>/<version>`, `human:<id>`, `process:<id>`).
	GeneratedBy string
	// Verified lists the confirmation events the entry declares, in declaration
	// order. A human-actor verification is what makes an entry curated, which is
	// how Reviewed is derived below.
	Verified []Verification
	// Reviewed marks curated vs unreviewed content; always visible to readers
	// and ranking. It is derived, not a frontmatter mirror: a declared
	// verification means curated. ReviewedSet reports whether the entry
	// declared curation at all, so a source can apply its configured default
	// only when it did not.
	Reviewed    bool
	ReviewedSet bool
	// Timestamp is when the entry's content last meaningfully changed: its
	// declared `generated.at` when present, else a source-provided fallback
	// (e.g. file mtime), used for recency ranking.
	Timestamp time.Time

	// SourceName is the configured source this entry came from.
	SourceName string
	// Parent is the id of the document this entry is one chunk of, empty when the
	// entry is a whole document. Only a source that splits one artifact into
	// several entries sets it (today: plan issues, chunked per body and comment),
	// and it is that source's own reference, not something derived from the chunk
	// id: an id is a string a consumer can misread, and a files entry whose
	// relative path happens to look like an issue ref must not read as a chunk of
	// one. Consumers that group siblings key on this field.
	Parent string
	// Project is a provenance label (e.g. the Claude project or repo the
	// entry was captured under). May be empty.
	Project string
	// Location is a human-facing pointer to the underlying artifact (file
	// path or issue URL) for drill-down.
	Location string
	// Body is the full entry text, loaded for fetch-by-id.
	Body string
}

// humanActorPrefix marks a person in the actor convention used by the identity
// fields GeneratedBy and Verification.By.
const humanActorPrefix = "human:"

// Source is one provenance item: an artifact the knowledge derives from, plus
// the credit due it. Resource names the artifact (an absolute URL, a
// bundle-relative path, or a scope description); ID is the stable key a body
// footnote cites to attribute a single claim; Author credits whose work the
// knowledge derives from, in the actor convention.
//
// The format's optional credibility signals (`usage_count`, `last_modified`,
// and the `usage_window` sibling) are deliberately not modeled: they describe
// how heavily a queried dataset was exercised, which no daim knowledge kind
// carries and nothing here ranks on. Reading them would only round-trip fields
// nothing writes.
type Source struct {
	ID       string
	Resource string
	Title    string
	Author   string
}

// Verification is one confirmation event: who confirmed the content and when.
// At is kept as declared rather than parsed, since nothing ranks on it and a
// date-only value must not be displayed back as a midnight datetime.
type Verification struct {
	By string
	At string
}

// HumanVerified reports whether any verification event names a human actor.
// Only a human confirmation counts as curation: the actor convention reserves
// the `human:` prefix for hand-authored or human-confirmed content, so an
// automated process's confirmation is provenance without being review.
func (e Entry) HumanVerified() bool {
	for _, v := range e.Verified {
		if strings.HasPrefix(v.By, humanActorPrefix) {
			return true
		}
	}
	return false
}

// prefKinds are runtime-memory types that hold preferences/behavioral feedback
// rather than durable knowledge. They are excluded from query results by
// default.
var prefKinds = map[string]bool{
	"user":     true,
	"feedback": true,
}

// IsPref reports whether the entry's type is a preference/feedback kind that
// should be hidden from knowledge queries unless explicitly requested.
func (e Entry) IsPref() bool {
	return prefKinds[strings.ToLower(e.Type)]
}

// LifecycleRef is one outbound id reference an entry declares, paired with the
// frontmatter field it came from so a report can name the field.
type LifecycleRef struct {
	Field string
	Value string
}

// LifecycleRefs returns the entry's supersede-link references, both ends of the
// link, in frontmatter-field order. These values are stored ids rather than
// prose: the referent has to exist for the link to mean anything, which is what
// `daim lint` resolves. Knowing which fields carry ids belongs with the schema
// that defines them, so the list lives here rather than in the linter.
func (e Entry) LifecycleRefs() []LifecycleRef {
	var refs []LifecycleRef
	if e.SupersededBy != "" {
		refs = append(refs, LifecycleRef{Field: "superseded-by", Value: e.SupersededBy})
	}
	for _, v := range e.Supersedes {
		if v != "" {
			refs = append(refs, LifecycleRef{Field: "supersedes", Value: v})
		}
	}
	return refs
}

// ValidPromotions is the vocabulary of the optional `promotion` field: a
// disposition an operator sets and a later promotion session honors. Absent
// means eligible, so every value names an exception:
//
//   - never: out of promotion scope, set at creation or later.
//   - hold: an explicit no at review time, with the reason in the body.
//   - needs-record: parked behind an evidence gate.
//
// Unlike the entry-type vocabulary (a per-deployment convention that lives in
// config), these values are the disposition's whole meaning: a session reading
// an unrecognized one cannot act on it. So they live in code.
var ValidPromotions = []string{"never", "hold", "needs-record"}

// IsValidPromotion reports whether s is one of the dispositions. The empty
// string is not: eligibility is expressed by omitting the field, so a present
// but blank one is an unfinished edit, not the eligible case. Whether the field
// was declared at all is the caller's question, and one this value cannot
// answer: a bare `promotion:` key parses to the same empty string as no field
// (see the promotion check in internal/lint, which reads the raw key set).
func IsValidPromotion(s string) bool {
	for _, v := range ValidPromotions {
		if s == v {
			return true
		}
	}
	return false
}

// rawFrontmatter is the flexible shape used to read either schema. It carries
// both the current field names and the retired ones they replaced, so a bundle
// mid-migration and any externally owned content stay readable; ParseMarkdown
// prefers the current name wherever both appear.
type rawFrontmatter struct {
	Type         string        `yaml:"type"`
	Title        string        `yaml:"title"`
	Name         string        `yaml:"name"`
	Description  string        `yaml:"description"`
	AppliesTo    stringOrSlice `yaml:"applies-to"`
	Resource     string        `yaml:"resource"`
	Sources      []rawSource   `yaml:"sources"`
	Generated    rawGenerated  `yaml:"generated"`
	Verified     verifications `yaml:"verified"`
	SupersededBy string        `yaml:"superseded-by"`
	Supersedes   stringOrSlice `yaml:"supersedes"`
	StaleAfter   string        `yaml:"stale_after"`
	Promotion    string        `yaml:"promotion"`
	Metadata     yaml.Node     `yaml:"metadata"`

	// Retired names, still read. `source` is accepted as a scalar or a list,
	// the two shapes the pre-v0.2 format spec allowed.
	Source     stringOrSlice `yaml:"source"`
	Origin     string        `yaml:"origin"`
	ValidUntil string        `yaml:"valid-until"`
	Timestamp  string        `yaml:"timestamp"`
	Reviewed   *bool         `yaml:"reviewed"`

	// NodeType is an inbox-shape alias for `type`, read only from the nested
	// metadata view (see nested). daim's own vocabulary spells the field `type`
	// at top level, so a top-level `node_type` stays an unknown field.
	NodeType string `yaml:"node_type"`
}

// nested reads the entry's `metadata:` mapping with the same frontmatter
// vocabulary, one level down. The runtime-memory schema this parser normalizes
// nests its fields there, and it is externally owned and permanently live, so a
// known field found under `metadata:` is read rather than ignored.
//
// Decoding into rawFrontmatter, rather than probing a generic map key by key, is
// what keeps the two levels honest: every field is parsed by the exact same rules,
// so a scalar-or-list `applies-to` or a single-mapping `verified` behaves
// identically wherever it was declared. A non-mapping or undecodable `metadata:`
// yields the zero value, leaving the entry to its top-level fields.
func (raw rawFrontmatter) nested() rawFrontmatter {
	var meta rawFrontmatter
	if raw.Metadata.Kind != yaml.MappingNode {
		return meta
	}
	if err := raw.Metadata.Decode(&meta); err != nil {
		return rawFrontmatter{}
	}
	return meta
}

// rawSource mirrors one `sources` item. The credibility signals are read into
// nothing (see Source), so they are absent here too.
type rawSource struct {
	ID       string `yaml:"id"`
	Resource string `yaml:"resource"`
	Title    string `yaml:"title"`
	Author   string `yaml:"author"`
}

// rawGenerated mirrors the `generated` mapping.
type rawGenerated struct {
	By string `yaml:"by"`
	At string `yaml:"at"`
}

// rawVerification mirrors one verification event.
type rawVerification struct {
	By string `yaml:"by"`
	At string `yaml:"at"`
}

// verifications reads `verified` in either shape the format allows: a single
// event mapping, or a list of them.
type verifications []Verification

func (v *verifications) UnmarshalYAML(value *yaml.Node) error {
	*v = nil
	decode := func(n *yaml.Node) error {
		var raw rawVerification
		if err := n.Decode(&raw); err != nil {
			return err
		}
		*v = append(*v, Verification{By: raw.By, At: raw.At})
		return nil
	}
	switch value.Kind {
	case yaml.MappingNode:
		return decode(value)
	case yaml.SequenceNode:
		for _, n := range value.Content {
			if err := decode(n); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

// ParseMarkdown parses a markdown document with optional YAML frontmatter into
// an Entry. Fields not present are left zero; the caller fills source-derived
// defaults (id, audience, role, reviewed, timestamp fallback, location).
func ParseMarkdown(data []byte) Entry {
	fm, body := splitFrontmatter(data)
	var e Entry
	e.Body = strings.TrimRight(string(data), "\n")

	if fm == nil {
		e.Description = FirstProse(body)
		return e
	}
	var raw rawFrontmatter
	if err := yaml.Unmarshal(fm, &raw); err != nil {
		// Unparseable frontmatter: fall back to body-derived description.
		e.Description = FirstProse(body)
		return e
	}

	// Every field falls back to its nested `metadata:` declaration, and top level
	// wins wherever both are present. Reading only `metadata.type` (the one case
	// this parser used to honor) left the rest of the vocabulary invisible when an
	// entry followed the nested schema throughout: a nested `promotion` or
	// lifecycle id carried data that lint could not validate and no consumer could
	// follow. `daim lint` reports a field declared at both levels, since the
	// nested one is then silently dropped.
	//
	// Which level wins turns on whether the top level *declared* the field, never on
	// whether its value came out non-empty. The two differ in exactly the cases that
	// matter: a bare `promotion:` key is an unfinished edit that lint reports, not an
	// invitation to read `metadata.promotion`; and a `generated:` mapping carrying
	// only `at` is the entry's own answer for `generated`, so borrowing `by` from the
	// nested mapping would compose a value neither level declared. Each field is
	// therefore taken whole from one level, named by the frontmatter keys that govern
	// it, so a fallback can never blend the two.
	meta := raw.nested()
	declared := declaredFields(fm)
	fromTop := func(names ...string) bool {
		for _, name := range names {
			if declared[name] {
				return true
			}
		}
		return false
	}
	e.Title = pick(fromTop("title", "name"), firstNonEmpty(raw.Title, raw.Name), firstNonEmpty(meta.Title, meta.Name))
	e.Description = pick(fromTop("description"), raw.Description, meta.Description)
	e.Type = pick(fromTop("type"), raw.Type, firstNonEmpty(meta.Type, meta.NodeType))
	e.AppliesTo = pick(fromTop("applies-to"), raw.AppliesTo, meta.AppliesTo)
	e.Resource = pick(fromTop("resource"), raw.Resource, meta.Resource)
	e.Sources = pick(fromTop("sources", "source", "origin"), sourcesOf(raw), sourcesOf(meta))
	e.SupersededBy = pick(fromTop("superseded-by"), raw.SupersededBy, meta.SupersededBy)
	e.Supersedes = pick(fromTop("supersedes"), raw.Supersedes, meta.Supersedes)
	e.StaleAfter = pick(fromTop("stale_after", "valid-until"),
		firstNonEmpty(raw.StaleAfter, raw.ValidUntil), firstNonEmpty(meta.StaleAfter, meta.ValidUntil))
	e.Promotion = pick(fromTop("promotion"), raw.Promotion, meta.Promotion)
	e.GeneratedBy = pick(fromTop("generated"), raw.Generated.By, meta.Generated.By)
	e.Verified = pick(fromTop("verified"), raw.Verified, meta.Verified)
	reviewed := pick(fromTop("reviewed"), raw.Reviewed, meta.Reviewed)
	switch {
	case len(e.Verified) > 0:
		// A declared verification states the entry's curation, so the source
		// default no longer applies. Only a human actor makes it reviewed; a
		// process confirmation is provenance, not review.
		e.Reviewed = e.HumanVerified()
		e.ReviewedSet = true
	case reviewed != nil:
		e.Reviewed = *reviewed
		e.ReviewedSet = true
	}
	stamp := pick(fromTop("generated", "timestamp"),
		firstNonEmpty(raw.Generated.At, raw.Timestamp), firstNonEmpty(meta.Generated.At, meta.Timestamp))
	if t, ok := ParseTime(stamp); ok {
		e.Timestamp = t
	}
	if e.Description == "" {
		e.Description = FirstProse(body)
	}
	return e
}

// SplitFrontmatter exposes the tolerant parser's own frontmatter/body split for
// write-side tooling (lint), so it validates the exact bytes daim reads. fm is
// nil when the document carries no frontmatter block.
func SplitFrontmatter(data []byte) (fm []byte, body string) {
	return splitFrontmatter(data)
}

// splitFrontmatter separates a leading YAML frontmatter block (delimited by
// lines containing only ---) from the body. Returns nil frontmatter if absent.
func splitFrontmatter(data []byte) (fm []byte, body string) {
	s := string(data)
	if !strings.HasPrefix(s, "---\n") && !strings.HasPrefix(s, "---\r\n") {
		return nil, s
	}
	rest := s[strings.IndexByte(s, '\n')+1:]
	lines := strings.Split(rest, "\n")
	for i, ln := range lines {
		if strings.TrimRight(ln, "\r") == "---" {
			fmBlock := strings.Join(lines[:i], "\n")
			bodyBlock := strings.Join(lines[i+1:], "\n")
			return []byte(fmBlock), strings.TrimLeft(bodyBlock, "\n")
		}
	}
	return nil, s
}

// Fence describes an open fenced code block: the delimiting character and how long
// the opening run was. Both matter. A fence is closed only by a run of the same
// character at least as long as the opener, which is what lets a four-backtick fence
// hold a three-backtick example: the way one document's markdown gets quoted inside
// another. Matching on the character alone ends the outer fence at the inner one and
// exposes the rest of the example as live markdown, which every consumer that skips
// fenced code then misreads.
//
// It lives here, beside the other markdown helpers the whole tool shares
// (SplitFrontmatter, FirstProse), so the linter's body scan and the catalog
// generator's section detection cannot disagree about where code blocks are.
type Fence struct {
	char   byte
	length int
}

// OpeningFence reports the fence a line opens, if any. A backtick fence's info
// string may not itself contain a backtick, which is what keeps a line like
// ```` ```a``` ```` from reading as an opener.
func OpeningFence(line string) (Fence, bool) {
	char, length, rest, ok := fenceRun(line)
	if !ok || (char == '`' && strings.ContainsRune(rest, '`')) {
		return Fence{}, false
	}
	return Fence{char: char, length: length}, true
}

// ClosedBy reports whether the line ends this fence: the same character, a run at
// least as long as the opener, and nothing but whitespace after it.
func (f Fence) ClosedBy(line string) bool {
	char, length, rest, ok := fenceRun(line)
	return ok && char == f.char && length >= f.length && strings.TrimSpace(rest) == ""
}

// fenceRun splits a possible fence delimiter into its character, its run length,
// and whatever follows on the line.
func fenceRun(line string) (char byte, length int, rest string, ok bool) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	if indent > 3 {
		return 0, 0, "", false
	}
	run := line[indent:]
	if run == "" || (run[0] != '`' && run[0] != '~') {
		return 0, 0, "", false
	}
	char = run[0]
	for length < len(run) && run[length] == char {
		length++
	}
	if length < 3 {
		return 0, 0, "", false
	}
	return char, length, run[length:], true
}

// FirstProse returns the first line of body text that reads as prose, used as a
// description fallback for an entry that declares no `description`.
//
// Structure is not description. A document that opens with a table, a diagram,
// or a catalog marker has said nothing about itself yet, so those lines are
// skipped and the search continues. A body that is nothing but structure (a pure
// table or diagram) yields no description at all: the caller then omits the
// line, which reads better than a table header pretending to be a summary.
func FirstProse(body string) string {
	lines := strings.Split(body, "\n")
	var fence Fence
	inFence, inComment, inTable := false, false, false
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if inFence {
			// A fence with no closer runs to the end of the body, which is exactly
			// what leaving inFence set does.
			inFence = !fence.ClosedBy(ln)
			continue
		}
		if inComment {
			inComment = !strings.Contains(t, htmlCommentEnd)
			continue
		}
		if inTable {
			// A table's body runs on until a line that carries no cell separator,
			// blank or otherwise. Only the header row is decidable on its own (by the
			// delimiter under it); a data row is plain text with pipes in it, so the
			// table has to be tracked as state or every row after the second reads as
			// prose.
			if t != "" && strings.Contains(t, "|") {
				continue
			}
			inTable = false
		}
		if t == "" {
			continue
		}
		if f, ok := OpeningFence(ln); ok {
			fence, inFence = f, true
			continue
		}
		if strings.HasPrefix(t, htmlCommentStart) {
			inComment = !strings.Contains(strings.TrimPrefix(t, htmlCommentStart), htmlCommentEnd)
			continue
		}
		next := ""
		if i+1 < len(lines) {
			next = strings.TrimSpace(lines[i+1])
		}
		if tableStart(t, next) {
			inTable = true
			continue
		}
		if structural(t, next) {
			continue
		}
		return Truncate(t, 200)
	}
	return ""
}

const (
	htmlCommentStart = "<!--"
	htmlCommentEnd   = "-->"
)

// tableStart reports whether a line opens a table, which the caller then follows
// row by row. Three forms open one: a pipe-delimited row, a delimiter row, and a
// pipe-bearing header row recognized by the delimiter on the line below it. next
// is that following line.
//
// The header case is the one a line cannot answer alone, since a table header and
// a setext heading are both plain text underlined by a rule. Both readings make
// the line structure, so the underline settles it either way; treating a
// pipe-bearing setext heading as a table opener at worst skips a few more lines
// of a document that had no prose there anyway.
func tableStart(t, next string) bool {
	if !strings.Contains(t, "|") {
		return false
	}
	return strings.HasPrefix(t, "|") || underline(t) || underline(next)
}

// structural reports whether a trimmed body line is markdown scaffolding rather
// than prose: a heading, a rule or setext underline, or a list marker carrying no
// text of its own. Tables are the caller's business (see tableStart), being the
// one construct that spans lines without a delimiter to close it. A list item that
// does say something is prose and is returned as written, marker included, since
// rewriting the line would misquote the document.
//
// next is the line that follows, so a setext heading (text underlined by a rule)
// is recognized as the heading it is rather than returned as prose.
func structural(t, next string) bool {
	if strings.HasPrefix(t, "#") {
		return true
	}
	if underline(t) {
		// A thematic break or a setext underline.
		return true
	}
	return underline(next) || bareListMarker(t)
}

// underline reports whether a line is a run of rule characters and nothing else:
// a thematic break, a setext heading's underline, or a table's delimiter row,
// with or without the pipes and alignment colons a table adds.
func underline(t string) bool {
	return t != "" && strings.TrimLeft(t, "-=|: ") == "" && strings.ContainsAny(t, "-=")
}

// bareListMarker reports whether a line is a bullet or an ordered-item number
// with nothing after it, the scaffolding of a list whose text is on later lines.
func bareListMarker(t string) bool {
	if t == "*" || t == "+" {
		return true
	}
	digits := 0
	for digits < len(t) && t[digits] >= '0' && t[digits] <= '9' {
		digits++
	}
	if digits == 0 || digits == len(t) {
		return false
	}
	return (t[digits] == '.' || t[digits] == ')') && strings.TrimSpace(t[digits+1:]) == ""
}

// sourcesOf reads the entry's provenance list, preferring the declared
// `sources` and otherwise reconstructing one from the retired `source` and
// `origin` fields: each legacy link becomes a source's resource, and `origin`
// becomes the first source's author, since it credited the entry as a whole and
// a legacy entry cites one artifact. An `origin` with no link at all still
// yields the credit, as a source that names no resource.
func sourcesOf(raw rawFrontmatter) []Source {
	if len(raw.Sources) > 0 {
		out := make([]Source, 0, len(raw.Sources))
		for _, s := range raw.Sources {
			out = append(out, Source{ID: s.ID, Resource: s.Resource, Title: s.Title, Author: s.Author})
		}
		return out
	}
	var out []Source
	for _, link := range raw.Source {
		out = append(out, Source{Resource: link})
	}
	if raw.Origin != "" {
		if len(out) == 0 {
			out = append(out, Source{})
		}
		out[0].Author = raw.Origin
	}
	return out
}

// pick returns the top-level reading of a field when the top level declared it,
// and the nested reading otherwise. Selecting on declaration rather than on the
// parsed value is what keeps a field whole: whatever the top level said about it,
// including nothing at all, is the entry's answer, and the nested mapping is read
// only for fields the top level never mentioned.
func pick[T any](declaredAtTopLevel bool, top, nested T) T {
	if declaredAtTopLevel {
		return top
	}
	return nested
}

// declaredFields returns the field names a frontmatter block declares, which is a
// different question from which fields parsed to something: a key present with an
// empty, partial, or unreadable value is still declared. Only the key set can tell
// an unfinished edit from a field the author left out.
func declaredFields(fm []byte) map[string]bool {
	var probe map[string]yaml.Node
	if err := yaml.Unmarshal(fm, &probe); err != nil {
		return nil
	}
	fields := make(map[string]bool, len(probe))
	for name := range probe {
		fields[name] = true
	}
	return fields
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Truncate shortens s to at most n runes, appending an ellipsis when it cuts.
// It counts runes, never splitting a multi-byte character.
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// dateLayout is a legacy frontmatter form that tolerant readers still accept.
// Managed-bundle lint asks new values to use RFC 3339 instead.
const dateLayout = "2006-01-02"

// timeLayouts are the date/datetime formats accepted in frontmatter.
var timeLayouts = []string{
	time.RFC3339,
	"2006-01-02 15:04:05",
	dateLayout,
}

// ParseTime parses a frontmatter date/datetime in any accepted layout. A layout
// carrying no zone (every one but RFC3339) yields a UTC instant, so callers that
// need calendar-day semantics must not compare its result to a local clock; see
// Stale.
func ParseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// Stale reports whether a stale_after value has been reached as of now. OKF v0.2
// defines canonical stale_after values as instants, so RFC 3339 values compare
// directly against their declared offset. A legacy date-only value remains
// readable and retains its former local-calendar interpretation: no historical
// time of day or offset can be recovered from it.
func Stale(staleAfter string, now time.Time) bool {
	s := strings.TrimSpace(staleAfter)
	if s == "" {
		return false
	}
	if day, err := time.ParseInLocation(dateLayout, s, now.Location()); err == nil {
		return !now.Before(day)
	}
	if t, ok := ParseTime(s); ok {
		return !now.Before(t)
	}
	return false
}

// stringOrSlice accepts a YAML scalar or sequence and yields a string slice.
type stringOrSlice []string

func (s *stringOrSlice) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Value != "" {
			*s = []string{value.Value}
		}
		return nil
	case yaml.SequenceNode:
		var out []string
		for _, n := range value.Content {
			if n.Value != "" {
				out = append(out, n.Value)
			}
		}
		*s = out
		return nil
	default:
		return nil
	}
}
