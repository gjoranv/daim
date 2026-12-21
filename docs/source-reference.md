# Source reference

This page describes how daim reads each kind of source: the declarations, how a
source's scope is enforced, what `daim sources --json` reports, and the
lifecycle of cached repository files and issue mirrors. For a guided setup, see
[Configure sources](sources.md).

## Declare local files or cached repository content

`path`, `glob`, and named `checkout` declarations are local file sources. They
do not need a `content` field. A local documentation source can refer to a
named checkout from the configuration:

```yaml
name: product-docs
audience: team
role: docs
checkout: product
subpath: docs
include:
  - "*.md"
```

The equivalent cached declaration identifies the GitHub repository and the
selected content:

```yaml
name: product-docs
audience: team
role: docs
repo: github.com/acme/product
content: files
subpath: docs
include:
  - "*.md"
```

`daim sync` acquires cached file declarations. Readers use the published
snapshot through the same confined reader as a local tree, so a snapshot and a
checkout of the same scope expose the same entry IDs. A snapshot's project
label, which contributes to search ranking, is its subpath's base name or the
repository name. A checkout's label is its directory's base name. The labels
match when the checkout keeps the repository's name, as a default clone does,
and differ for a checkout cloned under another name.

Cached content is read-only. Cached file declarations never fall through to the
issue reader, and the issue sync performs no file acquisition.

| Declaration | Meaning |
| --- | --- |
| `path`, `glob`, or `checkout` | Local files with their existing location semantics. |
| `repo` and `content: files` | Read-only cached repository files with optional subpath and filters. |
| `repo` alone, or `repo` and `content: issues` | Issue bodies and comments, with the `state` selection. |

Content selectors are valid only with `repo`. Cached files cannot specify issue
state, and issue mirrors cannot specify file filters or a subpath. Locations
remain mutually exclusive. Audience and role describe the source's purpose;
neither selects the provider. A cached bundle can be declared for reading, but
it cannot enable generated catalogs.

### Repository identity and issue IDs

Use `github.com/owner/name` for new repository declarations. The `owner/name`
shorthand remains valid. Both parse to the same case-insensitive GitHub
identity. Only `content: files` is restricted to `github.com`. GitHub Enterprise
issue mirrors keep their `HOST/owner/name` declarations, host spelling, sync
arguments, and emitted IDs, and they do not share aliases with public GitHub
repositories.

The configured spelling remains the emitted issue prefix. For public GitHub,
both host spellings can retrieve recorded issue references. An exact configured
prefix takes precedence over another source's alias. `daim get` and `daim lint`
use the same prefix and alias rules.

