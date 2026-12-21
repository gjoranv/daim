---
name: daim-capture
description: Distill durable technical and project knowledge from finished work into daim memory (decisions, gotchas, module behaviors, failed approaches, pointers). Use at the end of any work, plan-tracked or not, when the user asks to "capture", "distill what we learned", "anything worth capturing/saving?", "should we write this down?", "record this decision", or otherwise wants to persist what a session discovered before moving on. Not for user preferences or behavioral feedback (those stay in runtime memory), work narrative (stays in the plan issue), or verbatim transcripts.
argument-hint: "[what was worked on]"
allowed-tools: Bash, Read, Write, Edit
---

Distill the durable knowledge from the work just finished into the `daim` bundle layers. This is the shared capture
flow: it runs at the end of any work, plan-tracked or not (most work is not). A plan-closing skill, when one is
installed, is one caller of this flow, not the only entry point. `$ARGUMENTS` identifies the work or outcome to distill.

Durable knowledge means decisions, gotchas, module behaviors, failed approaches, pointers, process, and references. It
does **not** mean user preferences or behavioral feedback (those stay in runtime memory), work narrative (stays in the
plan issue), or verbatim transcripts and mechanical dumps. When in doubt, the routing taxonomy (read in step 1) decides.

`daim` resolves its own sources from the site config. This skill hardcodes no paths, repos, or source names; it
discovers destinations at run time from `daim sources --json`.

## Check personal capture availability

Before synchronization, taxonomy lookup, or drafting, run `daim sources --json`.
Check its exit status as well as its output. Invalid or unreadable configuration,
and configured-source errors, must be explained and stop capture; they are not
evidence that personal capture is disabled.

Look for a source with `audience: operator` and `role: bundle`. If no personal
bundle is configured, stop before synchronizing any bundle. Unprompted capture
may stop silently or with one short line. For an explicit capture request, explain
that a personal bundle must first be configured. Do not substitute a common
bundle or create a personal bundle automatically.

A configured personal bundle must have `status: ready` and `editable: true`. A missing or unavailable
configured bundle is an error to explain, not an absent destination. A read-only (cached) personal bundle cannot
receive captures: explain that it needs a local `path` or `checkout` declaration. An empty but ready bundle is
available. Reuse the successful source listing below.

## Resolve destinations

Use the `daim sources --json` result from the availability check. Select
destinations by `audience` and `role` (never by source name):

- **Personal bundle** — `audience: operator`, `role: bundle`. The default write target (personal-first).
- **Common bundle** — `audience: team`, `role: bundle`. Landing an entry here directly is exceptional and
  review-gated, and possible only when the common bundle is editable; the normal path is capture personal, promote
  later. Not every deployment has one.
- **The shared contract** — the routing taxonomy and universal format spec live at the root of the deployment's
  contract-bearing bundle: the bundle whose root holds `routing-taxonomy.md`. A bundle scaffolded with
  `daim init --defer-contract` has no such file, because it defers to that one. The contract exists in one copy, so
  read it there to decide where knowledge belongs and how every entry is shaped. Each managed bundle's root `daim.yaml`
  separately declares its complete local `entry_types` vocabulary.
- **Team records** — `role: records`. The home for distilled, frozen records of shareable work (a plan-closing caller
  writes these); an entry may cite one in `sources`. Records follow their own format spec, not the bundles': read the
  destination's own conventions before writing one. **A record's body is frozen once written.** An update to an
  existing record lands only as a `## Follow-ups` section appended at the end, one dated pointer line per update; never
  edit the frozen body, and never append in any other shape.

Each source object carries `read_path`, `editable`, the effective `reviewed` default, and `catalogs` mode. `reviewed`
may be inferred from audience and role or explicitly overridden in configuration. Read a source's files from
`read_path`: for a local source it is the configured `path`; for a cached source it is the only location, a temporary
snapshot to resolve again from `daim sources --json` for later work. Write only to sources with `editable: true`, at
their `path`. A cached source (`editable: false`) is read-only whatever its audience and role, including a cached
common bundle. Use `catalogs` to decide whether to run `daim catalog` after writing.

## Synchronize managed bundles

Before drafting, bring every configured `role: bundle` checkout up to date, so the reconciliation sweep sees what other
sessions and machines have already landed and the commit at the end does not have to merge. This is preflight
synchronization, not capture: it changes no bundle content, only moves a clean checkout to what the remote already
holds, so it runs before drafting and needs no confirmation. For each `role: bundle` source with `editable: true`, at
its `path` from `daim sources --json`:

