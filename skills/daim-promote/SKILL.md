---
name: daim-promote
description: 'Move curated personal-bundle entries to the team common bundle. The responsible operator verifies the audited batch against its evidence, daim records that in the last commit before the PR, and the PR publishes it. Use when the user asks to "promote", "promote to common", "review the promotion queue", "promote memory entries", or wants to move personal knowledge into the shared layer. Not for fresh capture (use /daim-capture) or behavioral feedback.'
argument-hint: "[candidate entries or scope, optional]"
allowed-tools: Bash, Read, Write, Edit, Grep
---

Move team-relevant knowledge from the personal bundle to the common bundle in
small batches. The responsible operator verifies each promoted entry against
its evidence before the PR. Regular
promotion keeps the shared bundle useful and reduces knowledge left behind in a
personal bundle.

Promotion is a **caller of the shared `/daim-capture` flow** (`../daim-capture/SKILL.md`): reuse `/daim-capture`'s
bundle synchronization, taxonomy read, format spec, reconciliation sweep, draft verification, and provenance rules by
reference. Do not restate them. Promote adds candidate selection, the audience check, batch review, move-and-heal, and
PR publication. It **replaces `/daim-capture`'s commit-and-audit tail** with an audited PR (below).

`daim` resolves its own sources. This skill hardcodes no paths, repos, or source names.

## Synchronize managed bundles

Before reading or writing a bundle, run `/daim-capture`'s "Synchronize managed bundles" preflight over every
`role: bundle` source, and stop where it stops.

## Resolve source and target

Run `daim sources --json`. The promotion **source** is the personal bundle (`audience: operator`, `role: bundle`); the
**target** is the common bundle (`audience: team`, `role: bundle`). Select by audience and role, never by name. Both
must have `editable: true`, since promotion writes to both: if either is read-only (cached), stop and explain that
promotion needs a local `path` or `checkout` declaration for it. The common checkout also needs an `origin` remote,
since promotion publishes through a PR: if it has none, stop and say so. A personal bundle without one is fine; its
commits are simply not pushed.

## Select candidates

The skill runs a mechanical sieve so the operator judges a shortlist, not the whole bundle: asking them to flag
candidates by hand is the ceremony the sieve exists to remove. Build the shortlist in stages:

1. **Enumerate, drop dispositioned entries.** `daim list <personal-source> --json` carries `id`, `type`, and
   `promotion` (it does **not** carry `sources`). Skip every entry with `promotion:` set: `never` is out of scope,
   `hold` a standing operator no, `needs-record` the evidence gate's parking (below). Report the `never` count each run
   so those entries stay visible. Absent `promotion` means eligible.

2. **Scope to what changed since the last batch.** The sieve's job is to stop re-surfacing entries the operator already
   passed over, and no watermark is stored (a last-run date would record "assessed", not "decided"). Set a boundary:
   the personal bundle's last promotion run, i.e. its most recent move-or-disposition commit; the operator confirms
   it or names an earlier ref. The in-scope set is the entries changed since that boundary (`git -C <personal-path> log
   --name-only <boundary>..HEAD`, entry files only) **unioned with operator flags**, which are always in scope whatever
   the boundary. An eligible entry unchanged since the boundary is skipped: unchanged means already assessed. A first
   run (no prior boundary) scopes to the whole eligible set.

3. **Partition the in-scope set by evidence scope.** `daim list` omits `sources`, so fetch each in-scope entry with
   `daim get --caller agent --json <id>` and read every `resource` its `sources` name. Leave `--purpose` at its
   default: the lookup serves real work, and `--purpose diagnostic` is reserved for testing daim itself. The sieve is
   per resource, not per entry, since one list may mix scopes:
   - **every** resource team-readable -> the **promotable shortlist**;
   - **any** resource readable only in a personal context -> held out of the shortlist, and taken to the evidence gate
     below, which decides between dropping that one resource and parking the entry as `promotion: needs-record`.

4. **Rank the shortlist.** Operator flags lead. `daim recalls --source <personal-source> --json` orders the rest by
   recall frequency; use its rows when it returns any, and fall back to flags plus operator judgement on an empty
   result (no `--purpose recall` traffic yet). Do not parse the query log in this skill.

Propose the shortlist for review; report the entries held out for personal evidence and the `never` count alongside it,
so nothing is silently withheld.

## Audience-rule gate (per candidate)