Cache locations are keyed by source name, as described under [Storage and
publication](#storage-and-publication), so a repository's spelling does not
select a cache. File and issue sources from the same repository can coexist.
Cached file declarations do not take part in issue-ID expansion or display
shortening.

### Local and cached declarations stay as declared

Readers follow the declared backend. A missing explicit checkout is an error,
not a reason to fetch a cache, and a cached declaration does not switch to a
checkout that appears later. To move between the two, edit the declaration and
keep its source name and filters so entry IDs stay the same.

File-entry IDs are `source-name:scope-relative-path`, such as
`product-docs:architecture/overview.md`, across local paths, cached views, and
revisions. The repository subpath locates the scope root; it is not part of the
entry ID. Query, get, and source listing never acquire content.

## Enforce the scope when reading

Include and exclude patterns that contain `/` match scope-relative paths, with
`**` spanning directories. Other patterns match base names at any depth. For
example:

```yaml
exclude:
  - "README.md"
  - "CONVENTIONS.md"
```

An exclusion ending in `/**` prunes each covered directory before opening it.
Include patterns select files; a directory's name need not match them.

The scope decides which files are readable. Query entries must additionally be
Markdown files other than the structural `index.md` and `log.md`. A bundle's
`index.md` and `daim.yaml` can therefore be read as contract files without
becoming query entries, while its `routing-taxonomy.md` is both a contract file
and a searchable entry.
Acquisition may include necessary contract files only within the declared scope
and its filters; an entry exclusion does not permit fetching unrelated
repository contents.

An explicit path or checkout binding that is itself a symlink is resolved before
the boundary is established. Within a named documentation checkout, the
declared subpath must not redirect that boundary. For example, a `docs`
subpath that links to a `private` directory of the same checkout is refused.

### Documentation entries are regular files

Entries of local `role: docs` sources and of every cached file source must be
regular Markdown files whose literal names pass the declared scope, includes,
and exclusions. Symlinked Markdown entries are
not supported, including relative and absolute links to files inside the scope.
Links that would not be entries, such as excluded names, structural files, and
non-Markdown links, are ignored. Directory symlinks inside the source are not
traversed. A symlinked root binding is still supported under the boundary rules
above.

Recall skips rejected documentation files and unavailable sources, keeps safe
entries, and prints short repair hints on stderr. A file symlink is reported as
unsupported rather than as a broken link or a missing source. JSON output on
stdout keeps the normal query envelope, without diagnostics. A readable empty
source is usable, and zero hits is a successful result. A query fails when the
configuration cannot be loaded or no source is usable. A rejected file alone
does not make its source unavailable.

`daim get` fails for a rejected requested entry, while unrelated rejected files
do not block a healthy entry. Lint and writes require complete, safe scans.
`daim sources` reports a status for every configured source and exits with
failure when any source is not ready, whether its status is `missing` or
`error`. Unsupported file links have `error` status.

Scope filters use literal directory-entry names, including their case and
Unicode spelling on macOS. Traversal opens each directory through a verified
parent, refuses symlink replacements, and keeps that directory open until its
children have been read. A regular file opens relative to its parent, and its
type and filesystem identity must match the walk before any bytes are read. A
replaced file is rejected, and a change to an ancestor path cannot redirect a
read. This confines file reads; it does not promise an unchanging view of a
working tree that someone is editing at the same time.

On Unix, regular files are opened in nonblocking mode, so a FIFO put in a file's
place is rejected before any bytes are read.

Local sources with other roles keep their existing link behavior, including
staging roots reached through a link. Their entry reads also use nonblocking opens on Unix and
require a regular file, so a FIFO entry or a link to one cannot stall discovery
or recall.

Every cached file view uses the same regular-file policy and confinement,
whatever its role. Snapshot acquisition rejects symlink entries before fetching
their contents, and never fetches targets or creates links. It validates remote
paths, modes, accepted files, and filters before publishing a generation.

## Describe a resolved source view

`daim sources --json` reports how each source is read, in addition to its
declaration:

| Field | Meaning |
| --- | --- |
| `content` | The explicit repository content selector, when supplied. |
| `backend` | `local`, `repository-cache`, or `issue-cache`. |
| `editable` | Whether the backend can be written. Cached views are always false; local writes still need the normal role and preflight checks. |
| `read_path` | A read location, when the provider has one. It does not grant permission to write. |
| `revision` | The provider's content revision, when known. |
| `working_tree` | `live` for mutable local files. It does not assert that a Git checkout is clean. |
| `refreshed_at`, `cache_age_seconds` | When the source last refreshed successfully, omitted when unknown. |

A cached declaration has no read path until a sync has published it. A backend
whose capability is unknown is not editable. Audience and role alone never
authorize writing a cached bundle. The capture, promote, and triage skills write
only to sources with `editable: true`, run bundle Git synchronization only on
editable bundles, and read cached contract files through `read_path`. Catalogs
cannot be generated for a cached bundle, and lint applies to it only the
reference checks that every source receives, because its content can be fixed
only in its repository.

A cache provider pins one complete generation for each read. Paths given to
skills are temporary, as described under [Retention](#retention); configuration
never refers to generation storage.

## Cache lifecycle

Repository file snapshots and issue mirrors share one cache lifecycle. Each
provider keeps its own fetcher, revision, and entry IDs.

### Storage and publication

Each cached source owns `<cache_dir>/sources/<source-name>/`. The directory
holds a `state.json` file and immutable generation directories. `state.json`
records:

- the format version and provider;
- the effective identity: repository, subpath, include, and exclude for files;
  repository and issue state for issues;
- the published generation;
- the revision: commit and scoped tree for files, a listing hash for issues;
- the number of materialized files or issues, and the sorted relative path of
  each file the generation holds;
- superseded generations and when each was superseded;
- the time of the last successful complete refresh.

daim writes a complete, validated generation before replacing `state.json`
atomically. That replacement publishes the generation. A failure before it
discards the new generation. An error after publication, such as a failed
flush of the state to disk, leaves the new generation current; once a later
generation supersedes it, the normal [retention](#retention) rules apply.

The cache is disposable: deleting a source's cache directory loses nothing that
a sync cannot restore.

A cached source's name selects its cache directory, so it may contain only
ASCII letters, digits, `.`, `_`, and `-`, must not start with `.`, and must
differ from every other cached source's name in more than case. Two sources
therefore never share a directory, even on filesystems that ignore case or
Unicode normalization differences. Paths within a generation are compared with
Unicode simple case folding, so pairs such as `Σ` and `ς` count as differing
only by case. Paths that differ only by normalization fail the refresh where
the filesystem treats them as one name.

Below the configured `cache_dir`, the `sources` directory and each source's
directory must be real directories, not symlinks. Every create, rename, and
removal goes through a handle on the verified source directory, so neither a
name nor a symlink inside the cache can make daim remove files elsewhere.

### Reading

A command reads `state.json` once and reads only the generation it names, so a
concurrent publication cannot mix generations within one read. It verifies that
the generation holds exactly the regular files recorded at publication, under
the same paths, and that each can be opened. No open blocks or follows a link,
and each must reach the entry that was listed. A recorded file list that is
unsorted, repeats a path, or disagrees with the recorded count makes the cache
unusable. Reads go through a handle on the verified directory rather than
through its path. A removed, renamed, added, or unreadable file therefore reads
as a damaged cache, and a replaced path cannot redirect the read. A cache
written in an earlier state format reads as damaged until the next sync
replaces it. Query, get, list, lint, and source listing never fetch content.

| Cache state | Status | Repair hint |
| --- | --- | --- |
| No `state.json` | `missing` | Run `daim sync`. |
| Recorded identity differs from the configuration | `missing` | Run `daim sync`. |
| Unreadable or invalid state or generation content | `error` | Run `daim sync --force`. |
| Published generation with zero entries | `ready` | None. |

Recall skips unavailable cached sources with these hints and continues with
other usable sources. A successful empty generation is usable.

### Refresh

`daim sync` refreshes a cached source when its last successful refresh is more
than one hour old or its recorded identity differs from the configuration.
`daim sync --force` refreshes every cached source. Refresh happens only when
sync runs; there is no background refresh.

A refresh first obtains a complete listing. When the scoped tree or issue
listing is unchanged, it advances the refresh time and revision without a new
generation. Otherwise it writes and publishes a new generation. A forced
refresh always writes and publishes a new generation, which also repairs a
damaged cache. A failed or incomplete refresh leaves `state.json` unchanged:
freshness does not advance and the previous generation remains usable.

Sync attempts every cached source, reports each outcome, and exits with failure
when any refresh failed. A per-source lock serializes concurrent syncs of one
source; a sync that finds the lock held skips that source and reports it. Sync
supports macOS and Linux.

### Repository snapshots

Snapshot acquisition uses the Git CLI with your existing Git credentials and
supports `github.com` only. It does not require `gh`. It tries the HTTPS remote
first, so credential helpers and `url.*.insteadOf` rules apply, and retries once
with the SSH remote when HTTPS fails. The working remote is used for the rest of
that refresh, and a failure on both reports both errors.

Acquisition never waits for input. Git runs in a new session without a
controlling terminal, with Git terminal prompts, askpass programs from
`GIT_ASKPASS`, `core.askPass`, and `SSH_ASKPASS`, and credential-manager
dialogs disabled. When no SSH command is configured, daim runs
`ssh -o BatchMode=yes -o ConnectTimeout=15`, which still applies your keys,
agent, proxy, and host-key settings. A configured `GIT_SSH_COMMAND`, `GIT_SSH`,
or `core.sshCommand` is used as is. Every Git command has a two-minute deadline,
after which its process group is killed and the refresh fails. Interrupting or
terminating `daim sync` also kills the running Git command's process group
before the source is released. Other `GIT_*` variables from the environment are
ignored, so they cannot select another repository.

Each refresh fetches one commit of the default branch without history or trees.
It then fetches the subpath's tree objects one at a time and requires every
component to be a directory. Finally it fetches the scope tree without file
contents, and fetches only the selected file contents in one batch. Unrelated
file contents, trees outside the subpath, and earlier history are never
downloaded.

Filtering is a capability that the server negotiates. Before fetching anything,
a refresh reads the remote's advertised capabilities and refuses a remote that
does not offer filtering, such as a mirror selected by `url.*.insteadOf`. After
fetching, it fails without publishing if any file content other than the
selected files arrived. Transport data lives in a separate working repository
for each source, created for each refresh and removed when the refresh ends.

Symlink entries are never fetched, and neither are their targets. A symlink
that would otherwise be an entry is reported; other symlinks are ignored, as for
local documentation sources. Submodule entries are ignored. Regular files are
selected by the scope rather than by the entry rules, so a bundle's `index.md`
and `daim.yaml` are stored for contract lookup even though they are not entries.
Dot-directories and excluded trees are skipped.

Git verifies each received object against its ID, and files are read with lazy
fetching disabled, so a missing object fails the refresh. Files are created
exclusively, without following links. Paths that differ only by case collide on
every platform and fail the refresh. A generation is published only after every
selected file has been read and written.

### Issue mirrors

An issue refresh uses the GraphQL API through `gh` and its GitHub
authentication. It pages through every issue that matches the configured state
filter and through every comment of each issue. It fails when the comments
listed for an issue differ from the issue's reported total, so a mirror is never
silently truncated.

Requests name the declaration's host, owner, and repository explicitly. A
shorthand declaration targets `github.com` whatever `GH_HOST` or `GH_REPO` say,
and an Enterprise declaration keeps its configured host spelling. A response
that is not a complete, well-formed listing, or that contains an invalid or
repeated issue number, fails the refresh without publishing, as does an issue
comment without its own ID and URL. Readers apply the same checks to cached
issues. They report a damaged cache when a file no longer describes the issue it
is named after, when a comment lacks a unique identity, or when files are
missing.

A missing `gh` or failed authentication affects only issue sources; sync still
refreshes repository snapshots. `gh` runs with prompts disabled and the same
two-minute deadline and interruption handling as Git. The listing hash ignores
the order in which issues are returned. Issue IDs keep the configured
repository spelling.

Earlier versions mirrored issues to `<cache_dir>/plans/`. That directory is
neither read nor removed. After upgrading, issue sources report `missing` until
the first successful sync, and the old directory can be deleted manually.

### Retention

A source keeps at most ten published generations, including the current one.
After a successful publication, sync removes superseded generations more than
one hour past supersession, then the oldest remaining superseded generations
until at most ten remain. The count limit takes precedence over the time
window, and the current generation is never removed.

A `read_path` from `daim sources --json` is therefore temporary. Resolve a fresh
path for later work or when a retained path has disappeared. Configuration
stores source declarations, never generation paths.

Cleanup also removes abandoned temporary directories. It runs under the
source's lock and stays inside the source's own cache directory. It never
touches configuration, local sources, or checkouts.
