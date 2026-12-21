---
name: daim-audit
description: Audit new, modified, promoted, renamed, or healed daim bundle entries and frozen team records for semantic accuracy, factual support, provenance, routing, retrieval, language, and compliance with their live contracts. Use when the user asks to audit or re-audit daim entries, bundle commits, pull requests, staging dispositions, or records. Read-only by default. Not for capturing or promoting knowledge.
---

# Daim Audit

Review landed or proposed durable knowledge without becoming a second source of format or routing policy. The
deployment's live contracts decide what is valid; this skill defines how to audit it.

## Resolve scope and contracts

1. Establish the exact target: store, commit or range, working-tree diff, pull request, or named files. Distinguish new
   capture, healing, rename, promotion, direct common capture, staging disposition, and frozen-record mutation.
2. Honor explicit exclusions such as "facts already checked" or "ignore `verified` events". State them in the report and
   do not silently broaden or narrow them.
3. Run `daim sources --json` to discover configured stores. Select by `audience` and `role`, not by remembered source
   names or paths. If the user supplied a checkout or said it is current, use that checkout as scoped.
4. Find the contract-bearing bundle, the configured bundle whose root contains `routing-taxonomy.md`. Read its complete
   root `index.md` and routing taxonomy. Read the target store's root `index.md` and `daim.yaml`; for records, read the
   records store's own `index.md`. Re-read any contract changed by the audited diff.
5. Use the architecture or design document only to resolve an ambiguity the operational contracts do not settle. Report
   the conflict rather than choosing a convenient rule.

Do not copy the live field tables, routing rows, or record format into this skill. Audit against the versions just
read.

## Inspect the change

- Record the target worktree's initial status before running diagnostics. Do not switch branches to inspect a pull
  request; use `gh pr diff`, `gh api`, or `git show` against the requested revision.
- Compare before and after for every modified or renamed entry. For healing, determine whether the durable question and
  retrieval identity stayed the same before judging update-in-place, rename, deletion, or supersede behavior.
- Read adjacent entries, catalogs, logs, and source artifacts only where needed to evaluate routing, duplication, links,
  lifecycle, or evidence.
- Leave unrelated user changes untouched.

## Audit each entry semantically

Treat formatting as the floor, not the audit.

- State internally the concrete question a later session would ask and how the answer changes its action. If the entry
  has no retrieval value, flag it.
- Check that filename, title, description, and body represent one knowledge identity. The title and description must be
  accurate and useful when returned without the body.
- Lead descriptions with the behavior, decision, or constraint the reader can use. Keep provenance in `sources` or the
  body unless attribution is necessary to preserve an evidence boundary. Flag unnecessary provenance-led wording as
  optional editorial feedback.
- Check one concept per file. Split only when the parts answer independently useful questions; length alone is not a
  reason to split.
- Apply the format spec's "What the code already says" rule to each statement, so the entry keeps what the code does
  not tell.
- Check whether the content belongs in a bundle entry, an existing repo doc, a frozen record, an instruction file,
  runtime memory, or nowhere. Apply routing and `applies-to` by aboutness, not by the repository where evidence happened
  to arise.
- Read as a cold reader: an agent or engineer meeting this knowledge for the first time, who needs plain, natural
  language with exact technical terms, identifiers, commands, and conditions kept. Flag unexplained names,
  session-local shorthand, dangling pronouns, awkward generated prose, and qualifications that appear only after a
  stronger title or description.
- Distinguish what was proven, observed, inferred, and left unknown. An entry must not generalize a local example, happy
  path, provider behavior, duration, quantity, mechanism, or future guarantee beyond its evidence.
- Check timestamps and lifecycle fields against the kind of change under the live correction rules. Editorial and
  metadata edits must not masquerade as substantive regeneration, and substantive changes must not retain stale
  verification.

## Check facts and evidence

Fact-check by default unless the user excludes it.

