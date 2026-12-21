# Retrieval

Most retrieval starts by asking your agent, for example, "Check what we know
about retry budgets." The `daim-recall` skill searches your configured sources
and selectively reads the entries that matter. `daim query` and `daim get` are
the commands beneath that workflow, and you can use them directly too.

## Search and fetch knowledge

```sh
daim query retry budget
daim get personal:network/retry-budget.md
```

daim reports unavailable sources and rejected documentation files while returning
safe entries from usable sources. It fails when no source is usable; a ready
empty source can return no hits successfully. Use `daim sources` to inspect
availability and follow each repair hint.

`daim sync` refreshes configured repository-file snapshots and optional issue
mirrors. It does not update local checkouts. Query
and get never fetch; local files and usable caches remain readable offline.
See [refresh and repair](sources.md#refresh-and-repair-caches) for freshness,
force refresh, and the first-sync transition from prerelease issue caches.

Read the complete entry with `daim get <id>` after a result looks useful. The
query list deliberately omits file paths and issue URLs, while `get` includes the
entry's location, frontmatter, and provenance.

## Narrow or broaden a query

Start with a few task-specific keywords. Add filters when you know the kind of
knowledge or repository you need:

| Flag | Use |
| --- | --- |
| `--type <type>` | Show one entry type. |
| `--applies-to <repo>` | Show entries whose declared applicability contains the value. |
| `--limit <n>` | Return at most this many results. The default is 20; use `0` for all. |
| `--include-prefs` | Include runtime preference and feedback entries, which are hidden by default. |
| `--ungrouped` | List every matching chunk from a plan issue separately. |

A query without keywords browses all entries that pass its filters. To widen a
search, remove a restrictive filter or use fewer, more distinctive keywords.

## Read query results

Human output is a compact scan list. A hit has a title, an optional description,
and a details line with the id and classification:

```
Retry budgets include connection failures
  Connection failures consume the same retry budget as responses.
  personal:network/retry-budget.md · gotcha · operator/bundle · applies-to owner/service
```

The description comes from the entry when available. Otherwise, daim derives one
from the first line of body prose, skipping Markdown structure. An entry with no
usable prose has no description line.

### Grouped plan results and result limits

By default, matching chunks from one plan issue are grouped behind the
highest-ranked chunk. Its details line ends with `+N more chunks in this issue`.
This makes room for other documents in the result page. Use `--ungrouped` when
you need to inspect every matching plan chunk; file entries are never grouped.

When a page is capped, its footer says `showing N of M`, where `M` is the number
of groups. Raising `--limit` can reveal more groups, but it cannot reveal chunks
already folded behind a representative.

If too few entries match every term to fill the requested page, daim may append
near-misses after the full matches and marks those hits `(partial)`. If no entry
matches every term, it instead announces an all-partial, any-term fallback above
the list.

`(reviewed)` and `(unreviewed)` are explained in [Review status](#review-status).
Review-status marks trail the title.

When output goes to a terminal and `NO_COLOR` is unset or empty, daim styles the
title, details line, and markers. Piped, redirected, and non-empty `NO_COLOR`
output is plain text.

## Use retrieval from agents and scripts

```sh
daim query --caller agent --json retry budget
daim get --caller agent --json personal:network/retry-budget.md
```

Use `--json` when another program or agent will read the result. JSON output is
never styled. Each hit has its canonical `id`, title, classification, review
status, match completeness, location, and available lifecycle and provenance
data. `matched` is `full` when every query term matched, otherwise `partial`.

The query response is an object with:

- `hits`: the returned entries;
- `returned`: number of entries in this page;
- `groups`: number of result groups before the limit;
- `total`: every matching chunk, including grouped siblings;
- `fallback`: whether no full match existed and daim widened the search;
- `topped_up`: whether partial near-misses fill the returned page after full
  matches.

Grouped plan hits include `sibling_count` and `parent`. A high sibling count is
a signal to read the full plan rather than fetch its chunks one by one.

`daim-recall` sets `--caller agent` automatically. Custom agent skills and
integrations must set it themselves, or set `DAIM_CALLER=agent`; direct
interactive use defaults to `human`. The value records who made the request in
the local query log. Set `--purpose diagnostic` for a query or fetch that tests
daim itself. It remains in the history but does not affect recall frequency.

## How matching and ranking work

Matching starts with entries that contain every query term. Terms are stemmed,
so related English forms match, and substring matches allow useful prefixes.
Title and contiguous-phrase matches receive extra weight. Repetition and long
documents are normalized so verbose text does not win merely by using a term
many times.

When strict matches do not fill the page, daim may add partial matches that
contain distinctive query terms. They appear below full matches and carry a
`partial` marker. If nothing matches every term, daim uses an OR fallback and
announces it in both human and JSON output.

After text relevance, daim accounts for knowledge quality and source role:

- superseded and stale entries are demoted but remain retrievable;
- reviewed entries are preferred;
- curated bundles are preferred over less durable sources;
- personal and common bundles rank ahead of plans and staging material.

Raw scores are not displayed. Full and partial matches use different scoring
passes, so one number would not be comparable across the complete result list.
The order and the full/partial marker carry the useful signal.

## Review status

Human results show `(reviewed)` or `(unreviewed)` only when an entry differs from
what its source class normally implies. This keeps the markers focused on
exceptions.

See [Review status](sources.md#understand-review-status) for the normal status of
each source class. A marker changes the entry's review signal, not its role: a
reviewed plan remains working material, and an unreviewed bundle entry remains
durable knowledge that has not received a human verification event.

## Inspect retrieval history and recall frequency

Queries and fetches are appended to
`~/.local/state/daim/queries.jsonl` by default. Set `query_log` in your
configuration to use another location. The local JSONL history records the
caller, purpose, query or fetched id, returned ids, result counts, and whether
matching widened. It is local state, not part of a knowledge bundle. Inspect it
with your normal JSONL tooling when you need the raw history.

Use `daim recalls` to rank entries by how often recall-purpose queries returned
them:

```sh
daim recalls
daim recalls --source personal --limit 10
```

The command reports the entry id, count, and last recall time. It ignores
diagnostic queries and fetches, reads the log without checking that every
recorded id still exists, and does not add a log record of its own.
