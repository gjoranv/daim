---
name: daim-recall
description: Recall durable technical and project knowledge from daim memory (past decisions, gotchas, module behaviors, and prior art). Use it whenever the user asks what is known, remembered, or documented about a topic, project, or system, even if they do not mention daim or memory, such as "recall", "search memory", "check what we know about X", "what do we know about X", "what do we already know about X", "anything in memory on X", "what's the state of X", "any gotchas before I change/debug X", when catching up on a project after time away, or before starting substantive work. Not for user preferences or behavioral feedback (those stay in runtime memory) or query-log/usage stats.
argument-hint: "[query keywords]"
allowed-tools: Bash
---

Query the `daim` durable-memory surface for knowledge relevant to $ARGUMENTS and report the useful hits. This is the
standalone recall flow; a skill that recalls at session start should embed the same three steps (sync, query, selective
fetch) rather than invent its own.

`daim` is the retrieval CLI; it resolves its own sources, cache, and query log from the user's site config. This skill
hardcodes no paths, repos, or source names.

## Flow

1. **Opportunistic sync.** Run `daim sync` first so cached sources are fresh. It refreshes cached repository files with
   Git and issue mirrors with `gh`, skips sources refreshed within the last hour, and never prompts for credentials. It
   is best-effort: it may be slow and may fail offline or without access. On any failure, note it and continue; `query`
   and `get` work offline against the last successful sync, and report a source that has never been synced.

2. **Query.** Run:

   ```sh
   daim query --caller agent --json <keywords>
   ```

   Set `--caller agent`, so the query log attributes this as an agent invocation. Derive `<keywords>` from $ARGUMENTS,
   or from the current task when embedded at session start: use the distinctive nouns (subsystems, error strings, config
   fields, repo/module names), not filler words. Use several specific terms rather than one broad noun. Partial matches
   still rank (`matched: partial`), so an imprecise term is better than too few terms. Pass `--type <t>` and/or
   `--applies-to <repo>` when the request names a knowledge type or a specific repo. Add `--limit` only when the user
   wants more than the default.

   Recall is task-scoped — it answers only what the keywords asked. When the sub-task pivots (new decision, new stage),
   run a fresh query with the new stage's distinctive nouns.

3. **Read the envelope.** The JSON is an object `{hits, total, groups, returned, fallback, topped_up}` — read `.hits`,
   never a bare array.
   - Each hit carries `id`, `title`, `description`, `type`, `audience`, `role`, `reviewed`, provenance (`sources`, each
     with a `resource` and optionally a `title` and `author`; `resource` at the top level when the entry defers to a
     source of truth), and lifecycle fields (`applies_to`, `superseded_by`, `stale_after`, `generated`, `verified`).
   - `fallback: true` means no entry matched *all* terms, so an OR fallback ran and the hits are weaker. Say so and
     consider refining the terms.
   - `topped_up: true` means the full matches were too few for the page, so OR near-misses were appended after them
     even though `fallback` is false. The page then mixes full hits with `matched: partial` ones; read `matched` per
     hit before treating a late hit as on topic.
   - If `groups > returned`, the list was capped; say so before treating it as complete. Compare against `groups`, not
     `total`: `total` counts every matching chunk, including the siblings collapsed behind a representative, so it
     exceeds `returned` on a complete page whenever grouping folded anything.
   - A hit carrying `sibling_count` represents that many further chunks of the `parent` issue, which matched too. Treat
     it as a signal that the whole issue is on topic, not as one excerpt among many.

4. **Present compact hits first.** List the candidates as `id — title (audience/role, reviewed?)` with the
   one-line `description` and a provenance link (the first `resource` in `sources`). Flag superseded hits
   (`superseded_by` set) and stale ones (`stale_after` in the past) as deprioritized-but-shown. Do not dump full
   entries.

5. **Fetch selectively.** For only the few hits that look genuinely relevant:

   ```sh
   daim get --caller agent <id>
   ```

   Read those, then summarize what actually bears on the task and what to do with it (follow the provenance, apply the
   knowledge, or discard). Keep the token cost proportional to the payoff: a broad recall that surfaces one relevant
   entry should fetch one entry, not ten.

   **Plan-chunk hits.** A hit from a plan source (`role: plans`) is an excerpt of a larger narrative, not a
   self-contained entry. Fetch the chunk first; escalate to reading the full issue (via your plan-reading skill if one
   exists, else `gh`) only when the chunk is central to the task or clearly incomplete without its surrounding context.
   Never escalate for merely-adjacent hits. A high `sibling_count` is the clearest case for escalating: reading the
   `parent` issue once costs less than fetching a dozen of its chunks.

   Hits from a records source (`role: records`) are frozen history — what was decided and why, as of their date; verify
   current state against the living sources they cite before acting on details.

   Treat plan and record hits as pointers to where the answer lives; when a decision hinges on how a mechanism behaves,
   read the primary source it points at before recommending.

## When embedded at session start

Plan-reading, plan-implementing, and plan-creating skills, where installed, should run this same flow (sync, query with
task keywords, selective fetch) after establishing the task and before doing the work. Keep the goal narrow there:
surface prior decisions, gotchas, and pointers that change the session's course. Report hits that changed or confirmed
the plan, and stay silent when nothing relevant returns.