1. A bundle without an `origin` remote is local-only. It has no remote state to refresh: report that and use the
   checked-out content.
2. Run `git -C <path> fetch --prune origin` and `git -C <path> remote set-head origin --auto`; a fetch alone leaves
   `origin/HEAD` stale when the remote changes its default branch.
3. Read the remote default branch from `refs/remotes/origin/HEAD`. If the ref is absent the default branch is unknown:
   stop and ask the operator rather than guessing which branch to follow.
4. Compare it with `git -C <path> branch --show-current`. A different branch is work in progress whose intent you
   cannot see: stop and report it. Never switch branches or merge into it.
5. Run `git -C <path> status --porcelain`. Any output is uncommitted work: stop, and let the operator clean or park it.
   Never fast-forward or add writes to a dirty checkout.
6. Run `git -C <path> merge --ff-only origin/<branch>`, with `<branch>` the remote default branch from step 3. A
   failure means the local branch has diverged from the remote: stop and report it.

Stopping on any of these leaves the checkout exactly as found. A read-only (cached) bundle is not a checkout: skip it
here, since `daim sync` refreshes it, and never run Git commands against its `read_path`. Never make a federated
read-only source writable just to refresh it. Triage and promote run this same preflight before their own work.

## Flow (encoded reading order)

Walk these in order. Do not skip the reconciliation sweep, and touch no bundle before step 7.

### 1. Routing taxonomy — *where does each thing belong?*

Read the routing taxonomy (the `process` entry that defines routing). Find it with `daim query --caller agent routing
taxonomy`, or read `routing-taxonomy.md` at the root of the contract-bearing bundle. It is the decision aid for
"anything worth capturing?" and which store each item routes to. Classify each candidate before writing anything. The
taxonomy is the deployment's chosen policy, so if it cannot be found or read, stop and report that: do not route from
memory of an older copy or from this skill's own notion of what belongs in a bundle.

**Workflow-moment check.** For actionable guidance ("do X at capture", "check Y before pushing"), ask whether it has to
fire at a particular moment in a workflow. Guidance that does belongs in the skill or repository instructions
(`CLAUDE.md`, `AGENTS.md`) that own that moment, because an entry is only read when someone thinks to query for it,
while a skill fires when the moment arrives. The entry may still keep the rationale and evidence, stating which part
lives where, as the format spec's "Norms that fire at a moment" section sets out. Capture never writes skills or
instruction files: propose that edit for the operator alongside the entry.

### 2. Format spec and destination vocabulary — *how is an entry shaped and typed?*

Read the universal format spec in the contract-bearing bundle's root `index.md` (its `read_path` from `daim sources --json`). It
defines frontmatter fields. After the routing taxonomy selects the destination, read that destination bundle's root
`daim.yaml` and use its complete `entry_types` vocabulary. A common bundle may hold the routing policy while personal
remains the default capture destination. Follow both documents exactly; do not invent fields or types.

### 3. Reconciliation sweep — *what already exists?*

For each candidate, `daim query --caller agent --json <keywords>` across **all** sources, repo docs included (read the
`.hits` array; `daim get` the close ones). These lookups consult stored knowledge for real work, so they are ordinary
recalls: leave `--purpose` at its default. `--purpose diagnostic` is reserved for testing daim itself. Then decide per
the taxonomy's "earn an entry, else reconcile" rule:

- **Earn a new entry** when no existing home carries the living statement.
- **Reconcile** when one does: point to it (a `pointer` entry, only if it adds agent-facing context), cross-reference an
  adjacent-but-distinct doc **in the body** (never merge, never force a pointer), or heal the entry that carries it.
  Healing picks by identity, as the next bullet sets out: **update it in place** when it remains the same durable
  question and should carry today's answer (bump `generated.at`), and **supersede** it (set `superseded-by` on the old,
  `supersedes` on the new, per the format spec's "Correcting an entry" rule; across an audience boundary only
  `superseded-by` on the more private entry, per the taxonomy) when its old state stays retrievable in its own right
  and a new entry genuinely replaces it. Never mirror knowledge that already has a home.
