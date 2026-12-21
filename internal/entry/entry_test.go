package entry

import (
	"testing"
	"time"
)

func TestParseOKFSchema(t *testing.T) {
	src := `---
type: decision
title: Use TLS everywhere
description: All internal traffic must be encrypted.
applies-to:
  - widget
  - widget:net/
resource: https://example.test/spec
sources:
  - id: pr
    resource: https://example.test/issues/9
    title: The proposal
    author: human:someone
generated: { by: agent/model-1, at: 2026-03-01 }
verified: { by: human:reviewer, at: 2026-03-02 }
stale_after: 2026-12-01
---

Body text here.
`
	e := ParseMarkdown([]byte(src))
	if e.Type != "decision" {
		t.Errorf("type = %q, want decision", e.Type)
	}
	if e.Title != "Use TLS everywhere" {
		t.Errorf("title = %q", e.Title)
	}
	if len(e.AppliesTo) != 2 || e.AppliesTo[0] != "widget" || e.AppliesTo[1] != "widget:net/" {
		t.Errorf("applies-to = %v", e.AppliesTo)
	}
	if e.Resource != "https://example.test/spec" {
		t.Errorf("resource = %q", e.Resource)
	}
	want := Source{ID: "pr", Resource: "https://example.test/issues/9", Title: "The proposal", Author: "human:someone"}
	if len(e.Sources) != 1 || e.Sources[0] != want {
		t.Errorf("sources = %+v, want [%+v]", e.Sources, want)
	}
	if e.GeneratedBy != "agent/model-1" {
		t.Errorf("generated.by = %q", e.GeneratedBy)
	}
	if e.Timestamp.IsZero() {
		t.Error("generated.at not parsed")
	}
	if len(e.Verified) != 1 || e.Verified[0].By != "human:reviewer" || e.Verified[0].At != "2026-03-02" {
		t.Errorf("verified = %+v", e.Verified)
	}
	if !e.Reviewed || !e.ReviewedSet {
		t.Error("a human verification should read as reviewed and declared")
	}
	if e.StaleAfter != "2026-12-01" {
		t.Errorf("stale_after = %q", e.StaleAfter)
	}
}

// TestParseVerifiedList covers the format's other `verified` shape: a list of
// events rather than a single mapping.
func TestParseVerifiedList(t *testing.T) {
	src := `---
type: decision
title: A
verified:
  - { by: process:nightly, at: 2026-03-01T02:00:00Z }
  - { by: human:reviewer, at: 2026-03-02 }
---

Body.
`
	e := ParseMarkdown([]byte(src))
	if len(e.Verified) != 2 {
		t.Fatalf("verified = %+v, want 2 events", e.Verified)
	}
	if e.Verified[0].By != "process:nightly" || e.Verified[1].By != "human:reviewer" {
		t.Errorf("verified actors = %+v, want declaration order preserved", e.Verified)
	}
	if !e.Reviewed {
		t.Error("a list containing a human verification should read as reviewed")
	}
}

// TestProcessVerificationIsNotReview separates the format's trust tiers: an
// automated confirmation is provenance, not the human review daim's curation
// factor means. It still counts as a declaration, so the source default does
// not silently promote the entry to reviewed.
func TestProcessVerificationIsNotReview(t *testing.T) {
	e := ParseMarkdown([]byte("---\ntype: decision\ntitle: A\nverified: { by: process:nightly, at: 2026-03-01 }\n---\n\nBody.\n"))
	if e.Reviewed {
		t.Error("a process-only verification must not read as reviewed")
	}
	if !e.ReviewedSet {
		t.Error("a declared verification is a declaration; the source default must not apply")
	}
}

// TestLegacyProvenanceFieldsStillRead pins the tolerant-content rule for the
// retired provenance names: a pre-v0.2 entry keeps its provenance, with `origin`
// folded into the credit on the source it qualified.
func TestLegacyProvenanceFieldsStillRead(t *testing.T) {
	src := `---
type: decision
title: A
source: https://example.test/pr/1
origin: someone
valid-until: 2026-12-01
timestamp: 2026-03-01
reviewed: true
---

Body.
`
	e := ParseMarkdown([]byte(src))
	want := Source{Resource: "https://example.test/pr/1", Author: "someone"}
	if len(e.Sources) != 1 || e.Sources[0] != want {
		t.Errorf("sources = %+v, want [%+v]", e.Sources, want)
	}
	if e.StaleAfter != "2026-12-01" {
		t.Errorf("stale_after = %q, want the legacy valid-until", e.StaleAfter)
	}
	if e.Timestamp.IsZero() {
		t.Error("legacy timestamp should still set the content time")
	}
	if !e.Reviewed || !e.ReviewedSet {
		t.Error("legacy reviewed should still declare curation")
	}
}