The common layer's invariant: every reference an entry carries must be team-readable. Check each shortlist candidate's
`sources` and its in-body links against the taxonomy's "Provenance and sharing scope", which defines what a shared
layer may reference. A candidate whose references are all team-readable is **promotable**. Two distinct failure modes remain, with different
remedies; do not conflate them:

- **Personal evidence (the entry's own sources).** The entry's `sources` name a personal artifact. **Any** such
  resource blocks the candidate, not only an entry whose whole evidence is personal: promoting a mixed list would carry
  the personal resource into common, which is the upward reference the invariant forbids. Two outcomes, and which one
  applies turns on whether that resource is load-bearing:
  1. **Drop the personal resource** when the entry's remaining team-readable sources already carry the claim, so it was
     incidental evidence rather than the evidence. The candidate is promotable once the entry no longer names it. The
     dropped link goes in the personal move commit's trail (step 4 of the landing sequence), like any other dropped
     provenance.
  2. **Park as needs-record** when the personal resource is the entry's real evidence. This is a **durable**
     disposition: mark it `promotion: needs-record` and skip it. Migrating that evidence into a team record
     (`role: records`) is a separate pass; the promotion review stays fast. Do not promote it on personal-only evidence.
- **Link-blocked (a personal in-body link).** The entry links in-body to a personal entry. Judge the link against the
  common bundle **plus this batch**: a link to another entry in the batch is team-readable the moment the batch lands,
  so two entries that link to each other and are otherwise promotable block neither and go together. This is a
  **batch-time** state, not a disposition, with three outcomes in order of preference:
  1. **Promote the referenced entry in the same batch** when it belongs in common too. The cross-link is part of what
     makes the pair useful, so keep it rather than replace it.
  2. **Substitute** a team-readable equivalent when the referenced entry is not itself promotable and the link is not
     load-bearing (it is incidental, or a public or company-internal source states the same thing). A real outcome,
     not a park: it unblocks the candidate now.
  3. **Park until the dependency lands** when the link is load-bearing, the referenced entry is not in the batch, and
     nothing can be substituted. Batch-time only, no frontmatter disposition: it resolves the moment the referenced
     entry is promoted.

  Whichever outcome applies, point every link between batch members at the linked entry's resolved destination path
  in common, as part of the move. The destination is not always the mirror of the personal path: reconciliation may
  heal the content into an existing common entry elsewhere, and a daim id is not a Markdown target. Leave a relative
  target unchanged only after confirming that it still resolves to the intended common entry in the common checkout; a
  target written as a URL into the personal repository never does, and stays blocking until it is rewritten.

A common entry must never link to a personal repo, so none of these may be waived.

## Review the batch

Present the batch to the operator: the promotable candidates with their target directory in common (per the taxonomy's
directory rule) and any reconciliation `/daim-capture`'s sweep surfaces (a common entry on the same durable question to
update in place or supersede, an existing home to point at instead of duplicating). List what the gate held back
alongside, so nothing is silently withheld: the needs-record parks, any link-blocked parks, and any personal resource
proposed for dropping, since dropping one is the operator's call and not the sieve's. This in-session review is where
quality is vetted; adjust on feedback.

Show each entry's `sources` and apply `/daim-capture`'s Sources self-check to it: an evidence-backed entry with no
derivation source is not ready for the evidence question below, which asks the operator to check exactly those sources.

**Verify rewritten prose before the review, not at write time.** Most promotions are mechanical: the text moves, its
id changes, `verified` is added, catalogs follow, and a personal link may be substituted or a
personal resource dropped under the audience gate. None of that changes what the entry claims, so the operator's
evidence check below is the whole gate. A promotion that changes the entry's substantive knowledge, or heals a common
entry by carrying changed content into it, is different: the operator would be asked to vouch for prose that does not
exist yet. For each such entry, compose the complete final common version in a scratch file outside the bundle and run
`/daim-capture`'s "Verify the draft" step over it. Then present it in the batch review the way
`/daim-capture`'s "Propose and confirm" step presents an entry that already exists, with its evidence-boundary line and
any unresolved uncertainty. The evidence question below then covers the text that will land. This is the same line the
`generated` rule in the landing step draws: whatever replaces `generated` also gets the verification pass.

After any changes, ask the responsible operator to confirm the batch. That starts the landing below. The evidence
question comes in its step 3, once the audit loop ends, so the operator checks the text that will be published. A
content-changing heal of a common entry that is already verified is the exception: it follows
`/daim-capture`'s "Provenance (every entry)" exception and gets its evidence question here, before the commit.

## Record dispositions

