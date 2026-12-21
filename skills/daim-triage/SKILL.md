---
name: daim-triage
description: Drain the runtime-memory staging inbox into the daim personal bundle. Classify each staged entry per the routing taxonomy, dispatch knowledge-kind entries through the shared /daim-capture flow, leave target stubs behind, and keep preference entries where they are. Use when the user asks to "triage", "sweep the inbox", "drain the staging inbox", "triage memory", or otherwise wants to process accumulated runtime-memory entries into durable memory. Not for fresh end-of-work capture (that is /daim-capture) or for user preferences and behavioral feedback (those stay in runtime memory).
argument-hint: "[scope, optional]"
allowed-tools: Bash, Read, Write, Edit
---

Sweep the runtime-memory staging inbox and route each staged entry to its home, emptying the inbox of knowledge while
leaving preferences and pointer stubs behind. Triage is on-demand only: the inbox is a thin buffer, so sweep it when it
has accumulated something rather than on a schedule.

Triage is a **caller of the shared `/daim-capture` flow** (`../daim-capture/SKILL.md`): `/daim-capture` owns the
bundle synchronization, the taxonomy read, the format spec, the reconciliation sweep, the draft verification, the
write/catalog/commit with its audit and push, and all provenance rules. Do not restate any of that here. Triage
adds only what is triage-specific: enumerating the staging source, splitting preferences from knowledge, proposing
non-bundle destinations and drops, and replacing migrated originals with stubs. `$ARGUMENTS` identifies the inbox or
scope to sweep.

`daim` resolves its own sources from the site config. This skill hardcodes no paths, repos, or source names; it
discovers the staging source and its entries at run time.

## Synchronize managed bundles

Before reading or writing a bundle, run `/daim-capture`'s "Synchronize managed bundles" preflight over every
`role: bundle` source, and stop where it stops. The staging store is not a bundle and is not part of that preflight; its
commit is scoped by the write step below instead.

## Resolve the staging source

Run `daim sources --json` once and select the source with `role: staging` (never by name). Triage replaces staged
entries with stubs, so the staging source must have `editable: true`; if it is read-only (cached), stop and explain that
it needs a local declaration. Then enumerate it:

```sh
daim list <staging-source> --json
```