// TestLegacySourceListStillRead covers the other shape the pre-v0.2 format
// allowed for `source`: a list of links, one per artifact.
func TestLegacySourceListStillRead(t *testing.T) {
	src := `---
type: decision
title: A
source:
  - https://example.test/pr/1
  - https://example.test/pr/2
---

Body.
`
	e := ParseMarkdown([]byte(src))
	if len(e.Sources) != 2 || e.Sources[0].Resource != "https://example.test/pr/1" || e.Sources[1].Resource != "https://example.test/pr/2" {
		t.Errorf("sources = %+v, want both legacy links", e.Sources)
	}
}

// TestNewFieldsWinOverLegacy is the read-both-prefer-new half of the tolerant
// -content rule: an entry mid-migration that carries both names must be read by
// the current one.
func TestNewFieldsWinOverLegacy(t *testing.T) {
	src := `---
type: decision
title: A
resource: https://example.test/spec
sources:
  - resource: https://example.test/new
source: https://example.test/old
generated: { by: agent/model-1, at: 2026-05-01 }
timestamp: 2026-03-01
stale_after: 2026-12-01
valid-until: 2026-06-01
verified: { by: human:reviewer, at: 2026-05-02 }
reviewed: false
---

Body.
`
	e := ParseMarkdown([]byte(src))
	if len(e.Sources) != 1 || e.Sources[0].Resource != "https://example.test/new" {
		t.Errorf("sources = %+v, want only the declared sources list", e.Sources)
	}
	if got := e.Timestamp.Format("2006-01-02"); got != "2026-05-01" {
		t.Errorf("content time = %s, want generated.at", got)
	}
	if e.StaleAfter != "2026-12-01" {
		t.Errorf("stale_after = %q, want the new field", e.StaleAfter)
	}
	if !e.Reviewed {
		t.Error("a human verification should outrank a legacy reviewed: false")
	}
}

// TestOriginWithoutSourceKeepsCredit covers a legacy entry that credits someone
// else's work but names no artifact: the credit is the whole provenance, so it
// must not be dropped for want of a resource to attach it to.
func TestOriginWithoutSourceKeepsCredit(t *testing.T) {
	e := ParseMarkdown([]byte("---\ntype: decision\ntitle: A\norigin: someone\n---\n\nBody.\n"))
	if len(e.Sources) != 1 || e.Sources[0].Author != "someone" || e.Sources[0].Resource != "" {
		t.Errorf("sources = %+v, want a single author-only source", e.Sources)
	}
}

// TestStaleIsACalendarDay pins the format's on-or-after rule against the host's
// clock offset: a date-only stale_after must flip at local midnight, not at
// midnight UTC, which would fire hours early west of UTC and hours late east of
// it. Both zones are exercised at the two instants that straddle the boundary.
func TestStaleIsACalendarDay(t *testing.T) {
	east := time.FixedZone("east", 2*60*60)
	west := time.FixedZone("west", -5*60*60)
	for _, tc := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{"east, hour after local midnight on the named day", time.Date(2026, 12, 1, 1, 0, 0, 0, east), true},
		{"east, hour before local midnight on the named day", time.Date(2026, 11, 30, 23, 0, 0, 0, east), false},
		{"west, hour after local midnight on the named day", time.Date(2026, 12, 1, 1, 0, 0, 0, west), true},
		{"west, hour before local midnight on the named day", time.Date(2026, 11, 30, 23, 0, 0, 0, west), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Stale("2026-12-01", tc.now); got != tc.want {
				t.Errorf("Stale(2026-12-01, %s) = %v, want %v", tc.now.Format(time.RFC3339), got, tc.want)
			}
		})
	}
}

// TestStaleIncludesTheBoundary covers the on-or-after edge for both value shapes
// and the cases with nothing to compare.
func TestStaleIncludesTheBoundary(t *testing.T) {
	utc := time.UTC
	if !Stale("2026-12-01", time.Date(2026, 12, 1, 0, 0, 0, 0, utc)) {
		t.Error("the first instant of the named day is already stale")
	}
	instant := time.Date(2026, 12, 1, 12, 0, 0, 0, utc)
	if !Stale("2026-12-01T12:00:00Z", instant) {
		t.Error("a datetime value is stale at the instant it names")
	}
	if Stale("2026-12-01T12:00:01Z", instant) {
		t.Error("a datetime value one second ahead is not yet stale")
	}
	if Stale("", instant) {
		t.Error("no stale_after means never stale")
	}
	if Stale("not a date", instant) {
		t.Error("an unparseable value must not be read as stale")
	}
}

