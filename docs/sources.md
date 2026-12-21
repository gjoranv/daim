# Configure sources

Start with a personal bundle, then add only the knowledge you want daim to
search. A useful setup grows in this order:

1. personal bundle
2. existing notes and documentation
3. built-in agent memory as staging
4. common bundle for reviewed team knowledge
5. optional GitHub plan issues
6. optional cached copies of repositories you do not keep checked out

The examples below build one configuration in `~/.config/daim/config.yaml`.
To use another file, set `DAIM_CONFIG` or pass `--config`, which takes
precedence. Configuration is strict: unknown fields and incompatible options
are errors. See [`config.example.yaml`](../config.example.yaml) for every
configuration field and its constraints.

After adding any source, [verify the setup](#verify-the-setup) with `daim
sources`. Run `daim sync` first if the source is cached: GitHub issues or
repository files.

## Start with a personal bundle

Create the bundle and keep it in a Git repository you control:

```sh
daim init ~/git/you/daim-personal
```

Give the bundle's local checkout a name under `checkouts`, then use that name in
the source definition:

```yaml
checkouts:
  personal-bundle: ~/git/you/daim-personal

sources:
  - name: personal
    audience: operator
    role: bundle
    checkout: personal-bundle
    catalogs: generated
```

This is the default destination for captured knowledge and is intended for the
operator's private use. Claims should be validated before they enter the
bundle. The capture workflow checks living statements against current sources
and asks the operator to approve proposed changes before writing. This is
capture validation, not the separate human evidence check recorded during
promotion to a common bundle.

Keep the directory in a repository that only you can access; `audience`
describes the intended readers but does not enforce access.

## Search existing notes and documentation

If your notes or documentation live in a Git repository, add the repository as
a named checkout and configure a source for it:

```yaml
checkouts:
  notes: ~/git/notes

sources:
  - name: notes
    audience: operator
    role: docs
    checkout: notes
```

The directory may contain mixed content. daim ignores non-Markdown files and
searches the Markdown files that belong to the source.

Entries of a `docs` source must be regular files. A symlinked Markdown file is
rejected: recall skips it with a hint, while `daim sources` and `daim lint`
report the source as an error until you replace the link with a regular file or
exclude it. See [Enforce the scope when
reading](source-reference.md#enforce-the-scope-when-reading) for the complete
rules.

For notes outside a repository, use a direct path instead:

```yaml
  - name: notes
    audience: operator
    role: docs
    path: ~/notes
```

`audience` tells readers and agent workflows how widely the material may be
reused. Shared or public knowledge must not depend on a source its readers
cannot access. Keep private notes at `operator`, use `team` for documentation
shared with a team, and use `world` only for public documentation. daim reads
these files where they already live and does not manage their format.

Documentation sources are considered reviewed by default, regardless of their
audience. If that is not true for an entire source, see [Understand review
status](#understand-review-status) for how to override the default.

Use `role: docs` for living material such as guides, runbooks, and reference
notes. It represents current guidance that can change as its subject changes.
Use `role: records` instead for immutable accounts of finished work, such as
architecture decisions or postmortems. Agent workflows preserve records as
historical evidence and check current sources before acting on their claims.

If you keep a separate notes tree for each project, a glob configures them
together while including each project directory's name in the entry IDs:

```yaml
  - name: project-notes
    audience: operator
    role: docs
    glob: ~/notes/projects/*
```

For example, `~/notes/projects/daim/decisions.md` becomes
`project-notes:daim/decisions.md`, while
`~/notes/projects/acme/decisions.md` becomes
`project-notes:acme/decisions.md`. Use a glob only when every matched tree has
the same audience and review status. Otherwise, configure them as separate
sources.

## Add built-in agent memory as staging

If an agent stores its own Markdown memory, add that memory as an operator-only
staging source. `daim query` then searches it alongside your other configured
sources. For Claude Code's per-project memory directories:

```yaml
  - name: agent-memory
    audience: operator
    role: staging
    glob: ~/.claude/projects/*/memory
    attribution: claude-project
    exclude:
      - "CLAUDE.md"
      - "CLAUDE.local.md"
      - "CLAUDE.*.md"
      - "MEMORY.md"
      - "README.md"
```

For a glob source, `attribution` controls the project label included in entry
IDs. The default, `basename`, uses each matched directory's name.
`claude-project` instead derives the label from Claude Code's project directory
or memory symlink.

For another agent, replace the `glob` with the location where that agent keeps
independently editable Markdown memory. Use `path` when it has one memory tree.
Codex memory is generated and managed by Codex, so do not configure
`~/.codex/memories` as a staging source. Its files are not currently compatible
with `daim-triage`.

Staging makes agent memory searchable, but its unreviewed entries normally rank
below reviewed results.

The [`daim-triage`](../skills/daim-triage/SKILL.md) skill classifies staged
entries and preserves only durable technical or project knowledge in the
personal bundle. Preserved knowledge can then be recalled through daim from any
project and considered for promotion to a common bundle. Other entries may
remain in agent memory, be routed elsewhere, or be dropped.

Before changing the bundle or agent memory, triage shows the complete proposed
bundle entries and what will happen to every other item as one batch for
confirmation. It then changes only the staging files approved in that sweep and
leaves unrelated agent-memory changes alone.

Adding the source is read-only. When triage migrates an entry, it replaces the
original memory file with a compact stub. The stub retains the daim ID and links
it to the local bundle entry for navigation. See [Agent
skills](../skills/README.md#sharing-and-migration) for more about migration.

> **Warning:** Triage modifies your agent memory. Each migrated entry becomes a
> stub pointing to the personal bundle, where its full content now lives. If the
> bundle becomes unavailable, those stubs no longer lead to the migrated content.
> Keep the bundle available, or restore the full entries in their original
> locations before removing it.

Triage also checks staging wiki-links. Links to a migrated entry are changed to
a normal Markdown link whose text is the daim ID and whose target is the entry's
local file URI. Unknown links are shown to you for a decision rather than
guessed.

## Add a common bundle

When a team has a shared bundle, clone it locally. Add the common bundle to the
configuration you started above:

```yaml
checkouts:
  personal-bundle: ~/git/you/daim-personal
  common-bundle: ~/git/your-org/your-common-bundle

sources:
  - name: personal
    audience: operator
    role: bundle
    checkout: personal-bundle
    catalogs: generated

  - name: common
    audience: team
    role: bundle
    checkout: common-bundle
    catalogs: generated
```

The common bundle holds knowledge that the team can use. Before promotion or
direct common capture, the responsible operator checks each included entry
against its evidence and records that factual verification. Keep private or
unchecked material in the personal bundle. See [Working with bundles](bundles.md)
before creating a common bundle or moving the [shared bundle
contract](bundle-reference.md#the-bundle-contract) into it.

If you only need to read a common bundle, you can [read it from a
cache](#read-repository-files-from-a-cache) instead of keeping a checkout. A
cached bundle is read-only, so promotion and direct common capture need a local
checkout.

## Add GitHub plan issues

GitHub issue mirrors are optional. Add only repositories whose issues are
dedicated to work narratives such as plans, decisions, and progress logs.
General issue trackers that mix in bug reports, feature requests, or support
questions add noise to recall. For example:

```yaml
  - name: plans
    audience: team
    role: plans
    repo: github.com/your-org/your-plans
    state: all
```

`repo` alone selects the repository's issues. The `owner/name` shorthand is also
accepted, and both spellings resolve the same issue IDs.

`state` selects which issues daim mirrors: `open`, `closed`, or `all`. The
default is `all`, so omitting it mirrors both open and closed issues.

Choose `audience` based on who may read the repository: `operator` for a private
personal repository, `team` for one shared with a team, or `world` for a public
repository.

By default, plan chunks remain unreviewed whether their issue is open or closed.
Capture a durable conclusion in a reviewed bundle entry or record instead of
treating plan authorship or closure as review.

Install and authenticate the `gh` CLI, then refresh the local mirror:

```sh
daim sync
```

Run `daim sync` again when you want newer issue content; see [Refresh and repair
caches](#refresh-and-repair-caches). Local file sources do not need syncing.

## Read repository files from a cache

Use `repo` with `content: files` for a scoped, read-only snapshot of a GitHub
repository's default branch. This suits documentation or a common bundle that
you want to search but do not keep checked out:

```yaml
  - name: product-docs
    audience: team
    role: docs
    repo: github.com/your-org/your-product
    content: files
    subpath: docs
    include: ["*.md"]

  - name: common
    audience: team
    role: bundle
    repo: github.com/your-org/your-common-bundle
    content: files
    exclude: ["README.md"]
```

Then run `daim sync`. Only the selected files and the necessary revision
metadata are downloaded, without the repository's history or unrelated file
contents. Cached file sources support `github.com`. Local paths, globs, and
named checkouts keep their local meaning: a missing checkout does not fetch a
cache, and a cached source does not switch when a checkout appears later.

`repo` without `content`, or with `content: issues`, selects an issue mirror,
not repository files. File IDs are `source-name:scope-relative-path`. They stay
the same across local and cached backends and across refreshes, as long as the
source name and scope stay the same. To switch a source between a checkout and a
cache, edit its declaration and keep its name and filters.

Includes and excludes apply to reads as well as to discovery. Patterns without
`/` match names at any depth; patterns with `/` match relative paths, and `**`
spans directories. Acquisition never stores symlink entries, and dot-directories
and structural files are not query entries.

The common source above excludes ordinary `README.md` files. Its root
`index.md`, `routing-taxonomy.md`, and `daim.yaml` remain readable as bundle
contracts. The structural `index.md` and the non-Markdown `daim.yaml` are not
searchable entries, while `routing-taxonomy.md` is searched like any other
Markdown file. Get the bundle's current `read_path` from `daim sources --json`
to inspect these files.

Cached bundles are read-only even when their audience is `team`. Do not set
`catalogs: generated` on a cached bundle. Capture, promotion, triage
destinations, and catalog updates need editable local sources. To contribute,
clone the repository and replace the cached declaration with a local checkout
declaration, keeping its source name and filters. Never edit cache files.

### Make a cached bundle editable

To contribute to a cached bundle, clone its repository using your normal Git
access:

```sh
git clone https://github.com/your-org/your-common-bundle.git /path/to/your-common-bundle
```

Edit the configuration file that `daim sources` reads, which `--config` or
`DAIM_CONFIG` may select. Add the checkout binding below, then replace the
existing cached declaration with the local declaration. Keep its source name and
filters, and do not append a second source with the same name. Remove `repo` and
`content` from that source when selecting `checkout`.

```yaml
checkouts:
  common: /path/to/your-common-bundle

sources:
  - name: common
    audience: team
    role: bundle
    checkout: common
    exclude: ["README.md"]
```

Merge these entries with the other checkouts and sources already in your file.
Run `daim sources --json` with the same configuration to confirm that the bundle
is ready and editable. Setup preserves existing configuration, so rerunning it
cannot convert a cached source. Changing the backend is always an explicit
configuration edit.

See the [Source reference](source-reference.md) for the cache layout,
acquisition details, and retention.

## Authenticate source access

| Operation | Tools and credentials |
| --- | --- |
| Acquire or refresh repository files | Git and your HTTPS credential helper or SSH access to the repository. |
| Refresh optional issue mirrors | `gh` installed and authenticated for the declared GitHub host and repository. |
| Read local files or a usable cache | No fetch tools, credentials, or network connection needed. |

Repository acquisition tries HTTPS first and retries once over SSH on failure.
Git's credential helpers and URL rewriting apply. daim does not invoke `gh` for
file snapshots, but your credential helper may, so removing `gh` can break that
helper. Prepare working HTTPS credentials, or an SSH key, agent, and trusted
host keys, before relying on sync. Do not disable host-key checking to make
sync succeed.

Fetching is noninteractive and has a deadline. The default SSH command uses
batch mode; a custom SSH command remains yours to configure for unattended use.
`GIT_TERMINAL_PROMPT=0` alone does not disable SSH prompts. Failed access
reports both transport errors and leaves a previous usable snapshot intact.

Missing Git affects repository acquisition; a missing or unauthenticated `gh`
affects issue mirrors. Check the reported repository permission and credential
helper as well as whether the tool is installed. For issue sources, run
`gh auth login` and confirm access to the source's host before `daim sync`.

## Refresh and repair caches

```sh
daim sync
daim sync --force
```

When sync runs, it refreshes sources whose last successful complete refresh was
at least one hour ago, or whose repository, content, subpath, filters, or
issue state changed since then. There is no background
refresh. `--force` refetches every cached source regardless of freshness and
publishes complete generations, which also repairs a damaged cache. `daim sync`
does not update local checkouts; use your normal Git workflow for those.
`query`, `get`, and source listing never fetch. The recall skill runs a
best-effort sync before its query, and offline recall can use the last usable
cache.

| Status | Meaning | Action |
| --- | --- | --- |
| `ready` | A validated published snapshot, including a successful empty issue mirror. | Read it; sync explicitly for freshness. |
| `missing` | Never fetched, or its repository, content, subpath, filters, or issue state changed since the last sync. | Run `daim sync`. |
| `error` | Invalid or unreadable metadata or generation contents. | Follow the CLI hint, normally `daim sync --force`. |

An unfetched or damaged cache is not an empty success. Ordinary sync can detect
and replace damage; force is the explicit full-refresh repair. A failed refresh
neither advances freshness nor replaces the previous snapshot. Sync attempts
all cached sources and exits nonzero if any refresh fails, while other usable
sources remain readable. A concurrent refresh of the same source is reported;
retry after it finishes.

Caches default to `~/.cache/daim`, with an override in `cache_dir`. A reported
cached `read_path` is temporary. Successful publication removes superseded
generations after one hour or sooner, keeping at most ten generations per
source, including the current one. A superseded path has no minimum lifetime.
Resolve it again from `daim sources --json` for later work or if it disappears;
store declarations in configuration, never generation paths.

For prerelease users upgrading from the old issue cache: `~/.cache/daim/plans/`
(or `plans/` under your configured cache directory) is ignored but preserved.
Run one successful `daim sync` with access to the issue sources to restore
issue recall. Offline issue recall resumes after that sync, without
configuration changes. The old directory is not removed automatically; delete
it when you no longer need it.

## Verify the setup

List the configured sources and their entry counts:

```sh
daim sources
```

Each configured source should appear with a plausible count. The footer reports
the total searchable entries, then groups that same total separately by role
and by audience. If you added a cached source, sync it before checking the
count.

`daim sources --json` also shows how daim reads each source: its backend,
whether it is editable, its read path, and its revision or cache age. See
[Describe a resolved source
view](source-reference.md#describe-a-resolved-source-view) for every field.

`daim sources` lists each available source with its entry count. A source with
no eligible entries has a count of zero. An unavailable source is marked
`missing` or `error` with an explanation, and has no count because daim could
not scan it. The command prints every source, then exits with an error if any
are unavailable. When this happens, the footer labels its count as a known total
and limits its breakdowns to available sources.

Queries skip unavailable sources and rejected files, print a repair hint for
each on stderr, and fail only when no source is usable. Fix or remove an
unavailable source before linting: lint requires every source to be available,
even when you name one bundle, so it can check entry IDs in `supersedes` and
`superseded-by`, which may point to another source. A malformed `glob` is
rejected when daim reads the configuration,
while a glob that matches no directories is reported as missing when daim uses
the source.

Finish with a term that occurs in one of your entries or documents:

```sh
daim query deployment
```

The details line under each result shows its id, audience, and role. Use
`daim get <id>` to read a result in full. See [Retrieval](retrieval.md) for query
matching, filters, and result details.

## Reuse source definitions across machines

Source definitions can refer to a checkout by name instead of repeating its
local path. To use the same definitions on another machine, keep `sources`
unchanged and set the named checkout paths for that machine:

```yaml
checkouts:
  service: ~/work/service

sources:
  - name: service-docs
    audience: team
    role: docs
    checkout: service
    subpath: docs
```

Checkout paths must be absolute or start with `~/`. `subpath` is optional and
must be a clean relative path within the checkout. It may not escape the
checkout through `..` or a symlink. Omit it to search the checkout root.

`daim sources --json` shows the checkout name and effective source path. Entry
IDs use the source name and the path relative to that effective source root, so
changing the local checkout path does not change them.

## Understand review status

daim infers the effective source default from `audience` and `role` when
`reviewed` is omitted:

| Source class | Normal status |
| --- | --- |
| Personal bundle (`operator/bundle`) | unreviewed |
| Shared or public bundle (`team/bundle`, `world/bundle`) | reviewed |
| Documentation and records (`docs`, `records`) | reviewed |
| Plans (`plans`) | unreviewed |
| Staging (`operator/staging`) | unreviewed |

Set `reviewed: true` or `reviewed: false` to override the class default for an
entire source. `daim sources --json` reports the effective value.

For example, a `docs` source containing unreviewed drafts needs a source-wide
override:

```yaml
  - name: draft-notes
    audience: operator
    role: docs
    path: ~/notes/drafts
    reviewed: false
```

Changing a source's `audience` or `role` can change its inferred review status.
That can change ranking. Set `reviewed` explicitly if the source must keep its
current review status after reclassification.

An entry with a human `verified` event is reviewed even when its source is
normally unreviewed; a process-only verification does not count as human
review. For evidence-backed bundle entries,
[`verified`](bundle-reference.md#frontmatter-fields) means that a human checked
the entry against its evidence. Pull-request approval or merge alone does not
set it.

Reviewed does not mean permanently correct or current, and it does not change
the role. A reviewed plan remains working material, while a reviewed record
remains historical evidence.

Review status is one ranking signal. Among similarly relevant results, daim
prefers reviewed entries. Relevance, lifecycle, and source role also affect
ordering; see [Retrieval](retrieval.md#how-matching-and-ranking-work).