- Open every derivation artifact needed to establish the claims. For GitHub artifacts, use `gh`; inspect code at the
  cited revision rather than relying on a PR summary or approval.
- Prefer primary specifications and official documentation for external-system behavior. Separate
  documentation-backed behavior from behavior exercised in a run or test.
- A test proves the asserted case, not every adjacent runtime path. A successful apply proves what it exercised, not an
  untried future reader, failure, retry, or bypass.
- Check that `sources` contains derivation rather than the described code or a receipt for every claim. Prefer one
  source; additional sources must represent genuinely different derivation artifacts. Apply the live allowance for a
  pinned capture-time code anchor.
- Check source titles against their targets. A title must not imply that an untested path was verified or explain code
  behavior that belongs in the body.
- Reject ephemeral provenance. A body link used as historical evidence should be pinned; a branch link is appropriate
  only when it deliberately means the current implementation.
- Check audience readability and provenance direction for every source, body link, lifecycle pointer, catalog line, and
  log entry.

When fact-checking is excluded, still audit whether the prose accurately describes its claimed evidence boundary and
does not overstate what the listed artifacts purport to establish.

## Check links, identity, and retrieval

- Apply the live link rule in both directions. Add a link for a prerequisite, exception, contrast, or companion
  procedure needed to use the entry safely; relatedness alone is insufficient. Require a reciprocal link only when it
  independently helps readers of the other entry.
- Validate local targets and plain Markdown syntax. Check that a rename healed every catalog and necessary inbound link.
- Query new and renamed entries with obvious user terms:

  ```text
  daim query --caller agent --purpose diagnostic --json <terms>
  ```

  Read `.hits`; do not infer success from exit status. Diagnostic queries must not count as genuine recalls.

## Run mechanical checks

1. Run `daim lint <source>` for the affected managed source. A committed capture that fails lint is both an entry
   finding and evidence that its writing workflow did not enforce its pre-commit check.
2. If the source's catalog mode is generated, run `daim catalog --check <source>`. It writes nothing, so it also runs
   on a checkout whose catalogs carry uncommitted edits. Each `index.md` it names is a stale catalog and a finding.
3. Confirm the worktree matches its initial state after diagnostics.

## Apply store-specific checks

- Personal bundle: apply its live deltas, including its unreviewed status and verification-field convention.
- Common bundle: apply its audience, provenance, publication, and verification rules. Promotion and direct capture have
  different histories but reach the same common-layer trust boundary.
- Records: audit against the records store's `index.md`, including what may change after a record has landed.
- Staging or triage: when explicitly in scope, verify disposition arithmetic, untouched preference-kind files, ownership
  boundaries, and the live stub or drop contract. Do not infer this scope from an ordinary bundle audit.
- Bundle logs: apply the log's own header. A milestone describes event class, scale, and trigger, not filenames, types,
  or entry-by-entry narration.

## Report

Report findings first, ordered by severity. Weigh each finding by its impact, not its category: set the cost against
how many entries it touches, how many readers would act on the wrong content, and how hard the damage is to undo once
the entry has been read or promoted. A stale figure in one personal entry is minor; a wrong mechanism in a common entry
that other entries link to is serious. State that scale in the finding so the reader can check the weighting. For each
finding provide:

- severity;
- entry id or exact file and location;
- the violated rule or unsupported claim;
- the evidence links it rests on, and its impact;
- the fix, stated as below.

State the exact edit for a mechanical correction (a number, identifier, link, frontmatter field, or catalog, including a
version boundary checked against its evidence) or for a plain-language rewrite of a specific sentence. For a change to
what an entry claims, its scope, or its structure, state what the fix must achieve, such as a narrower claim, a split,
or a different route, and leave the wording to the session that writes the entry, which owns its text and its
verification passes.