func TestParsePromotionDisposition(t *testing.T) {
	e := ParseMarkdown([]byte("---\ntype: decision\ntitle: A\npromotion: hold\n---\n\nBody.\n"))
	if e.Promotion != "hold" {
		t.Errorf("promotion = %q, want hold", e.Promotion)
	}
	// Absent means eligible, which is the empty value, not a default token.
	plain := ParseMarkdown([]byte("---\ntype: decision\ntitle: A\n---\n\nBody.\n"))
	if plain.Promotion != "" {
		t.Errorf("absent promotion = %q, want empty (eligible)", plain.Promotion)
	}
}

func TestIsValidPromotion(t *testing.T) {
	for _, v := range ValidPromotions {
		if !IsValidPromotion(v) {
			t.Errorf("IsValidPromotion(%q) = false, want true", v)
		}
	}
	// The empty string is not a disposition: eligibility is the absence of the
	// field, so treating "" as valid would let a blank declaration pass as
	// eligible. Whether the field was declared is a separate question the raw
	// key set answers.
	for _, v := range []string{"", "never ", "Hold", "needs_record", "yes"} {
		if IsValidPromotion(v) {
			t.Errorf("IsValidPromotion(%q) = true, want false", v)
		}
	}
}

func TestParseLegacyRuntimeSchema(t *testing.T) {
	// The existing Claude Code runtime-memory schema: top-level name and a
	// nested metadata.type. Original type value must be preserved, not remapped.
	src := `---
name: model-choice
description: "Model preferences."
metadata:
  node_type: memory
  type: user
---

Prose.
`
	e := ParseMarkdown([]byte(src))
	if e.Title != "model-choice" {
		t.Errorf("title fell back wrong: %q", e.Title)
	}
	if e.Type != "user" {
		t.Errorf("type = %q, want preserved 'user'", e.Type)
	}
	if !e.IsPref() {
		t.Error("user type should be a pref kind")
	}
}

// The runtime-memory schema nests more than `type`. Every known field is read
// from `metadata:` when it is absent at top level, so a nested promotion
// disposition or lifecycle id is data daim can validate and follow rather than
// data it cannot see.
func TestParseReadsKnownFieldsNestedUnderMetadata(t *testing.T) {
	src := `---
name: staged-note
metadata:
  type: gotcha
  description: "Nested description."
  applies-to:
    - acme/widget
    - acme/gadget
  resource: https://example.test/spec
  promotion: hold
  superseded-by: personal:x/y.md
  supersedes: personal:old.md
  stale_after: "2030-01-01"
  generated:
    by: claude-code
    at: "2026-07-30"
  verified:
    by: human:someone
    at: "2026-07-30"
  sources:
    - resource: https://example.test/pr/1
      author: human:someone
---

Prose.
`
	e := ParseMarkdown([]byte(src))
	if e.Type != "gotcha" {
		t.Errorf("type = %q, want gotcha", e.Type)
	}
	if e.Description != "Nested description." {
		t.Errorf("description = %q", e.Description)
	}
	if len(e.AppliesTo) != 2 || e.AppliesTo[0] != "acme/widget" {
		t.Errorf("applies-to = %v, want both nested values", e.AppliesTo)
	}
	if e.Resource != "https://example.test/spec" {
		t.Errorf("resource = %q", e.Resource)
	}
	if e.Promotion != "hold" {
		t.Errorf("promotion = %q, want hold", e.Promotion)
	}
	if e.SupersededBy != "personal:x/y.md" {
		t.Errorf("superseded-by = %q", e.SupersededBy)
	}
	if len(e.Supersedes) != 1 || e.Supersedes[0] != "personal:old.md" {
		t.Errorf("supersedes = %v", e.Supersedes)
	}
	if e.StaleAfter != "2030-01-01" {
		t.Errorf("stale_after = %q", e.StaleAfter)
	}
	if e.GeneratedBy != "claude-code" {
		t.Errorf("generated.by = %q", e.GeneratedBy)
	}
	if e.Timestamp.Format("2006-01-02") != "2026-07-30" {
		t.Errorf("generated.at = %v", e.Timestamp)
	}
	// The single-mapping `verified` shape is accepted nested exactly as it is at
	// top level, because both levels decode through the same field types.
	if len(e.Verified) != 1 || e.Verified[0].By != "human:someone" {
		t.Errorf("verified = %+v", e.Verified)
	}
	if !e.Reviewed || !e.ReviewedSet {
		t.Error("a nested human verification should make the entry reviewed")
	}
	if len(e.Sources) != 1 || e.Sources[0].Resource != "https://example.test/pr/1" {
		t.Errorf("sources = %+v", e.Sources)
	}
	// Both ends of the supersede link are now visible to id resolution.
	if len(e.LifecycleRefs()) != 2 {
		t.Errorf("lifecycle refs = %+v, want both ends", e.LifecycleRefs())
	}
}

