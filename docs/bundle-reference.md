# Bundle reference

The agent skills apply the bundle format and run its maintenance commands for
you, including updating catalogs and linting changes. Use this reference when
reviewing agent output, making a deliberate manual edit, or troubleshooting a
lint finding. For everyday workflows, see [Working with bundles](bundles.md).

## The bundle contract

Bundles follow [Open Knowledge Format
(OKF)](https://github.com/GoogleCloudPlatform/open-knowledge-format/blob/main/SPEC.md)
v0.2 conventions: one concept per file, YAML frontmatter, and structural
`index.md` and `log.md` files. daim layers its authoring contract on top.

The first bundle created with `daim init` carries that writing contract. It
starts with four files:

- `index.md`, with the format specification;
- `daim.yaml`, with daim's complete local entry-type vocabulary;
- `routing-taxonomy.md`, which says what earns an entry and where it belongs;
- `log.md`, ready for bundle-level milestones.

The root `index.md` contains only OKF's `okf_version` declaration. daim-specific
bundle metadata, including the entry-type vocabulary, lives in `daim.yaml`.
Managed bundles currently use OKF version `"0.2"`. Lint rejects a missing,
malformed, or unsupported declaration. Entries do not declare their own
version. Upgrade daim before you migrate a bundle to a newer format and bump its
declaration.

Each managed bundle declares its own format version, so bundles in one setup may
use different supported versions. daim searches newer or unsupported bundles on
a best-effort basis but does not author them.

The routing taxonomy and the format specification in the contract-bearing
bundle form the shared contract for changes across your bundles.

`daim init` creates starting files and does not replace them later. Existing
bundles therefore do not receive future template changes automatically.

A daim setup has one readable copy of the shared contract. A solo setup with
only a personal bundle is complete, and the contract lives in that bundle. In a
team setup the contract normally lives in the common bundle that every member
can read. If several bundles are equally wide, choose the one all members share
and keep the contract files there; the skills find the routing taxonomy by
query wherever it is. Equally wide bundles whose readers are different people
are separate setups, each with its own contract. Your daim configuration
declares each bundle's location and audience.

When a readable contract already exists, create another bundle without copying
it:

```sh
daim init --defer-contract ~/git/you/another-bundle
```

This creates `index.md`, `daim.yaml`, and `log.md`, but omits the routing
taxonomy and the embedded format specification. The new bundle still declares
its own complete `entry_types` vocabulary in `daim.yaml`. If a personal setup
later joins or creates a common bundle, move or merge the shared contract into
the common bundle and retire the personal copy. When joining a setup that
already has a contract, propose your local edits to the retiring copy into the
shared contract, or drop them; never keep them as a second live copy.
Afterward, `daim lint` reports `supersedes` or `superseded-by` references that
still use an entry's previous source name or path.

## Entry format

Each entry is one Markdown file for one durable concept. For example:

```markdown
---
type: gotcha
title: Retry budgets include connection failures
description: Connection failures consume the same retry budget as responses.
applies-to: [owner/service]
sources:
  - resource: https://github.com/owner/service/pull/123
generated:
  by: human:you
  at: 2026-08-27T09:00:00Z
---

Connection failures consume the request retry budget. Account for them when
setting the maximum number of attempts.
```

`generated.by` uses an [actor identifier](#actors) for the person, agent, tool,
or process that composed the entry.

The title belongs in frontmatter, so the body does not start with an H1. Use
plain Markdown links rather than wikilinks.

The path becomes part of the entry ID. If the file above is
`network/retry-budget.md` in a source named `personal`, its ID is
`personal:network/retry-budget.md`.

## Entry types

Every managed bundle declares its complete type vocabulary as `entry_types` in
its root `daim.yaml`. `daim init` starts with these types:

| Type | Use it for |
| --- | --- |
| `decision` | A decision and its rationale. |
| `gotcha` | A surprising behavior or trap. |
| `module-behavior` | How a component behaves. |
| `failed-approach` | Something tried that did not work, and why. |
| `pointer` | Context for an external source of truth. |
| `process` | A recurring task or workflow. |
| `reference` | Stable factual information organized for lookup rather than a decision, behavior, or procedure. |

You may edit this vocabulary. Its schema is a single required `entry_types`
sequence of unique, non-empty strings. Each bundle owns its complete list, so
two bundles can enforce different types. A `pointer` is special: it must
declare a non-empty `resource`, and no other entry type may declare that field.

## Frontmatter fields

Every entry has frontmatter with `type` and `generated`. Add other fields when
they carry useful meaning. Write every timestamp value in RFC 3339 format with
an explicit UTC offset. `generated.at`, every `verified.at`, and `stale_after`
are instants, not dates. Timestamps follow the change: a meaningful content
change updates `generated.at`, while an editorial, title, cross-link-only,
catalog, or metadata-only change updates neither `generated.at` nor any
`verified.at`. An entry with human verification must keep its newest human
`verified.at` at or after `generated.at`; `process:` events do not count.

| Field | When | Use it for |
| --- | --- | --- |
| `type` | Every entry (required) | The entry type. |
| `title` | Every entry (recommended) | A short title for queries and catalogs. |
| `description` | Every entry (recommended) | A one-line summary for compact results. |
| `applies-to` | Repository-scoped entries | Owner-qualified repositories the entry describes, optionally with a `:path`. |
| `resource` | `pointer` entries (required) | The source of truth for the pointer. |
| `sources` | Entries derived from other artifacts | Durable artifacts from which the knowledge was derived. |
| `generated` | Every entry (required) | `{ by, at }` for who composed the content and when it last changed meaningfully. |
| `verified` | When recording verification or provenance | One or more `{ by, at }` events; see below. |
| `supersedes` | When replacing entries | One or more entry IDs that this entry replaces. |
| `superseded-by` | When replaced by another entry | The entry ID that replaced this entry. |
| `stale_after` | When knowledge has a known expiry | The RFC 3339 instant on or after which the entry is stale. |
| `promotion` | When overriding normal eligibility | An exception to normal promotion eligibility. |

### Actors

An actor identifies the person, agent, tool, or automated process responsible
for a recorded action. Actor identifiers appear in three fields:

| Field | What the actor identifies |
| --- | --- |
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

A person's `human:<id>` is their GitHub username. The capture and promote
skills look it up with `gh api user`, so check that `gh` is signed in as you.

### Verification

`verified` distinguishes human factual verification from automated provenance.
A `human:` event records a factual check, not authorship or publication
approval. For an evidence-backed entry, the verifier checks the content against
its evidence. For a self-sourced normative or process entry, the verifier
confirms that it accurately states the intended rule or decision. Pull-request
approval or merge alone does not add an event.

A `process:` event records that automation, such as a migration, handled the
entry; it does not make the entry reviewed.

With one event, `verified` may contain the mapping directly. When another person
independently verifies the entry, change it to a list and retain the earlier
event:

```yaml
verified:
  - by: human:you
    at: 2026-08-27T09:00:00Z
  - by: human:reviewer
    at: 2026-08-28T10:00:00Z
```

### Sources and resources

`resource` and `sources` have different jobs. A pointer's `resource` is the
source of truth it sends you to. `sources` lists the durable artifacts from
which an entry's knowledge was derived. A PR, issue, or document that led to the
knowledge belongs in `sources`. A link to code or a system that the entry
describes belongs beside the relevant claim in the body, while `applies-to`
records which repositories the entry describes. Prefer evidence that will
remain readable for as long as the entry.

If you add or edit an entry yourself, run `daim sources` to find the bundle's
configured source name, then use it in these commands:

```sh
daim catalog <source-name>
daim lint <source-name>
```

## Lifecycle and promotion fields

Update an entry in place when it still answers the same durable question and
should contain the current answer. Update `generated.at` with the content.

Create a replacement when the old entry remains useful history in its own right.
Set `supersedes` on the replacement and `superseded-by` on the old entry. When a
replacement in a wider bundle supersedes a more private entry, such as a common
entry replacing a personal one, set only `superseded-by` on the private entry:
references never point from a wider audience to a more private one, as the
routing taxonomy's provenance rules require. The old entry remains retrievable
but ranks below current knowledge.

Use `stale_after` when the knowledge has a known expiry instant and no
replacement. Write it as an RFC 3339 timestamp with an explicit UTC offset. It
becomes stale at that exact instant. A stale entry remains retrievable at a
lower rank. Correct a claim that was never true in place, or remove it if it
has no durable value; superseding it would imply that it was once valid.

An absent `promotion` field means that a personal entry is eligible for review
and promotion. Add a disposition only for an exception:

| Value | Meaning |
| --- | --- |
| `never` | The operator has placed the entry outside promotion scope. |
| `hold` | The operator chose not to promote it now; explain why in the body. |
| `needs-record` | Its load-bearing evidence is not readable by the destination audience. |

A blank or unknown value is a lint error. There is no `daim promote` CLI
command; use the [sharing workflow](bundles.md#share-selected-knowledge).

## Catalogs and history

For a bundle configured with `catalogs: generated`, regenerate its catalogs
after adding, moving, or deleting entries:

```sh
daim catalog <source-name>
```

The command maintains two catalog sections in each `index.md` it manages,
creating missing `index.md` files and sections:

- `## Entries` lists the directory's own entries.
- `## Subdirectories` lists the child directories that hold entries, at any
  depth. It comes before `## Entries`, and it appears in the root's `index.md`
  as well, so a reader can reach every entry from the root one level at a time.
  A directory with no such child has no listing.

A subdirectory's description in that listing is the first paragraph under the
H1 of its own `index.md`. When you create a directory, add a one-line
description there, then run `daim catalog` again; the parent's listing picks it
up.

To see whether the committed catalogs are current without changing anything,
add `--check`. It lists each `index.md` that regeneration would change and
exits non-zero while any is out of date. Without a source name, `--check`
covers every bundle with generated catalogs. `daim lint` runs the same check.

Everything from a `## Entries` or `## Subdirectories` heading through the next
H1 or H2 is machine-owned. Put introductions, directory descriptions, and other
hand-written content outside those sections. `index.md` and `log.md` are structural files and
do not appear as query entries.

Use `log.md` for batch-level milestones such as a promotion or structural move,
in reverse chronological date sections. Keep entry-level history in Git and in
the lifecycle fields on the entries themselves.

## Lint and troubleshoot

Regenerate generated catalogs first, then validate the bundle you changed:

```sh
daim catalog <source-name>
daim lint <source-name>
```

Even when you name one bundle, lint requires every configured source to be
available so it can check entry IDs in `supersedes` and `superseded-by`, which
may point to another source.

Bundle lint checks the local type vocabulary in `daim.yaml`, the root OKF
version, frontmatter, pointer and promotion rules, repository applicability,
body and relative links, generated catalogs, strict root-`index.md` and `log.md`
conventions, and references in `supersedes` and `superseded-by`. It warns on a
noncanonical timestamp in a managed bundle. It rejects an inline Markdown link
whose `[label](target)` is split across two lines, naming the file and line,
because Obsidian and IntelliJ do not render such a link; reference-style links
are unaffected. It rejects a human-verified entry whose newest human
`verified.at` is earlier than `generated.at`, since the verification no longer
covers the content; `process:` events do not count, and the check runs only
when the timestamps involved are canonical.

The optional
[`ephemeral_links`](../config.example.yaml) setting also warns when a provenance
link matches a configured short-lived surface. Matching ignores case and can
occur anywhere in the URL. `*` matches any number of characters, including `/`.
Everything else is matched as written. Use `*` to describe a URL shape with
changing segments, rather than a broad host or path. Empty and wildcard-only
patterns are rejected.

A present agent or tool name in `generated.by` warns when it omits a version;
`human:` and `process:` actors are exempt.

After moving or promoting entries, check every configured source:

```sh
daim lint
```

With no source name, `daim lint` runs the bundle checks above on every configured
bundle. Across all sources, it also verifies that any entry IDs in `supersedes`
and `superseded-by` still point to entries that exist.

Every lint finding, including a warning, produces a non-zero exit. Lint is a
mechanical authoring gate. It cannot decide whether an entry captures one useful
concept, whether every source is genuinely durable, or which bundle should carry
the shared contract.