Dispositions the operator confirms are written to the personal entries, so a later run's sieve skips them instead of
re-proposing them every time. This is a personal-bundle write in its own right, and it runs even when nothing is
promoted (a run may only record dispositions):

- Write `promotion: needs-record` on each confirmed needs-record entry, and `promotion: hold` on each held entry. A
  `hold` carries a one-line reason in the entry body: a bare value reads as an unfinished edit, and `daim lint` rejects
  both a blank and an out-of-vocabulary value.
- `daim catalog` the personal bundle if it is `catalogs: generated`, run `daim lint <personal-source>`, then commit,
  and push where the bundle has an `origin`. A disposition-only run ends here; its commit is a valid batch boundary for the next run's change scope.

`never` is `/daim-capture`'s or the operator's to set, never this skill's to infer; the sieve only reports its count.

## Land: move-and-heal, then PR

Promotion is a **move**, not a copy or a supersede. The responsible operator
verifies each included entry before the common-bundle PR. Never push to common
directly. Keep the order below so a failure does not remove a personal entry
before its common change exists:

1. **Prepare both bundles locally, committing neither yet.**
   - *Common branch*: first start a descriptive branch, such as `promote/<YYYY-MM-DD>-<topic>`, in the common checkout
     from the default branch the preflight synchronized. Everything below for common is written on it.
   - *Common*: write each entry at its taxonomy-placed path, shaped per `/daim-capture`'s format spec and reconciliation.
     Where the sweep found a common entry on the same durable question, heal it by identity as `/daim-capture` teaches:
     update that entry in place, carrying the promoted content into it, or supersede it with
     `superseded-by`/`supersedes` when its old state stays retrievable in its own right. A rewritten entry or a
     content-changing heal is written as the version the operator confirmed in the batch review, verbatim; a wording
     change here returns to that review. A new directory gets a one-line description under the H1 of its `index.md`,
     as in `/daim-capture`'s write step, so the generated listing in its parent describes it.

     **Leave `verified` for step 3.** The operator's verification is written after the audit loop ends, so it covers the
     published text. The exception is a content-changing heal of an already verified common entry, which gets its
     fresh event in this commit, beside the existing ones, as the batch review above sets out. A mechanical move or
     verification metadata preserves `generated`: who composed the text does not change because it was reviewed. When
     promotion also makes a substantive change to the entry's knowledge, replace the complete `generated: { by, at }`
     event with the actor who composed that rewrite and the current canonical timestamp. Write that actor exactly as
     `/daim-capture`'s "Provenance (every entry)" rule requires, including its host lookup when the session's model
     version is not exposed; never infer one. Do not change `generated` for an id move, catalog update, or review
     metadata.
   - *Common's `log.md`*: add one milestone line for the promotion batch (its count, and any directory it opened), in
     the same commit as the entries so the PR carries it. Insert the line under the section for today's date, creating
     that section at the top of the log where the date has none. The log is reverse-chronological, so never append
     into an older section; that dates the event wrong for every later reader. Milestone-only as in `/daim-capture`: no
     entry names, ids, or types. The line goes in the bundle the batch lands in, once: the personal deletions are the
     same event, not a second one.
   - *Personal*: stage the deletion of each moved original (no stub stays behind: stubs earn their keep only where an
     external runtime reads by path, which the personal bundle is not). If the deletion empties a directory, remove the
     directory with its `index.md`; `daim catalog` then drops it from its parent's listing.
   - *Heal the whole store*: a promotion changes the entry's id, so a reference to it may sit in any configured local
     file source, not only the two bundles (a federated note's `superseded-by` did once). Enumerate local file sources
     from `daim sources --json` and grep each for the old id and old relative path. Heal the two bundles in place (they
     are this promotion's write); for a hit in any other operator-writable source, propose the edit for the operator to
     apply. The no-argument lint sweep (step 5) resolves lifecycle ids across all sources and catches a missed one.

2. **Lint the written bundles**: `daim lint <common-source>` and `daim lint <personal-source>`, so the healed
   references are checked on each side. Promote commits outside `/daim-capture`'s write step, so firing lint is this
   skill's job. Regenerate catalogs with `daim catalog` where a source is `catalogs: generated`.

3. **Audit, then publish common first.** Commit the common additions on a branch, and have that commit audited before
   anything is pushed. Ask the operator whether an independent audit already covers every entry in the batch since its
   last substantive change. Only a yes skips the audit, and only for a batch whose published content this run left as
   audited: an id move, catalog updates with a new directory's description, the `log.md` milestone line, and the
   `verified` event are bookkeeping and keep the skip. A substituted
   link, a dropped or replaced source or `resource`, a substantive rewrite, or a content-changing heal removes it,
   because the earlier audit did not see the prose, evidence, or targets being published. Otherwise run the audit
   loop in `../daim-capture/references/audit-loop.md` on the branch commit before anything is pushed. When the loop
   ends, continue with the evidence question; the audit result is not that consent.

   Then ask the responsible operator: "Have you checked every proposed entry against its listed `sources` or
   `resource`? For a self-sourced normative or process entry, does it accurately state the intended rule or
   decision?" Record the answer per entry. Only an explicit yes keeps an entry in the common-bundle PR; remove any no
   or unchecked entry from the branch and keep it personal. Add the operator's `verified` event to each verified entry,
   in the list form and with the `<operator-id>` that `/daim-capture`'s "Provenance (every entry)" defines, in one
   last commit after lint, so the event covers the audited text and keeps the factual check when the entry is
   exported or read by another source.

   Then push the branch. Write the PR body from `/daim-capture`'s PR body template
   (`../daim-capture/assets/pr-body.md`): copy it to a scratch file and follow its leading comment, which you delete.
   The template tells the reviewer what decides the review and how to add their own `verified` event without
   replacing the operator's. Then open the PR on the common bundle repo with
   `gh pr create --web --title <title> --body-file <file>` by default, so the operator sees and finishes a form that
   already holds that body; `--web` without `--body-file` opens an empty form and the template never reaches the PR.
   When a browser cannot be used, first check that no PR exists for the branch (`gh pr list --head <branch>`), then
   run the same command without `--web`. After either path, **confirm the PR exists** before touching the personal
   side (`gh pr view <branch> --json url`): a missing PR is a landing failure, not a go-ahead, and the check before and
   after keeps a retry from opening a duplicate. The PR only publishes the change.

   Everything a team reader sees (the common commit message, the PR title, the PR body) names **only the promoted
   entries** (bundle-relative path plus a one-line each), never:
   - the needs-record or parked entries: they stay personal, and are noise to a common-bundle reviewer;
   - a healed or dropped personal reference ("personal plan-issue reference dropped" and the like).

   Naming a personal artifact anywhere a team reader sees it, the commit history included, is the upward reference the
   audience gate exists to prevent, and a merged commit message cannot be corrected.

   If review changes an entry's factual content, listed evidence, `resource`,
   or the stated rule or decision of a self-sourced entry, the responsible
   operator checks the final version before merge and refreshes their
   verification event. Editorial, catalog, and metadata-only changes do not
   need another evidence check.

4. **Then complete the personal move.** Only once the PR is confirmed to exist, commit the personal deletions and
   reference healing as a single commit and push it immediately where the personal bundle has an `origin`. This commit is operator-only, so it may describe its own
   deletion and healing and reference the new common entry (a downward reference). It is also the **durable trail for
   dropped narrative provenance**: move semantics delete the personal copy that carried the entry's upward narrative
   links (a plan reference cannot follow the entry into common), so the commit body lists each dropped entry-to-plan
   link, the same mechanism as triage's drop receipts. Live retrieval degrades to keyword adjacency (the plan chunk
   stays indexed and co-ranks on shared terms); git history is the trail. If common lint, the branch push, or PR
   creation fails, commit and push nothing on the personal side, and restore every tracked personal path this run
   changed, catalogs included (`git -C <personal-path> restore --staged --worktree -- <tracked paths>`), so no promoted
   entry is lost. Delete no untracked file: report the ones
   `git -C <personal-path> status --porcelain --untracked-files=all` lists, such as an `index.md` a catalog run
   created, so the operator can review them; they can stop the next run's preflight until removed or committed. On a
   failure after the PR exists, retain or restore the personal entry so nothing is lost. This only completes the move.
   It does not change `verified` or require another evidence check.

5. **Prove the store set is clean.** Run `daim lint` with no argument: it sweeps every configured source and resolves
   lifecycle ids across the whole store, catching a `superseded-by`/`supersedes` the id change left dangling in any
   source, not just the two bundles.

The promoted entry is absent from live query results only under one condition: `daim` reads local working trees, so the
gap exists only while the common checkout sits on `main` with the PR unmerged. A checkout already on the PR branch sees
the entry; either way it survives in the branch and in git history. Accepted consequence of the PR publication gate;
keep batches small and merges prompt.