Each entry carries `id`, `location` (the resolved filesystem path, symlinks and all), `type`, `title`, `description`,
and `generated` (`by` and `at`, the latter falling back to the file's mtime for a staged note that declares no date).
The `location` is what lets triage read an original and later replace it with a stub, so no filesystem walking or
config parsing is needed.

## Classify each entry

Every swept entry ends with exactly one recorded **disposition**; the sweep is not done until each one has a durable
home (see the disposition homes under "write"). Two cuts, in order:

1. **Preference split, with a mislabel scan.** Entries whose `type` is a preference kind (`user`, `feedback`) are
   behavioral and **stay in runtime memory, untouched**: the taxonomy routes them there, and `daim` hides them from
   results by default. That hiding keys strictly off `type`, so knowledge mislabeled as a preference is invisible to
   every plain query with no signal that it exists. Read each pref-typed entry for durable knowledge before leaving it:
   - **pure preference**: no durable content. Leave it. Disposition: **preference**.
   - **mixed** (genuine behavioral feedback plus a durable aside): keep the feedback artifact **byte-for-byte** and
     copy the durable portion into a bundle entry whose `sources` point back to the inbox artifact. The feedback stays
     exactly as written, no hidden duplicate appears in normal retrieval, and the bundle carries the reusable statement.
   - **wholly knowledge, mistyped**: re-type it in place so it stops being hidden, then route it as knowledge. This
     edits a feedback artifact, which is otherwise never rewritten, so it needs the operator's explicit approval, an
     in-body note recording the re-type and its reason (the **held** disposition), and the staging-store commit.

   Any other rewrite of a feedback artifact (editing or trimming it) is the same kind of operator-approved exception,
   recorded in the staging-store commit.

2. **Taxonomy classification.** For every remaining entry, apply the routing taxonomy exactly as `/daim-capture` step 1 does
   (read it there; do not re-derive it). Each takes one disposition:
   - **migrated**: durable technical or project knowledge. Dispatch it through the `/daim-capture` flow (below), landing
     personal-first; the original becomes a stub. A staged note is a candidate, not an entry, and that flow decides
     what it becomes:
     - reconciliation heals an existing entry with it: it stays **migrated**, and the stub points to the healed entry;
     - reconciliation finds an unchanged duplicate of an existing home: propose **dropped**, with that as the reason;
     - no existing home carries it and it earns no new entry under the taxonomy's "Retrieval value" rule: propose
       **dropped**, or **held** or **ruled-out** where the operator prefers.

     A drop keeps its concise reason in the batch proposal like any other drop, because deleting a staged artifact is
     destructive; the internal retrieval sentence itself is not proposal content.
   - **non-bundle**: content the taxonomy routes to a behavioral-instruction file (a skill, or repository
     instructions such as `CLAUDE.md` or `AGENTS.md`) rather than the bundle. Triage **proposes** the destination and
     the edit; it never writes those files itself (capture never writes behavioral-instruction files). The operator
     applies them by hand. Once the operator has applied the destination edit, record the disposition durably in the
     staging store so a later sweep does not re-propose it: either leave a routing note on the staging entry (where it
     went and why) or delete the entry with the destination and reason in the staging-store commit, the same receipt
     mechanism as a drop.
   - **dropped**: work narrative that belongs in a plan issue, a stale or superseded scrap, a mechanical dump, or a
     duplicate of an existing home. Propose the drop **with a reason**; never delete silently.
   - **held** or **ruled-out**: a deliberate "leave it in place, and remember that." *held* keeps an entry pending (not
     yet ready, or a mislabel re-typed in place awaiting later routing); *ruled-out* is the operator's durable "not for
     the bundle." Both are recorded as a short in-body note stating the decision and its reason, so a later sweep
     honors it instead of re-proposing. This is the same disposition concept `/daim-promote` carries in its `promotion:`
     frontmatter field (`hold`/`never`); here it is an in-body note, because staging entries are runtime-memory, not
     linted bundle entries.

An entry may split: a single staged note can carry one durable gotcha plus a behavioral aside. Propose the split, per
`/daim-capture`'s one-concept-per-entry self-check.

**Disposition queries are recalls.** A `daim query` or `daim get` run to justify a disposition (the duplicate check
behind a drop, a rank check) consults stored knowledge for real work, so it is an ordinary `--caller agent` recall with
`--purpose` left at its default. `--purpose diagnostic` is reserved for testing daim itself.

## Prepare, propose the batch, then write

Run the entries classified as migrated through `/daim-capture`'s flow up to and including its draft verification
(taxonomy, format spec, reconciliation sweep with the retrieval-value rule, complete draft, claim verification) before
the operator sees anything. The confirmation below is what authorizes the bundle write, so the drafts it covers have to
be the verified final wording: a proposal that shows only a destination and a shape would make the operator approve
prose that has not been written yet, and any check that ran afterwards would either be unconfirmed or need a second
round of confirmation.

Then present the whole sweep to the operator as one batch proposal before any write: for each entry, its disposition
and the detail that disposition needs (migrated: the drafted entry as `/daim-capture`'s "Propose and confirm" step
shows it, its destination, its evidence-boundary line, and any unresolved uncertainty, exactly as `/daim-capture`'s
proposal self-check asks; non-bundle: the proposed edit; dropped: the reason; held/ruled-out: the note; preference:
left in place), and which originals will become stubs. This proposal **is** `/daim-capture`'s proposal step for the
migrated entries; fold the two into one so the operator reviews a single list, not two. Adjust on feedback before
writing anything, and treat a substantive wording change the way `/daim-capture` does: revise, restate the evidence
boundary, and ask again.

Lead the proposal with the outcome, before dispositions or warnings. Give exact counts for personal-bundle candidates,
candidates whose route line offers direct common capture, bundle heals, staging files that would change, and entries
that would remain unchanged. If no entry will be created or healed in either bundle, open with this exact sentence:

> **No candidates qualified for either bundle. No bundle files will change.**

Then state the actual proposed file changes in plain language. Keep three things visibly separate: what will change,
what will remain unchanged, and findings reported for awareness only. Do not let classifications or the mandatory
warning make a no-bundle sweep sound like a bundle migration; introduce the warning as not applicable to that run, for
example: "Required warning, not applicable to this run because no entries will migrate." In the confirmation question,
list the staging files and bundle entries it authorizes instead of asking the operator to approve a generic "batch."

Show this warning verbatim as part of the batch proposal:

> **Warning:** Triage modifies your agent memory. Each migrated entry becomes a stub pointing to the personal bundle,
> where its full content now lives. If the bundle becomes unavailable, those stubs no longer lead to the migrated
> content. Keep the bundle available, or restore the full entries in their original locations before removing it.

The batch confirmation must cover this warning as well as the listed changes.

Before presenting that proposal, scan every staging entry for wiki-links. For each `[[target]]`, resolve `target` against
the staging entries' names and paths. Include these results in the batch proposal:

- A link to an entry selected for migration must be replaced after the destination entry is written.
- A link to an existing stub with `superseded-by` must be repaired now, even though the stub still exists. Its durable
  target has already moved.
- A link with no staging target is broken. Report it for the operator to identify or remove; do not guess a destination.

This scan includes preference entries, but their preservation rule still applies. Propose a repair to a pure preference
entry for the operator to make, rather than changing that artifact in the sweep.

On confirmation:

1. **Complete the `/daim-capture` flow for the confirmed knowledge entries.** Its write step owns the write to the
   personal bundle, `daim catalog`/`daim lint`, the commit with its audit and push, and all provenance; the drafts
   were already verified above, so nothing is composed or re-verified here. Each migrated entry's `generated.by` is this
   session's actor, written exactly as `/daim-capture`'s "Provenance (every entry)" rule requires, including its host
   lookup when the model version is not exposed; never infer one. Triage adds nothing else to that step; it only needs
   the destination entry ids for the stubs; a healed entry keeps its existing id.

2. **Add a `log.md` line only when the sweep qualifies under `/daim-capture`'s milestone rule**, written inside that
   same `/daim-capture` write so it lands in one commit. A routine one-entry sweep with no directory opening or
   structural move has no log event. When it qualifies, write one line for the sweep as a whole: its event class,
   scale, and trigger, never an entry name, id, or type. Mention a directory only when opening it is the structural
   milestone. Insert the line under the section for today's date, creating that section at the top of the log where the
   date has none. The log is reverse-chronological, so never append into an older section; that dates the event wrong
   for every later reader.

3. **Replace each migrated original with a stub** (below), in place at its `location`.

4. **Commit and push the staging store, scoped to the sweep.** The staging entries live in their own git repo, separate
   from the bundle `/daim-capture` committed, and the runtime writes to that repo continuously. Unrelated modified and
   untracked files are therefore normal there and never a reason to stop; the rule is the opposite of the bundle
   preflight. Leave everything the sweep did not change alone, and commit exactly what it did change, so the stubs,
   notes, and drops survive across machines without carrying runtime state along:

   - Derive the repository from an entry `location` (`git -C <dir> rev-parse --show-toplevel`) and keep an exact
     allowlist of every path the confirmed sweep changed there, relative to that top level: replaced stubs, repaired
     links, held or ruled-out notes, and dropped originals (deletions included). `location` is already resolved through
     symlinks, so the allowlist is relative to the repository, not to the directory `daim` was configured with.
   - Before staging anything, run `git -C <top> diff --cached --name-only`. Any output is a change someone else already
     staged: stop and report it. The sweep commit must not carry it, and unstaging it would discard index state the
     sweep does not own.
   - Stage only the allowlist: `git -C <top> add -- <paths>`. Naming a deleted path stages its deletion, so drops need
     no separate command. Never use a pathless or whole-tree add here: the runtime's unrelated writes would ride along
     under a receipt that does not describe them.
   - Verify before committing: `git -C <top> diff --cached --name-only` must list exactly the allowlist, nothing more
     and nothing less. Then commit. Lint does not apply here (the staging store is not a bundle). The commit that
     deletes dropped entries is the durable **drop receipt**: its body carries one why-only bullet per dropped entry
     (the approved rationale) plus a one-line before/after entry count. No separate receipts file: stubs self-document
     via `superseded-by` and held/ruled-out via their in-body notes, so drops are the only otherwise-unreceipted action,
     and git history stays the durable trail.
   - Publish: `git -C <top> fetch origin`, then `git -C <top> push`. If the branch has no upstream, is behind or has
     diverged after the fetch, or the push is rejected, leave the commit in place and report the state. Do not
     force-push, merge, rebase, or stash unrelated runtime changes to get past it: the commit is safe locally, and the
     operator decides how the repository catches up.

**Handoff integrity.** An open item in the run report or in any receipt must never point at content the run itself
removed; resolve it in-run, or preserve the content in the commit trail before removing it. A pointer whose only target
the same run destroyed is a dangling handoff.

## Stub format

A migrated original is replaced, not deleted: the runtime keeps reading the inbox, and a stub ranked below its
replacement means no double hits. A stub must work for a `daim`-aware session and for a plain editor. A reader without
`daim` can use the local file link, or a browser link when the bundle has one. Shape:

- keep the original frontmatter byte-identical, including `type` wherever the runtime placed it (Claude Code nests it
  under `metadata:`), so the store's own index line, its schema, and any existing references still resolve;
- add one top-level `superseded-by: <destination bundle entry daim id>` (a lifecycle field, so a daim id and not a
  link), which ranks the stub below the curated entry. `daim` reads it at the top level whatever else the frontmatter
  holds;
- reduce the body to the one-line description plus a short **when to consult**, then include a normal Markdown link
  whose text is the destination entry's **daim id** (`<source>:<dir>/<file>.md`) and whose target is its `file://`
  URI. This gives a `daim`-aware reader the fetch id and lets a plain editor open the exact local entry;
- if the bundle has a known browser URL for that exact entry, include it as a separately labeled, unpinned convenience
  link. Never derive one from a Git remote: Git hosts use different URL shapes, and a remote does not establish a branch
  or public browser access. A local-only bundle has no external link;
- leave the store's own index line (e.g. a `MEMORY.md` row) untouched, so the index still resolves.

Get the local path from `daim get --caller agent --json <destination-id>` and use its `location` as the file-URI
target. Encode the path as a URI; do not reconstruct it from the id or guess a repository layout. The file URI is a
local navigation link.
The usual stub has no browser link:

```md
---
name: Original name
description: Original one-line description.
metadata:
  node_type: memory
  type: gotcha
superseded-by: <source>:network/retry-budget.md
---

Original one-line description.

When to consult: You need the current retry guidance.

Read [<source>:network/retry-budget.md](file:///bundle/network/retry%20budget.md).
```

The original `name`, `description`, and `metadata` block remain as written; only `superseded-by` is new. The id is
both the lifecycle value and the Markdown link text. The URI encodes spaces. Add a separately labeled browser link only
when one is known for the exact entry.

## Repair links to migrated entries

After `/daim-capture` returns each destination id, replace every confirmed link from the scan with a normal Markdown
link:

```md
[<destination bundle entry daim id>](file://<URI-encoded location from daim get>)
```

The id is the link text and the target is the resolved local target defined above. Do this in the same staging-store
write as the replacement stubs, then re-scan every staging entry before committing. Any wiki-link still pointing to a
stub or lacking a staging target remains an unresolved repair and must be reported, not silently left behind.
