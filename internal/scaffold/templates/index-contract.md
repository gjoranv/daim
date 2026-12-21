---
okf_version: "0.2"
---

# {{.Name}}

Curated durable knowledge, kept as plain markdown in git: one concept per file,
retrieved with the `daim` CLI and browsable directly through the per-directory
`index.md` files.

This bundle is **contract-bearing**: it holds the
[routing taxonomy](routing-taxonomy.md) and the format spec below, which the
whole deployment follows. The taxonomy's
[Where the contract lives](routing-taxonomy.md#where-the-contract-lives) rules
govern this copy.

Both are seeds, not managed dependencies. Edit them into your own deployment's
contract; `daim` never rewrites them. The one exception is this file's catalog
sections, which `daim catalog` owns as the [`index.md` rule](#format)
describes, so write framing prose under a heading of its own rather than inside
them.

## Entries

| Entry | Type | Summary |
|---|---|---|
| [Routing taxonomy for captured knowledge](routing-taxonomy.md) | process | The one rule set deciding which store each kind of knowledge belongs in. |

## Format

Entries follow [OKF](https://github.com/GoogleCloudPlatform/open-knowledge-format/blob/main/SPEC.md)
v0.2 conventions, with a semantic layer on top.

- **One concept per file.** The file path is the identifier. Keep each entry
  focused on a single decision, gotcha, behavior, and so on.
- **`index.md` per directory** for progressive disclosure (this file, plus one
  per subdirectory). `daim` never indexes `index.md` or `log.md`. Where a
  deployment enables generated catalogs, `daim catalog` owns up to two sections
  of each: `## Subdirectories`, which lists the child directories that hold
  entries at any depth, each described by the first paragraph under its own `index.md`'s
  H1, and `## Entries`, which lists the directory's own entries. This file also
  declares the bundle's `okf_version`. That block is the one frontmatter block
  the format allows in a structural file, and it holds only `okf_version`. Each
  bundle declares its own version, and entries never carry one.
- **`log.md`** records bundle-level change history (see [log.md](log.md)).
- **Plain markdown links only**, bundle-relative where possible; never
  wikilinks, so the bundle stays viewer-agnostic. Keep each inline link's
  `[label](target)` on one line: a link split across lines does not render in
  every viewer the bundle is read in.
- **Link what a reader needs.** Link another entry when it provides a
  prerequisite, exception, contrast, or companion procedure needed to
  understand or safely apply this entry. Relatedness alone does not require a
  link. Add a reciprocal link only when it also helps readers of the other
  entry. A link may say why the target matters here, but must not restate
  knowledge the target owns; the target stays the one place that knowledge
  is maintained.
- **Figures that drift.** Leave out a figure that describes moving state, the
  current count or size of something, when no reader would act on it; an
  entry should not go stale because the number moved. A figure that marks a
  boundary a reader acts on, the version where behavior changed or the limit
  to stay under, is the knowledge: keep it, verify it at write time, and
  expect to heal it.
- **What the code already says.** Leave out a statement a reader can get at a
  glance from the code the entry describes, such as a signature, a field list,
  or a default, when it changes nothing the reader does. Keep what the code
  does not tell, including how to find it: why it is so, what breaks, a
  non-obvious interaction, the history behind it, or the name or place a
  reader needs to locate the code. A short restatement may stay when the
  claim beside it needs it.

### Frontmatter

YAML frontmatter opens each entry. `type` is the only field OKF requires; the
rest are the semantic layer. Fields left off are simply absent. `title` and
`description` are plain text, not markdown: query hits and catalogs show them
as written.

| Field | When | Meaning |
|---|---|---|
| `type` | always | One of the `entry_types` in the destination bundle's own `daim.yaml`; the defaults are listed below. |
| `title` | recommended | Short human-readable title (falls back to the filename). |
| `description` | recommended | One-line summary, shown in compact query hits. |
| `applies-to` | repo-scoped entries | Owner-qualified repos the entry describes (`owner/repo`), optionally `owner/repo:path` refs, as the taxonomy's aboutness rule uses them. |
| `resource` | `pointer` entries | The external source of truth the pointer defers to (a fully qualified link). What the entry is *about*, not where it came from, so it is a field of its own; how the pointer was discovered goes in `sources` or the body. |
| `sources` | derived entries | Provenance list: the artifacts the knowledge derives from (PR, commit, doc, plan issue). Each item names a `resource`, plus a `title` where the link alone does not say what it is, and an `author` when the knowledge derives from someone else's work. Every `resource` links a durable artifact, and the list stays derivation-only; the two rules below say what that means. A normative or process entry that is itself the norm may be self-sourced and carry none, its git history being the provenance; a process entry derived from real evidence carries its sources like any derived entry. |
| `generated` | always | `{ by, at }`: who composed the entry's text, and when its content last meaningfully changed. `by` answers "who wrote this text"; review is never recorded here. |
| `verified` | when recording verification or provenance | One or more `{ by, at }` events; see below. |
| `promotion` | on disposition | Promotion disposition: `never` (out of promotion scope, operator-set), `hold` (operator's no at review time, reason in-body), or `needs-record` (evidence not yet readable by the wider audience). Absent means eligible. |
| `supersedes` / `superseded-by` | on supersede | Ids linking an entry to the one it replaces, or that replaces it. |
| `stale_after` | known expiry | RFC 3339 instant at or after which the knowledge is stale but still retrievable. |

### Actors

An actor identifies the person, agent, tool, or automated process responsible
for a recorded action. Actor identifiers appear in three fields:

| Field | What the actor identifies |
|---|---|
| `generated.by` | Who composed the entry's current content. |
| `verified.by` | Who verified the entry, or which automated process recorded provenance. |
| `sources[].author` | Whose work a source represents, when attribution is useful. |

Actor identifiers use one of these forms:

- `human:<id>` for a person, such as `human:you`;
- `<producer>/<version>` for an agent or tool, such as
  `claude-code/sonnet-4-6`;
- `process:<id>` for automation, such as `process:migration`.

Use the agent or tool's actual version when it is known. `unknown` is reserved
for historical metadata whose original version cannot be recovered.

A person's `human:<id>` is their GitHub username, so that every event by the
same person names the same actor.

### Verification

`verified` distinguishes human factual verification from automated provenance.
A `human:` event records a factual check, not authorship or publication
approval. For an evidence-backed entry, the verifier checks the content against
its evidence. For a self-sourced normative or process entry, the verifier
confirms that it accurately states the intended rule or decision.

A `process:` event records that automation, such as a migration, handled the
entry; it does not make the entry reviewed.

`verified` holds every event recorded for the entry: one event may be the
mapping itself, and several form a list, including repeat checks by the same
person. A new event never replaces an earlier one:

```yaml
verified:
  - by: human:you
    at: 2026-08-27T09:00:00Z
  - by: human:reviewer
    at: 2026-08-28T10:00:00Z
```

### Sources and resources

**`sources` is derivation, not subject.** It holds the artifacts the knowledge
*derives from*: the plan or issue where it arose, the PR or doc that produced
it. The code or system an entry describes is its subject, and those links
belong in the body beside the claim they support, with `applies-to` carrying
aboutness. One source is preferred; list several only where the knowledge
genuinely derives from several artifacts. A source whose `title` explains code
behavior is body content in the wrong field. Where per-claim citation is
wanted, the mechanism is OKF footnotes keyed to `sources[].id`, never further
source items.

At most one pinned code anchor may accompany the derivation sources, titled only
to identify what was verified ("X as verified at capture time"). It is the
receipt of the verify-at-write-time rule, recording the code state the claims
were checked against; it neither stands in for a missing derivation source nor
cites individual claims.

**Provenance outlives the entry.** Every `sources[].resource` links a durable
artifact: a commit, a PR, an issue, a doc. Evidence that lives on an ephemeral
surface, a CI run, a dashboard state, a ticket that may be purged, is stated in
the body, citing the durable context that produced it rather than the expiring
URL. Where the only decisive evidence is transient, or exists only in the
session that produced it, the source is a durable artifact, such as an issue or
a record, that holds the conclusion; the short-lived URL may appear as body
context, never as the evidence trail.

### Entry types

The types `daim init` seeds by default:

| Type | For |
|---|---|
| `decision` | An architectural or design decision and its rationale. |
| `gotcha` | A surprising behavior or trap that cost time. |
| `module-behavior` | How a specific module or component actually behaves. |
| `failed-approach` | Something tried that did not work, and why. |
| `pointer` | Defers to an external source of truth (repo doc, spec); carries why it matters and when to consult it. |
| `process` | How a recurring task or workflow is done. |
| `reference` | A durable factual reference (config fields, endpoints, mappings). |

Each bundle's own root `daim.yaml` is authoritative: its complete `entry_types`
list is that bundle's vocabulary, which may differ from these defaults and from
other bundles' lists, so an entry takes its type from the destination bundle's
list. This bundle's list is in [`daim.yaml`](daim.yaml). `daim lint` reports an
entry whose type is outside its bundle's vocabulary.

### Entry skeleton

Copy this shape for a new entry. Frontmatter carries the title; the body opens
straight into the knowledge with no H1, and links are plain markdown. Every
angle-bracketed value is a placeholder to replace, `generated` included: it
records who wrote the entry you are writing and when, so copying someone else's
values forward would attribute your text to them.

```markdown
---
type: gotcha
title: Short title scoped to the knowledge
description: One-line summary shown in compact query hits.
applies-to: [owner/repo]
sources:
  - resource: https://github.com/owner/repo/pull/123
generated:
  by: <actor, in the convention above>
  at: <YYYY-MM-DDTHH:MM:SSZ or explicit UTC offset>
---

State the knowledge directly. No H1 heading (the title lives in frontmatter);
`##` subheadings are fine for longer entries. Use plain markdown links,
bundle-relative where possible ([the taxonomy](routing-taxonomy.md)), never
wikilinks, so the bundle stays viewer-agnostic.
```

### Correcting an entry

How you correct an entry follows its identity and retrieval value, not only why
its old wording is wrong. Update an entry in place when it remains the same
durable question and should carry today's answer, whether the old claim was
false or has gone stale; bump `generated.at`. Supersede when the older entry is
a distinct historical state, decision, or guidance that should stay retrievable
in its own right, and a new entry replaces it (`supersedes` on the new,
`superseded-by` on the old; across an audience boundary only `superseded-by`,
as the taxonomy's
[Provenance and sharing scope](routing-taxonomy.md#provenance-and-sharing-scope)
sets out). Where expiry is known and nothing replaces the
entry, `stale_after` marks it. A claim that was never true is corrected in
place when the entry still represents the same useful durable question, and
deleted or re-routed when it does not; it is never superseded, since the link
would invent a validity period that never existed. Git history preserves prior
wording in every case.

Timestamps follow the change. A meaningful content change updates
`generated.at`; an editorial, title, cross-link-only, catalog, or metadata-only
change updates neither `generated.at` nor any `verified.at`. A human `verified`
event vouches for the content as it was at that instant, so an entry that
carries one must keep its newest human `verified.at` at or after `generated.at`:
a meaningful change to a verified entry needs a fresh human verification before
it lints clean. `process:` events are provenance, not review, and do not
satisfy this.

### Norms that fire at a moment

When a `process` entry's guidance has to be applied at a specific moment in a
workflow (at capture, at plan close), put the actionable norm in the skill that
owns that moment and keep the entry for the rationale and evidence. State the
division explicitly in the entry, so a reader knows the entry explains *why* and
*whether*, while the skill enforces *when* and *how*. This keeps the norm where
it fires without losing its justification.

### Publishing to a common bundle

These rules hold for every entry that reaches a common bundle, by promotion or
by direct capture; the taxonomy decides which entries may take either route.

- **Through a pull request only.** A change reaches the common bundle's default
  branch through a pull request, never a direct push.
- **Independently audited.** An audit independent of the writer has reviewed the
  content of every entry being published, and every finding or gap it raised is
  resolved, or explicitly settled by the responsible operator. Catalog rows, a
  new directory's description, `log.md` milestone lines, and `verified`
  metadata are bookkeeping and need no audit.
- **Checked against its evidence.** The responsible operator has checked each
  entry against its listed `sources` or `resource`, or, for a self-sourced
  normative or process entry, confirmed that it accurately states the intended
  rule or decision. A human `verified` event, `{ by: human:<operator-id>, at:
  <RFC 3339 datetime with an explicit offset> }`, records that check and covers
  the text being published. Only checked entries are published.
- **Checked again after substantive review changes.** If review changes an
  entry's factual content, listed evidence, `resource`, or the stated rule or
  decision of a self-sourced entry, the responsible operator checks the final
  version before merge and refreshes their event. Editorial, catalog, and
  metadata-only changes need no new check.
- **Events are retained.** An independent reviewer's event goes beside the
  operator's, as [Verification](#verification) describes.
- **Verified heals.** A content-changing heal of an already verified entry
  carries the operator's fresh event in the same change, because the freshness
  rule under [Correcting an entry](#correcting-an-entry) rejects it otherwise;
  an audit fix that changes its claims needs another fresh event.
- **Approval is not verification.** Approval or merge alone adds no event.

Extend this spec as your conventions grow. Edits to it are format decisions and
enter the bundle like its entries, through a pull request after an independent
audit. As a structural file, the spec carries no `verified` event.