- **Reconcile against this session's own later findings.** The sweep surfaces existing entries, but only this session
  knows what its later work has since disproven. If work after an earlier capture (this session's or another's)
  invalidated an entry, heal it in this same pass. Write-time verification can miss errors; this pass heals them. Pick
  the mechanic by the entry's *identity and retrieval value*, not only by why the old wording is wrong: **update in
  place** when it remains the same durable question and should carry today's answer, whether the old claim was false
  or has gone stale (bump `generated.at`); **supersede** (as above) when the older entry is a distinct historical
  state, decision, or guidance that should stay retrievable in its own right and a new entry replaces it. Where expiry
  is known and nothing replaces the entry, `stale_after` carries it. A never-true claim is corrected in place when the
  entry still represents the same useful durable question, and deleted or re-routed when it does not; it is never
  superseded, since the link would fabricate a validity window that never existed. Git history preserves prior wording
  in every case. Do this at a capture point, not mid-work; a same-session disproof is itself reason to run capture,
  and if the session ends first a later session's sweep heals it, just slower.
- **Search for the claim's other occurrences before healing it.** A wrong or stale claim rarely lives in one file: the
  same limit, identifier, or link tends to be repeated in a neighbouring entry, a note, or a record. Take the
  distinctive phrases, values, identifiers, and links from the claim being corrected and `grep -rn` them across every
  file source from `daim sources --json` (each source's `read_path`, or the directories its `glob` matches). A plan
  mirror has no file source to search, so query it with the same terms. Writable matches, in editable bundles, go
  into the proposal as further heals. Matches in read-only sources (docs, records, staging, plans) cannot be edited here: report them
  with their location so the operator can fix them at the source.

After reconciliation and proposed heals, internally apply the taxonomy's "Retrieval value" rule to the remaining
new-entry candidates: for each one, form the rule's one-sentence question and difference, and keep that sentence out of
the proposal. If none pass and nothing is to be healed, report that no new entry was earned and stop without
confirmation. The skill's job is to find what changes a later decision, not to produce two or three entries because it
was invoked.

### 4. Draft — *what exactly will the entry say?*

Compose the complete text of each earned entry in the session, in a scratch file outside the bundle, so the
verification pass below can run over the actual prose and nothing touches the bundle before the operator confirms.
For each entry:

- **Name the file after the knowledge, not the triggering task.** The path is the id; a task-named file churns the id
  when the knowledge outlives the task.
- **Place it by the taxonomy's directory rule.**
- Write the frontmatter per the universal format spec and choose a type from the destination bundle's vocabulary
  (step 2), honoring the provenance rules below.
- **Verify every living statement against the code while drafting** — never copy a limit, API name, or behavior from a
  record, plan, or older entry. Frozen sources go stale; the entry must state what is true now.

**Cross-draft pass.** Once every entry is drafted, compare the drafts with one another and with the existing entries
the sweep surfaced, and add the links the format spec's "Link what a reader needs" rule requires. The sweep only ever
met one draft at a time against the store, so two entries born in the same batch, or an entry split in two by the
one-concept check, have had no chance to link until now. Apply the rule in each direction on its own: the new entry
may need a link to an older one, the older entry may need a link to the new one, or neither may. A link added to an
older entry is a heal like any other and goes in the proposal.

### 5. Verify the draft — *does the wording stay inside the evidence?*

Run this pass over the drafted prose, not over the notes it came from: the failure it catches is one inference past
the proof, and that inference is made in the writing. For each consequential claim (code behavior, security semantics,
destructive operational guidance, a limit or a number), note the evidence you checked and classify the support:

- **proven**: read in the code or specification that defines it;
- **observed**: seen to happen in a run, a log, or a test, without reading the mechanism;
- **inferred**: follows from proven or observed facts, but was not itself checked;
- **unknown**: matters, but nothing establishes it.

Then let the wording say which. Narrow a claim to what was checked, qualify an inference as one, remove what the entry
does not need, or mark the gap in the entry ("X is not established here") and say what would confirm it, so the next
session that heals the entry starts from that sentence: that beats both silent omission and overclaim. The usual
overreach is an observed outcome written as a mechanism or a future guarantee, a happy path generalized without
checking the error, retry, disabled, capped, and terminal paths, a local example promoted to a universal rule, or a
provider-specific property attributed to a protocol.

**Advisory wording tripwire.** Absolutes, quantities, durations, exclusivity, and causal or mechanism wording are where
overreach hides, so surface them mechanically over each draft's body rather than trusting a read-through:

```sh
grep -n -i -E -e '\b(always|never|all|every|none|only|exactly|impossible|cannot|guarantees?|must|because|causes?|caused|due to|therefore|ensures?|prevents?|means|requires?)\b' -e '[0-9]+' <draft-file>
```

Every match is a prompt to check that the evidence class above supports the wording, then keep it deliberately or
revise it. A number is also checked against the format spec's "Figures that drift" rule. A match is never itself a
failure, and `daim lint` has no such rule by design: the evidence, not the vocabulary, decides whether a claim is
sound, and a true "always" stays.

**Cold-reader pass.** Read each draft as an agent or engineer meeting this knowledge for the first time, with only the
entry and the links in it and no memory of this session or the plan. Write in plain, natural language, keeping exact
technical terms, identifiers, commands, and conditions. Anything that only makes sense with that memory has to go:
- words that point at something the reader cannot see ("the fix", "that approach", "the second option"): name the
  thing itself;
- plan step numbers and the plan's own labels: say what the step did;
- a name made up during the work: say what it means the first time, or use the plain description instead;
- an adjective doing the work of evidence ("fragile", "rare", "effectively permanent"): give the fact, or drop it;
- a general statement where the reader needs the concrete one: name the system, the condition, and the decision.

State the question the entry answers in its first lines, so a reader can tell at once whether it is the entry they
need, and split or defer whatever does not answer that question. Then apply the format spec's
"What the code already says" rule to each statement: a reader who can open the code gains nothing from a sentence that
only repeats it.

**Sentence pass.** When the content is settled, read the draft one sentence at a time and fix each of these where it
occurs:
- a noun phrase of three or more words standing for an event ("accumulated reference observations"): say who did what
  to what;
- a pronoun, "it", "that", or "their", whose referent is a sentence away: write the referent;
- a verb used as a metaphor ("erase", "hide", "become a blanket rule"): use the literal verb;
- a sentence whose subject is an activity ("when assessing a rollout"): make the artifact the reader has the subject.

This pass changes how sentences read, not what they claim. A change that alters a claim goes back to the verification
pass above.

### 6. Propose and confirm

Present the entries and their routes as the proposal described under Operating mode, with one compact
evidence-boundary line per entry and any unresolved uncertainty named. Show a new entry's complete text. For an entry
that already exists in a bundle, show a summary of the changes instead: claims added, removed, or narrowed, sections
moved, and links or sources changed, followed by the path of the scratch file that holds its complete final version.
Repeating a whole entry the operator already knows buries the change; the file keeps the full text one step away, and
the confirmation covers exactly what it holds. Wait for the operator's explicit confirmation. A substantive wording
change after that point and before the commit returns here: revise, restate the evidence boundary, and ask again.
Fixes from the audit loop (`references/audit-loop.md` in this skill's directory) after the commit follow that loop
instead.

When nothing is to be written, neither a new entry nor a heal, there is no proposal: say that no new entry was earned
and end the run. Do not ask a confirmation question for nothing.

### 7. Write, catalog, lint, commit, audit

Only after confirmation, in the target bundle (personal-first by default):

- Write the confirmed entries. Update the `index.md` files by hand, per the format spec's `index.md` rule, if the
  bundle is hand-maintained; if its `catalogs` mode is `generated`, run `daim catalog <source-name>` instead. It
  maintains the machine-owned catalog sections, creating them and `index.md` itself where missing, and replaces
  anything written inside them: put framing prose under a heading of its own.
- A new directory gets a one-line description under the H1 of its `index.md`; run `daim catalog` again so the
  parent's listing picks it up.
- Add a milestone line to the bundle's `log.md` only for a batch-level or structural event. A routine one-entry
  capture or triage sweep that neither opens a directory nor makes a structural move gets no line and no date section.
  When it qualifies, state the event class, scale, and trigger, never an entry name, id, or type; mention a directory
  only when opening it is the structural milestone. Entry-level history lives in git history and the supersede links.
  Insert the line under the section for today's date, creating that section at the top of the log where the date has
  none. The log is reverse-chronological, so never append into an older section; that dates the event wrong for every
  later reader.
- Before staging, check the non-lintable metadata: `generated.by` must copy the host's `<producer>/<version>`, per
  "Provenance (every entry)", and any `log.md` change must meet the milestone rule above. Lint checks neither.
- Run `daim lint <source-name>` and fix every finding before committing. Lint exits non-zero on any finding, warnings
  included, so a clean exit is the gate.
- Commit the bundle repo as part of the same write; the confirmation in step 6 already authorized the commit. A direct
  common capture instead follows the PR-only path in Operating mode below.
- Before pushing, run the audit loop in `references/audit-loop.md` in this skill's directory on the commit. The audit
  is recommended, not required, for a personal capture: skip it when the operator declines it. A bundle without an
  `origin` remote has nothing to push: report the commit and stop. Otherwise the end of the loop is not consent to
  publish, so ask once, saying how the loop ended:

  ```text
  Committed <short sha> to the personal bundle (<audit clean, or what was cut or not re-audited>). Push it?
  ```

  Push only on a yes. In the loop's manual fallback, the clean handoff the operator pastes back is already that yes.

## Provenance (every entry)

- `sources` — the artifacts the knowledge derives from (PR, commit, doc, plan issue), as a list. Each item
  names a `resource`, plus a `title` where the link alone does not say what it is, and an `author` when the knowledge
  derives from someone else's work (their PR, design doc, review thread), so their credit survives. Write an author in
  the actor convention: `human:<id>` for a person, `<producer>/<version>` for an agent or tool.
- **`sources` is derivation, not subject.** It holds the artifacts the knowledge *derives from*: the plan or issue
  where it arose, the PR or doc that produced it. The code or system the entry describes is its subject, and those
  links belong in the body beside the claim they support, with `applies-to` carrying aboutness. Prefer one source; list
  several only where the knowledge genuinely derives from several artifacts. A source whose `title` explains code
  behavior is body content in the wrong field. Where per-claim citation is wanted, the mechanism is OKF footnotes keyed
  to `sources[].id`, never further source items. At most one pinned code anchor may accompany the derivation sources,
  titled only to identify what was verified: it is the receipt of the write-time verification above, and it neither
  stands in for a missing derivation source nor cites individual claims. The shape that produces, at its fullest:

  ```yaml
  sources:
    - resource: https://github.com/owner/repo/issues/11#issuecomment-123456
      title: "Investigation the knowledge came out of"
    - resource: https://github.com/owner/repo/blob/<sha>/path/to/Thing.java#L1270-L1286
      title: "Thing.getUris as verified at capture time"
  ```

  Every other pinned code link stays in the body, beside the claim it supports.
- **Provenance outlives the entry.** Every `sources[].resource` links a durable artifact: a commit, a PR, an issue, a
  doc. Evidence that lives on an ephemeral surface (a CI run, a dashboard state, a ticket that may be purged) is stated
  in the body, citing the durable context that produced it — the PR or commit the run belongs to — rather than the
  expiring URL, which would die before the entry does. Where the only decisive evidence is transient, or exists only
  in the session that produced the knowledge, capture the conclusion into a durable artifact first, an issue or a
  record, and cite that; the short-lived URL may appear as body context, never as the evidence trail.
- `resource` — for a `pointer` entry, the source of truth it defers to. That is what the entry is *about*, not where
  it came from, so it is a field of its own; how the pointer was discovered goes in `sources` or the body.
- `generated` — `{ by, at }`: who composed the entry's text, in the actor convention, and the timestamp. `by` answers "who
  wrote this", so an agent-composed entry stays agent-attributed even when the operator asked for it and touched up the
  wording; use `human:<id>` only for an entry the operator actually hand-wrote. Never smuggle review into `by`; review
  lives in `verified`. **Write the host-provided version exactly**: copy the session's `<producer>/<version>` identifier;
  never infer, normalize, or invent a model name. If a current session's version is not exposed, look it up where the
  host records it before asking. In Codex, the thread's model is in the local state database:

  ```sh
  sqlite3 ~/.codex/state_5.sqlite "SELECT model FROM threads WHERE id = '$CODEX_THREAD_ID'"
  ```

  The database name carries a schema version, so if that file is absent, use the newest `~/.codex/state_*.sqlite`. An
  empty result means the host did not record the model. If no lookup yields a version, stop and ask the operator rather
  than guessing. `<producer>/unknown` is reserved for historical metadata whose original version cannot be recovered. A
  bare producer is never the convention.
- Normative and process entries **may be self-sourced**: where the entry *is* the norm, it carries no `sources` field
  and its git history is the provenance. A process entry derived from real evidence cites that evidence like any other
  derived entry, so self-sourced is a permission the type allows, not a property every such entry has.
- References (`sources`, `supersedes`, links) point sideways or **downward** (wider audience), never upward. A personal
  entry may reference anything; a team entry must not reference personal repos. An evidence-backed entry whose only
  source is more private than its layer stays more private until that source migrates to a team record.

Personal captures omit `verified`. In a direct common capture or a promotion,
once the audit loop (`references/audit-loop.md` in this skill's directory) ends
on the branch commit, ask the responsible operator whether
they checked every entry against its listed `sources` or `resource`. For a
self-sourced normative or process entry, ask whether it accurately states the
intended rule or decision. A yes records factual verification, not creator
credit or permission to publish. Only the verified subset enters the
common-bundle PR; keep any entry the operator has not checked in the personal
bundle. Write the operator's event in the branch's last commit before the PR,
so it covers the audited text, as a list a reviewer can append to:

```yaml
verified:
  - { by: human:<operator-id>, at: <current RFC 3339 datetime with an explicit offset> }
```

`<operator-id>` is the operator's GitHub username (`gh api user --jq .login`; ask only if that fails), never the Git
identity. Name it in the evidence question, so the operator can correct it there.

One exception: a content-changing heal of an entry that already carries a human
`verified` event needs a fresh event in the same commit, or lint's
verified-stale check rejects it, and dropping the old event would lose its
history. For such an entry, ask the evidence question before committing the
heal, add the fresh event beside the existing ones, and ask again if an audit
fix changes its claims.

The PR publishes the change. Approval or merge is not a verification event.

Write `generated.at`, every later `verified.at`, and any `stale_after` as RFC
3339 datetimes with an explicit UTC offset. `stale_after` is the exact instant
when the entry becomes stale. Record the actual current instant for new or
substantively changed content, and leave both `generated.at` and every
`verified.at` untouched for an editorial, title, cross-link-only, catalog, or
metadata-only change. An entry whose newest human `verified.at` is older than
`generated.at` fails lint, because the verification no longer covers what the
entry says; that is
why a substantive change to a verified entry goes back to the operator.

## Operating mode

Captures are **personal-first** by default, even when the taxonomy names the
common bundle as the eventual home. Promotion fills the common layer after the
responsible operator verifies a proposal against its evidence. Direct common
capture is the exception. Propose the entries and routes before writing. In
the proposal, state per entry how it passes this self-check:

- **Name** scoped to the knowledge, not the triggering task?
- **One concept** only? A general gotcha buried in a task-shaped entry should be proposed as a split into separate
  entries.
- **Format**: plain markdown links (no wikilinks), and no body H1 — copy the format spec's entry skeleton?
- **Directory** placement per the taxonomy's directory rule?
- **Links**: the links the format spec's "Link what a reader needs" rule requires, to other entries in this batch and
  to existing ones, and no others?
- **Sources**: for a derived entry, does `sources` name the artifact where the knowledge arose, under the format spec's
  "`sources` is derivation, not subject" rule? A link to the code the entry describes does not answer that. When the
  originating artifact cannot be found, apply the "Provenance outlives the entry" rule instead of citing the subject;
  implementation links stay in the body where they help a reader.
- **Route**: the taxonomy's home for the entry, and whether the entry meets the taxonomy's "Direct common capture"
  rule so that route is on offer beside the personal default. State it either way: the choice is the operator's, and
  they can only choose a route the proposal shows them.
- **Evidence boundary**: one compact line saying what the verification pass (step 5) established and where it stops,
  for example "proven from the parser and one live run; the retry path is inferred, not exercised". This is what the
  operator is confirming, so it has to be visible in the proposal rather than buried in the entry.
- **Unresolved uncertainty**: name anything that still matters and is not established, or say there is none.

**Personal capture.** Present the complete final proposal, then ask:

```text
Do you confirm these [entries] and want me to write and commit them to the
personal bundle?
```

Stop and wait for an explicit yes. If the operator changes the proposal, revise
it and ask again. This one confirmation authorizes the write, catalog update,
lint, and local commit; step 7 then runs the audit loop
(`references/audit-loop.md` in this skill's directory) before the push unless
the operator declines it. It does not add `verified`; personal entries remain
unverified. Do not use this question for a direct common capture, which uses the
routing and evidence-verification questions below.

When an entry is plainly out of promotion scope for good (purely personal workflow that will never be team-relevant),
the proposal may offer `promotion: never` on it, so later `/daim-promote` sieves skip it instead of resurfacing it every
run. Set the field only when the operator confirms it; never infer it. An absent `promotion` means eligible, which is
right for the default personal-first entry.

**Direct common capture.** Evaluate every entry against the taxonomy's "Direct
common capture" rule as part of the proposal's route line, and offer this route
for each entry that meets it: personal-first is the default, not a reason to
withhold an eligible route. Say that personal capture is the default, then ask
the routing question first:

```text
Do you want these [related entries] captured directly to the common bundle in
one publication PR?
```

After an explicit yes, follow `references/direct-common.md` in this skill's directory. It covers the evidence
question, the capture branch, the audit, verification, the push, and the PR.