// Top level wins wherever both levels declare a field; `daim lint` reports the
// conflict separately.
func TestTopLevelWinsOverNestedMetadata(t *testing.T) {
	src := `---
type: decision
title: Top title
description: "Top description."
applies-to: acme/top
promotion: never
metadata:
  type: gotcha
  title: Nested title
  description: "Nested description."
  applies-to: acme/nested
  promotion: hold
---

Prose.
`
	e := ParseMarkdown([]byte(src))
	if e.Type != "decision" || e.Title != "Top title" || e.Description != "Top description." {
		t.Errorf("top-level scalars should win, got %+v", e)
	}
	if len(e.AppliesTo) != 1 || e.AppliesTo[0] != "acme/top" {
		t.Errorf("applies-to = %v, want the top-level list only", e.AppliesTo)
	}
	if e.Promotion != "never" {
		t.Errorf("promotion = %q, want never", e.Promotion)
	}
}

// A legacy name nested under metadata reads through the same fallback as the
// current one it replaced.
func TestParseReadsLegacyNamesNestedUnderMetadata(t *testing.T) {
	src := `---
name: legacy-note
metadata:
  type: pointer
  timestamp: "2026-07-01"
  valid-until: "2031-02-03"
  source: https://example.test/old
  origin: human:someone
  reviewed: true
---

Prose.
`
	e := ParseMarkdown([]byte(src))
	if e.Timestamp.Format("2006-01-02") != "2026-07-01" {
		t.Errorf("nested timestamp = %v", e.Timestamp)
	}
	if e.StaleAfter != "2031-02-03" {
		t.Errorf("nested valid-until = %q", e.StaleAfter)
	}
	if len(e.Sources) != 1 || e.Sources[0].Resource != "https://example.test/old" || e.Sources[0].Author != "human:someone" {
		t.Errorf("nested legacy provenance = %+v", e.Sources)
	}
	if !e.Reviewed || !e.ReviewedSet {
		t.Error("nested reviewed should be honored")
	}
}

// A `metadata:` that is not a mapping must not cost the entry its top-level
// fields: the tolerant parser degrades to what it can read.
func TestNonMappingMetadataIsIgnored(t *testing.T) {
	for _, meta := range []string{"metadata: just a string", "metadata:\n  - a\n  - b", "metadata:"} {
		e := ParseMarkdown([]byte("---\ntype: decision\ntitle: Kept\n" + meta + "\n---\n\nProse.\n"))
		if e.Type != "decision" || e.Title != "Kept" {
			t.Errorf("%q dropped top-level fields: %+v", meta, e)
		}
	}
}

func TestParseNoFrontmatter(t *testing.T) {
	e := ParseMarkdown([]byte("# Heading\n\nFirst prose line.\nSecond.\n"))
	if e.Description != "First prose line." {
		t.Errorf("description = %q", e.Description)
	}
	if e.Type != "" {
		t.Errorf("type should be empty, got %q", e.Type)
	}
}

func TestDescriptionFallsBackToBody(t *testing.T) {
	src := "---\ntype: gotcha\n---\n\n## Note\n\nThe actual gotcha text.\n"
	e := ParseMarkdown([]byte(src))
	if e.Description != "The actual gotcha text." {
		t.Errorf("description = %q", e.Description)
	}
}