Separate definite findings from judgment calls and language polish. Give polish as exact rewrites that change no claim,
scope, or evidence. A rewrite that would change one is a finding, not polish. The writing session applies any exact
edit this audit supplies, polish or a finding's fix such as a corrected source link, without a re-audit, so check
each exact fix against the evidence before giving it. Suggest polish only when the audit also has findings or decisions; a clean audit stays clean without it.
Escalate identity, split, routing, and supersede disputes when the live contract does not decide them. Do not hide a
factual error inside stylistic feedback.

Then list checks that passed, audit exclusions, checks that could not run, and whether diagnostics left the worktree
unchanged. A clean audit says so plainly.

### Handoff prompt

When one of the operator's sessions made the change, such as a capture, triage, or promote session waiting on this
audit, end the report with a prompt the operator pastes into that session. Precede it with one line telling the
operator to do so, and print it between plain-text fences, marked as below, with this session's name where the host
exposes one. The prompt stands on its own, since the receiving session has not seen this report:

````text
Paste the prompt below into the session that made <target>.

```
---BEGIN PROMPT---
[Generated by: <this session's name> | To: <the session that made the change, if known; else the capture session>]

daim-audit of <store>, <commit, range, or PR>: <clean | N findings to fix, M decisions for the operator>.

Fix in this session, through the flow that made the change:
1. <entry id or file:line>: <what is wrong, in one line>. Evidence: <links supporting the fix>. Fix: <the exact
   edit, or what the fix must achieve>.

Needs the operator's decision before any edit:
- <entry id>: <the question and the options>. Evidence: <links the decision depends on>.

Polish to apply without a re-audit:
- <entry id or file:line>: <the exact rewrite>.

Then rerun lint. The exact edits above need no re-audit; any other change gets the re-audit the writing session's
audit loop requires before pushing or publishing.
---END PROMPT---
```
````

Keep the prompt to what the receiving session acts on. Passed checks, scope, exclusions, and the reasoning behind each
finding stay in the report. Each finding and decision carries the evidence links it rests on, because the receiving
session re-verifies a changed claim against them instead of taking the audit's word, and each fix is given as the report
states it. Include only definite findings in the fix list, and in the decision list only questions the operator alone
can answer: a fact only they know, a choice of evidence or audience, a route or publication choice, or a plan or record
edit. Where the live contract or a fix that narrows or removes the claim settles a question, give that fix instead. Give
polish its own section of exact rewrites. Omit an empty section.

A default check of this skill that could not run makes the audit not clean. Put it in the decision list, because the
operator decides whether to fix the cause, run the check elsewhere, or accept the gap. Checks the operator excluded
are not gaps; the report records them.

A clean audit needs no prompt envelope. End the report with one line for the operator to paste, naming the target
and the audited commit, so the result is tied to exactly what was checked:

```text
daim-audit clean: <store or PR> at <short commit> (<scope, when narrower than the commit>).
```

When this skill runs as a subagent for the session that made the change, that session receives its result
directly, so end with the prompt body or the clean line as your final message, without the paste instruction or the
prompt markers.

When someone else made the change, such as a colleague's pull request, no session of the operator's is waiting for
it, so end without a prompt. Report a clean audit plainly. For findings, end with a draft pull-request review comment
that holds the fixes and decisions under the same evidence and wording rules, and post it only with the operator's
approval.

## Read-only and re-audit contract

- Audit read-only by default. Do not edit, commit, push, comment, open an issue, or open a pull request without explicit
  operator approval.
- Fixes belong to the session that made the change, which owns its write and publication flow, so hand them over with
  the handoff block. Apply a fix in this session only when the operator explicitly asks; then apply only the approved
  fixes, follow the target store's live write and publication policy, and use the dedicated commit or pull-request
  skill where applicable rather than duplicating its procedure here.
- Re-run all checks affected by a fix. During a re-audit, verify the prior remedies and report independently material
  new findings, but do not create an endless sequence of subjective wording refinements.
- Tool defects or missing enforcement are separate from entry findings. Propose an issue on the tool repository with the
  appropriate severity, but create it only when authorized.
