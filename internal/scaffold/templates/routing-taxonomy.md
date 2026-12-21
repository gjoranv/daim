---
type: process
title: Routing taxonomy for captured knowledge
description: The one rule set deciding which store each kind of knowledge belongs in.
generated:
  by: {{.Generator}}
  at: {{.Date}}
---

Every kind of knowledge has exactly one home. Every capture point (session
triage, plan close, handover) references this rule set, so no one re-derives
"where does this belong?" per capture.

This entry is a seed, like the format spec: it states the defaults `daim init`
ships with, for you to edit into your own deployment's rule set.

Rows classify knowledge by scope and audience to decide *where it lives*. They
are not the entry `type` field (such as `decision`, `gotcha`, and `pointer`,
the defaults the [format spec](index.md#entry-types) lists), which classifies
*what an entry is*. The two axes are independent: any type can occur in any home.

## Layers

Memory is layered by audience, and a layer with no audience is absent. A
**personal bundle** holds one person's curated knowledge, and a **common
bundle** holds a team's.
[Curation gates by layer](#curation-gates-by-layer) sets each layer's gate.

Finished work distills into **team records**: frozen markdown records of what
was done and decided, kept wherever the team keeps its plans and records.
Records are evidence, not entries: the body is frozen once written, and a later
update is appended as a dated pointer to what superseded it, never edited in.

## Where the contract lives

- **One copy.** Exactly one bundle per deployment carries the contract, meaning
  this rule set and the format spec. That bundle is the **contract-bearing**
  one; no other bundle keeps a copy of either file.
- **Candidates.** The contract lives in one of the deployment's own capture
  destinations, the bundles entries route into. A bundle someone else maintains,
  or one published outward as an export target, is not a candidate however wide
  its audience.
- **Common readership.** Among the candidates, the contract lives in the bundle
  every member of the deployment reads, which is normally the widest.
- **Narrower copies retire.** When the deployment gains a wider shared capture
  destination, the contract moves there, and the narrower copy retires by moving
  or merging, never by mirroring.

## Routing table

| Knowledge | Home | Curation gate |
|---|---|---|
| Repo-scoped, team-relevant | Bundle entry with `applies-to`; existing repo docs stay read-side only | The format spec's publishing rules |
| Repo-scoped but the repo is public | Bundle entry with `applies-to` naming the public repo; existing internal repo docs stay read-side only | The format spec's publishing rules |
| Cross-repo or process knowledge | Bundle entry | The format spec's publishing rules |
| Personal-scoped (personal repos; personal workflow) | Bundle entry that stays personal | The personal layer's gate below |
| How the agent should behave (preferences, behavioral feedback) | Runtime memory, stays there | None (autonomous) |
| Work narrative (what and why, design, steps, decisions, logs) | Plan issue matching the work's sharing scope; plans elsewhere converge into a team record on close | The plan tooling |
| Conventions for one repo | That repo's `CLAUDE.md` or `AGENTS.md` | Human |

The Home column names the default store; the **Earn an entry, else reconcile**
and **Retrieval value** rules below decide whether a candidate reconciles with
an existing home, earns a new entry, or earns nothing.

## Rules

- **Operator veto.** The table gives each kind's default home. The operator may
  hold any entry at a more private layer than the default; sharing is opt-in,
  never automatic.
- **Direct common capture.** Personal-first remains the default: new captures go
  to the personal bundle, and team-relevant entries reach the common bundle
  through promotion. Use direct capture only when the operator chooses it after
  seeing a team-ready, complete proposal with audience-readable sources and
  links. Routing inference never makes that choice. The entry is published under
  the format spec's
  [publishing rules](index.md#publishing-to-a-common-bundle).
- **Aboutness is metadata, not location.** Declare the code an entry describes
  in `applies-to`; knowledge about a public repo may live in an internal doc or
  a shared bundle and still be found when querying that repo.
- **Repo docs are read-side only.** *Repo docs* means a repo's `docs/`
  directory plus its root-level documentation files (`README` and kin), keyed by
  aboutness, not necessarily the working repo's. They count as existing homes;
  entries point or cross-reference to them; capture never writes them. Links run
  one way, out of the bundle: never edit an external store to point back.
  `CLAUDE.md` and `AGENTS.md` are not stores, as
  [Artifact boundaries](#artifact-boundaries-what-does-not-enter-the-bundle) says, but
  knowledge content in one counts as an existing home like any repo doc:
  read-side only, cross-reference, never mirror.
- **Pointer entries.** A repo-docs entry earns a bundle pointer entry
  (`type: pointer`) only when it adds agent-facing context (why it matters, when
  to consult); the federated index makes repo docs findable either way.
- **Earn an entry, else reconcile.** Durable knowledge earns a bundle entry at
  any scope (single-repo included) unless an existing home (repo doc, team
  record, another entry) already carries the living statement; then point,
  cross-reference, or supersede, never mirror. An adjacent-but-distinct doc gets
  an in-body cross-reference, never a merge or a forced pointer.
- **Retrieval value.** Knowledge has retrieval value when a later session that
  does not have it would ask a concrete question and act differently after
  reading the answer. A candidate earns a new entry only if that question and
  that difference can be stated in one sentence. This rule decides only whether
  a new entry is earned; healing an existing entry the candidate disproves or
  dates is the rule above's business and is never skipped because of it.
  Earning no entry is a common outcome: the bundle holds what changes a later
  decision, not a record that work happened.
- **Directory rule.** Within a bundle, place entries by the contract-bearing
  bundle's project-directory set, so the same project has the same directory
  name in every bundle. *Repo-scoped* knowledge: add a directory only when `applies-to`
  introduces a new project; a project may span several repos, and an entry with
  multiple `applies-to` repos goes in the directory of the project it is
  primarily about. *Non-repo-scoped* knowledge (operator tooling, cross-cutting
  process) has no `applies-to`; place it in a topical directory (`tooling/`,
  `process/`) whose name mirrors across bundles. Bundles only: team records stay
  flat, and other stores own their own structure.

## Artifact boundaries: what does *not* enter the bundle

- **`CLAUDE.md` and `AGENTS.md` files**: behavioral instructions, auto-loaded by
  the runtime; never stored or indexed. Listed so capture points know knowledge
  does not route there.
- **User preferences and behavioral feedback**: stay in runtime memory, never
  promoted; `daim` hides `type: user` and `type: feedback` by default.
- **Work narrative**: stays in the plan issue. Closing a plan distills durable
  knowledge outward with `sources` back to the issue; the narrative does not
  move.
- **The worklog**: not a memory source.
- **Verbatim transcripts, session logs, mechanical fact dumps**: never durable
  memory. Only distilled, curated entries land.

## Provenance and sharing scope

References (`sources`, `supersedes`, links) point sideways or **downward** (to a
wider audience), never **upward** (to a more private one). This applies to an
entry and to its bundle's `log.md`.

- A shared bundle's entries may cite anything its audience can read, and never a
  more private store such as a personal repo.
- Evidence-backed entries need an audience-readable source; one sourced only
  from a more private artifact stays more private until that source migrates to
  a team record.
- A self-sourced normative or process entry, as the format spec's `sources`
  field defines it, needs no source.
- Cross-layer supersede is recorded only as `superseded-by` on the more private
  artifact, pointing down at its replacement.

## Curation gates by layer

- **Shared bundle**: entries arrive by promotion, or by direct capture as the
  exception, and are published under the format spec's
  [publishing rules](index.md#publishing-to-a-common-bundle). Every shared
  entry must meet the quality and audience rules. Detail the audience may read
  (customer and tenant names, tickets, issue keys) is allowed; scrub it only if
  the audience widens.
- **Personal bundle**: the operator's approval of the complete final proposal
  authorizes the write and records no human factual verification; personal
  entries remain unreviewed. A deployment with only this layer has no promotion
  review.