// Which level wins turns on declaration, not on the value parsing to something. A
// bare key is still a declaration: it is an unfinished edit for lint to report, and
// reading the nested value instead would both hide the defect and contradict
// top-level precedence.
func TestDeclaredButEmptyTopLevelFieldStillWins(t *testing.T) {
	src := `---
type: gotcha
title: T
promotion:
superseded-by:
description:
metadata:
  promotion: never
  superseded-by: personal:x/y.md
  description: "Nested description."
---

Body prose.
`
	e := ParseMarkdown([]byte(src))
	if e.Promotion != "" {
		t.Errorf("promotion = %q, want the empty top-level declaration to stand", e.Promotion)
	}
	if e.SupersededBy != "" {
		t.Errorf("superseded-by = %q, want the empty top-level declaration to stand", e.SupersededBy)
	}
	// The body-prose fallback still applies, since that is a separate mechanism from
	// the nested lookup.
	if e.Description != "Body prose." {
		t.Errorf("description = %q, want the body fallback rather than the nested value", e.Description)
	}
}

// A field is taken whole from one level. A top-level mapping missing a key does not
// borrow that key from the nested mapping, which would compose a value neither level
// declared.
func TestPartialTopLevelMappingDoesNotBorrowFromNested(t *testing.T) {
	src := `---
type: gotcha
title: T
generated:
  at: "2026-07-30"
metadata:
  generated:
    by: claude-code
    at: "2020-01-01"
---

body
`
	e := ParseMarkdown([]byte(src))
	if e.GeneratedBy != "" {
		t.Errorf("generated.by = %q; top level declared generated, so nested must not supply by", e.GeneratedBy)
	}
	if e.Timestamp.Format("2006-01-02") != "2026-07-30" {
		t.Errorf("generated.at = %v, want the top-level value", e.Timestamp)
	}
}

// A legacy top-level name governs the field it replaced, so declaring `timestamp`
// blocks the nested `generated` from supplying a date.
func TestLegacyTopLevelNameOwnsTheFieldItReplaced(t *testing.T) {
	e := ParseMarkdown([]byte("---\ntype: gotcha\ntitle: T\ntimestamp: \"2026-07-01\"\nmetadata:\n  generated:\n    at: \"2020-01-01\"\n---\n\nbody\n"))
	if e.Timestamp.Format("2006-01-02") != "2026-07-01" {
		t.Errorf("timestamp = %v, want the top-level legacy value", e.Timestamp)
	}
}

// An absent field still falls back, which is the whole point of the nested read.
func TestAbsentTopLevelFieldFallsBackToNested(t *testing.T) {
	e := ParseMarkdown([]byte("---\nname: n\nmetadata:\n  type: gotcha\n  promotion: hold\n---\n\nbody\n"))
	if e.Type != "gotcha" || e.Promotion != "hold" {
		t.Errorf("absent top-level fields should read from metadata, got type=%q promotion=%q", e.Type, e.Promotion)
	}
}

// A fence closes only on a run of the same character at least as long as its
// opener. That is what lets one document's markdown be quoted inside another, which
// every consumer that skips fenced code depends on: closing the outer fence at an
// inner one exposes the example as live markdown.
func TestFenceOpenAndCloseRules(t *testing.T) {
	backtick, ok := OpeningFence("````markdown")
	if !ok || backtick.char != '`' || backtick.length != 4 {
		t.Fatalf("OpeningFence(````markdown) = %+v, %v", backtick, ok)
	}
	for _, line := range []string{"```", "~~~~", "``` trailing text", "``"} {
		if backtick.ClosedBy(line) {
			t.Errorf("a four-backtick fence must not be closed by %q", line)
		}
	}
	for _, line := range []string{"````", "`````", "   ````  "} {
		if !backtick.ClosedBy(line) {
			t.Errorf("a four-backtick fence should be closed by %q", line)
		}
	}
	// A backtick info string is not an opener, so inline code alone on a line does
	// not start a block.
	if _, ok := OpeningFence("```a```"); ok {
		t.Error("a backtick info string must not open a fence")
	}
	// Under three characters is not a fence, and four spaces of indent is an
	// indented code block rather than a fence delimiter.
	for _, line := range []string{"``", "~~", "    ```"} {
		if _, ok := OpeningFence(line); ok {
			t.Errorf("OpeningFence(%q) should not open a fence", line)
		}
	}
	// Tilde fences take any info string, and the two characters never close each
	// other.
	tilde, ok := OpeningFence("~~~ruby")
	if !ok || tilde.char != '~' {
		t.Fatalf("OpeningFence(~~~ruby) = %+v, %v", tilde, ok)
	}
	if tilde.ClosedBy("```") {
		t.Error("a tilde fence must not be closed by backticks")
	}
	if !tilde.ClosedBy("~~~") {
		t.Error("a tilde fence should be closed by an equal tilde run")
	}
}

// A description is a summary, so it is derived from prose. A chunk that opens
// with a table, a diagram, or a catalog marker has said nothing about itself on
// those lines, and the search continues past them.
func TestFirstProseSkipsStructure(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "table header",
			body: "| PR | What |\n| --- | --- |\n| #1 | wiring |\n\nThe table lists the merged work.\n",
			want: "The table lists the merged work.",
		},
		{
			name: "table without leading pipes",
			body: "PR | What\n--- | ---\n\nProse after the table.\n",
			want: "Prose after the table.",
		},
		{
			// A data row is plain text with pipes in it, so only the table's own
			// state tells it from prose.
			name: "table body rows without leading pipes",
			body: "Name | Value\n--- | ---\na | 1\nb | 2\n\nProse below the table.\n",
			want: "Prose below the table.",
		},
		{
			name: "table body ends at a line with no cell separator",
			body: "| Name | Value |\n| --- | --- |\n| a | 1 |\nProse straight after the table.\n",
			want: "Prose straight after the table.",
		},
		{
			// Two tables under headings, the shape a plan comment takes.
			name: "second table after prose-free heading",
			body: "## PRs\n| PR | What |\n| --- | --- |\n| 1 | wiring |\n\n## Accounts\nAccount | State\n--- | ---\nsandbox | done\nprod | pending\n\nThe sweep runs last.\n",
			want: "The sweep runs last.",
		},
		{
			name: "fenced code",
			body: "```sh\ndaim query tags\n```\n\nRun it before committing.\n",
			want: "Run it before committing.",
		},
		{
			name: "mermaid diagram",
			body: "```mermaid\nflowchart LR\n  A --> B\n```\n\nThe flow ends at B.\n",
			want: "The flow ends at B.",
		},
		{
			name: "quoted markdown in a longer fence",
			body: "````markdown\n```\nnot prose\n```\n````\n\nThe real summary.\n",
			want: "The real summary.",
		},
		{
			name: "html comment",
			body: "<!-- daim:catalog:start -->\n\nThe catalog covers three bundles.\n",
			want: "The catalog covers three bundles.",
		},
		{
			name: "multi-line html comment",
			body: "<!--\nnot prose\n-->\nAfter the marker.\n",
			want: "After the marker.",
		},
		{
			name: "bare list scaffolding",
			body: "-\n*\n1.\n\nThe list finally says something.\n",
			want: "The list finally says something.",
		},
		{
			name: "thematic break",
			body: "---\n\nBelow the rule.\n",
			want: "Below the rule.",
		},
		{
			name: "a list item that says something is prose",
			body: "- The first bullet carries the point.\n",
			want: "- The first bullet carries the point.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FirstProse(c.body); got != c.want {
				t.Errorf("FirstProse = %q, want %q", got, c.want)
			}
		})
	}
}

// A body that is nothing but structure has no description to give. Showing its
// first line anyway is what put a table header where a summary belongs, so the
// fallback yields nothing and the caller omits the line.
func TestFirstProseEmptyWhenBodyIsAllStructure(t *testing.T) {
	for _, body := range []string{
		"## Heading\n\n| PR | What |\n| --- | --- |\n| #1 | wiring |\n",
		"## Heading\n\nPR | What\n--- | ---\n1 | wiring\n2 | audit\n",
		"```mermaid\nflowchart LR\n  A --> B\n```\n",
		"<!-- daim:catalog:start -->\n<!-- daim:catalog:end -->\n",
		"",
	} {
		if got := FirstProse(body); got != "" {
			t.Errorf("FirstProse(%q) = %q, want no description", body, got)
		}
	}
}

// An unterminated fence runs to the end of the body: its content is not prose
// however the document ends.
func TestFirstProseUnterminatedFenceSwallowsTheRest(t *testing.T) {
	if got := FirstProse("```\nstill code\nstill code\n"); got != "" {
		t.Errorf("FirstProse = %q, want no description", got)
	}
}

// The description fallback is the same code for plan chunks and for
// frontmatter-less files, so a table-first file gets no noise description either.
func TestParseNoFrontmatterSkipsStructure(t *testing.T) {
	e := ParseMarkdown([]byte("# Heading\n\n| a | b |\n| - | - |\n\nThe point of the file.\n"))
	if e.Description != "The point of the file." {
		t.Errorf("description = %q", e.Description)
	}
}
