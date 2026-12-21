# Package and setup contract

This contract is for maintainers of daim's package and its `daim setup` command.
To use setup, see [Set up daim for your agents](setup.md).
It defines how a user makes daim's skills available to an agent from an
installed package or a development checkout, how setup creates an initial recall
configuration, and how activation is later upgraded or removed without losing
personal data.

A package contains the daim executable and the matching skill files. This
collection of files is the **package payload**. A distribution can publish it as
a Homebrew formula, as [Release daim](releasing.md) describes; [Package format
and verification](#package-format-and-verification) defines its layout.

## How installation and setup fit together

Installation puts the executable and skills on disk. The user then runs
bare `daim setup` to discover installed agents and activate all supported skills.
Setup prints its changes and remembers which skill links it owns. Additive setup
requires no confirmation, including in noninteractive use.

| Part | Responsibility |
| --- | --- |
| Homebrew formula | Install package-owned files and print setup instructions. |
| `daim setup` | Verify the source, print personal changes, and confirm non-additive operations before apply. |
| Recall configuration | Declare the selected recall sources and how daim reads them. |
| Setup record | Remember owned links, completed setup revisions, and the binary that last ran setup successfully. |

The formula never runs personal setup. Installation, upgrade, cleanup, and
uninstall leave the setup record and personal configuration untouched.

The sections below follow the installation lifecycle. [Package format and
verification](#package-format-and-verification) defines what release assembly
must produce. [Setup state](#setup-state) and [interruption recovery](#recovering-an-interrupted-setup)
define the state that the setup implementation must preserve.

## Activate supported skills

Run `daim setup` after installation. To inspect the same operation without writes:

```text
daim setup --preview
```

Setup discovers Codex from `~/.codex` and Claude Code from `~/.claude` when those
configuration roots are directories. It creates skill links under
`~/.agents/skills` for Codex and `~/.claude/skills` for Claude Code. It never
creates an unused agent configuration root. With no discovered agents it reports
what is missing. If there are also no retired owned links to clean up, it makes
no personal writes. Nondefault `CODEX_HOME` and
`CLAUDE_CONFIG_DIR` locations receive a diagnostic; custom-root activation is
outside this interface. There are no public agent or skill selectors.

| Option | Meaning |
| --- | --- |
| `--package <prefix>` | Verified package fallback when automatic prefix inference is unavailable. Mutually exclusive with `--checkout`. |
| `--checkout <path>` | Explicit development checkout with live supported skills. Mutually exclusive with `--package`. |
| `--preview` | Print proposed changes without prompting or writing personal files. |
| `--yes` | Confirm removal, retired-link cleanup, state migrations, or authorized conflict migration without prompting. |
| `--migrate` | Authorize backup migration of conflicts and activation-source switches. Confirmation or `--yes` is also required. |

Ordinary additive links and initial ownership state need no prompt. Removal,
retired-link cleanup, and supported setup-state migrations require confirmation
or `--yes`. Conflicting destinations and source switching also require
`--migrate`. `--yes` never bypasses verification or conflict checks.
`--preview` and `--yes` cannot be combined.

### Find and verify the package

Setup resolves the running executable and requires the layout
`<brew-prefix>/Cellar/daim/<version>/bin/daim` for automatic inference. It derives
`<brew-prefix>/opt/daim` and checks filesystem identity to establish that opt and
the executable's keg are the same directory. An old executable cannot activate
through opt after opt changes to another keg. Setup then verifies the complete
payload and revalidates this relationship before apply.

Other layouts require `--package <prefix>` or explicit `--checkout <path>`.
The package prefix contains `bin/` and `share/`, rather than the manifest file
or `share/daim/`. Setup expands `~/` and normalizes supplied paths. The package
fallback retains all manifest, identity, inventory, hash, and PATH checks.
Missing or invalid locations produce actionable diagnostics before personal writes.

### Develop against a checkout

After rebuilding and installing the CLI with `make install`, preview activation
from the development checkout:

```text
daim setup --checkout /path/to/daim --preview
```

Omit `--preview` to apply additive links without prompting. A conflict migration
still requires `--migrate` and confirmation or `--yes`.
The checkout must be the root of a Git checkout or worktree, identify the daim
Go module, and contain the same reviewed supported-skill allowlist as the CLI.
Each supported skill directory must contain a regular `SKILL.md`; its tree may
contain regular files and directories, with no symlinks or special files.
Validation does not require a clean checkout, tag, package manifest, or matching
binary and skill hashes. The preview identifies this as a mutable source.

Setup resolves the selected checkout's symlinks and creates links directly to
`<resolved-checkout>/skills/<skill>`. Skill and supporting-asset edits become
available when agents reload them, without rebuilding a package. CLI edits still
require a local rebuild/install. The CLI must be the executable selected by
`PATH`, or a byte-identical copy, as with package activation.

Switching between package and checkout sources applies to all discovered agents
and supported skills. Existing links to a different source require `--migrate` and a
backup preview. Package upgrades cannot redirect checkout links. Removal uses
the recorded literal targets and does not need either source to remain present.
The recovery journal retains the source kind and root so an interrupted
operation cannot resume against another source or recover an unexpected target.

### Review the preview

All preflight checks finish before personal writes. The preview shows:

- The running executable and the executable selected by `PATH`.
- The activation source, its supplied and resolved paths, and either verified package identity or a mutable-checkout diagnostic.
- Every destination link, its target, existing ownership, conflicts, and backup moves.
- The setup record's schema and procedure revisions, plus required migrations and their scope.
- Any proposed configuration path, selected checkout paths, and enabled source scopes.

State migration previews include the before/after revisions and every affected
agent, skill, and state file. Both activation and removal check state
compatibility before changing links, configuration, backups, or recovery files.

### Handle existing installations

Setup checks for existing files and directories, foreign or dangling links,
duplicate skill locations visible to the selected agents, and a different daim
executable on `PATH`. It refuses to overwrite unowned destinations.

Duplicate checks include Codex's legacy `~/.codex/skills` directory and skill
directories in the current checkout and its ancestors. Explicit migration can
back up selected conflicts in personal skill locations. Project duplicates
require manual migration; setup does not rewrite project instructions or skills.
Aliased personal directories are compared by filesystem identity. Codex and
Claude roots that resolve to one shared directory must be separated before setup.
Activation also refuses a legacy Codex root that aliases the Claude skill root.
Removal remains available for recorded links in that layout.

A different executable on `PATH` blocks activation. Removal reports it as a
diagnostic and can still clean up compatible recorded links. A byte-identical
copy of the running executable is accepted.

`--migrate` explicitly authorizes moving conflicts for the selected skills into
`~/.local/state/daim/setup-backups/<unique-id>/`. The preview identifies each
move. Backups must be outside agent discovery directories. An unattended
conflict migration requires both `--migrate` and `--yes`.

Automatic conflict migration uses atomic moves on the same filesystem. Preflight
compares the source object's filesystem with the backup location for every move.
If they differ, setup refuses the operation before moving user files and explains
how to migrate manually. It does not fall back to copying and deleting files.
The atomic move must also refuse an occupied backup destination.

Migration refuses to move an activation target or one of its ancestors, including
through aliased directories. This protects the selected checkout or package and
the paths used to reach it. Ordinary per-skill links to those targets can still
be backed up without moving their contents.

This option concerns existing installations. Migrations of setup's own state
are selected by its recorded revisions, as described under [Setup state](#setup-state).

### Configure recall sources

The source-configuration interface must create recall configuration only when
it is absent and preserve an existing file byte-for-byte. Its path follows the
existing order: explicit `--config`, then `DAIM_CONFIG`, then
`~/.config/daim/config.yaml`. Activation checks an existing file and reports
configuration errors without blocking ordinary skill activation. Removal only
displays the path; it does not load or modify configuration.

The sources that setup may configure by default are organization data, not
code. Each distribution declares them in `distribution/defaults.yaml`, which is
built into the binary together with the optional sources that setup suggests
and optional links to the distribution's own guides for optional sources, the
personal bundle, and editable bundles. Setup links generic guides when a
distribution declares none. Each default is a repository file
declaration (`repo` with `content: files`) with a stable source name, scope, and
filters, plus an optional `checkout_binding` that names its local checkout. The
binding defaults to the source name, and defaults that read the same repository
may share one. Validation and CLI help derive the accepted binding names from
the file.

The file is validated when the distribution is built and tested. Unknown
fields, invalid declarations, duplicate source names, ambiguous bindings, and a
default bundle whose filters hide its contract files are rejected. Defaults
follow the [source-filter
rules](source-reference.md#enforce-the-scope-when-reading): a bundle's contract
files remain readable, while structural files remain outside query entries.

When a distribution declares no defaults, setup activates the skills, leaves
configuration absent, and prints how to create and configure a personal bundle.
It then skips checkout discovery, acquisition, and checkout location questions.

Setup prefers usable local checkouts for these definitions. It checks
explicit bindings first, then the current Git checkout and its siblings, then
user-supplied search roots. Automatic roots include `~/git`, `~/src`, `~/work`,
`~/dev`, `~/code`, `~/projects`, `~/repos`, `~/workspace`, `~/Developer`, and
`~/IdeaProjects`, plus non-hidden direct home children whose names contain `git`,
ignoring case. Names choose search locations, never repository identity. Searches
inspect at most two directory levels beneath each root, including organization directories,
and visit at most 512 new directories per root. Sibling searches inspect one level.
Traversal stops at checkout roots and skips hidden child directories.

Home is enumerated only to select matching root names. Unrelated home children
are not probed. Home and every ancestor directory are excluded from broad
traversal, including through resolved aliases, nested links, explicit search
roots, or a current checkout's parent. The current checkout can still be
recognized directly, including when home itself is a Git checkout.
Missed-source diagnostics list the actual searched roots and disclose incomplete
searches, including directory-budget limits and inaccessible directories.

Discovery reads repository-local fetch remotes without fetching. NUL-delimited
records preserve complete URL values, so an embedded newline cannot introduce
another remote. The first `remote.NAME.url` value for each remote may identify
the approved repository, including `upstream` when `origin` names a personal
fork. Additional URL values
are push-only and do not qualify. Global and included Git configuration do not
establish checkout identity. Supported forms are HTTPS,
`git@github.com:OWNER/REPO`, and `ssh://git@github.com/OWNER/REPO`, with an
optional `.git` suffix. The repository identity must match exactly; host,
repository, and the `git@github.com:` prefix comparisons ignore case. Custom
hosts, ports, URL query strings, and additional path components do not match.
A missing Git executable receives an installation hint; ordinary skill
activation can continue.

Directory identities deduplicate symlink aliases and prevent traversal cycles.
Distinct Git worktrees remain distinct candidates. More than one usable match
for a default is ambiguous even when the matches occur under different search
roots. Setup blocks all initial configuration creation and prints the candidates
and the required binding flags for every ambiguous default. Apply returns nonzero
while successful skill activation remains committed. Configuration stays absent,
so a retry with the required bindings can configure both defaults. No cached
acquisition runs for a blocked configuration.
It validates each selected scope through the existing strict source reader, so a
missing, unreadable, or redirected documentation directory is not configured.
A readable empty scope is usable.

The overrides are repeatable:

```sh
daim setup --search-root /path/to/checkouts
daim setup --bind-checkout docs=/path/to/docs-checkout --bind-checkout common=/path/to/common-checkout
```

Binding and search paths expand `~` without cleaning `..` before symlink
resolution. Search roots are resolved before discovery constructs child paths.

`--bind-checkout` accepts the binding names of the distribution's defaults; the
example assumes defaults bound as `docs` and `common`. A supplied path may be a checkout
root or a directory inside it. An explicit binding may override remote
recognition, with one warning listing the local fetch remotes found. The
warning omits URL credentials, query strings, and fragments. The binding must
still identify a usable Git checkout whose selected scope passes strict reading. Setup does not resolve SSH host aliases;
a checkout using one can be selected explicitly. A nonexistent path or unusable
scope in any explicit binding blocks all configuration creation, including a
partial configuration from the other default. Skill activation can still
complete. Correct the binding and rerun setup to retry. An explicit binding
never falls back to another checkout. These flags cannot be combined with
`--remove` and never change an existing configuration. `--checkout` retains
its separate meaning: the development checkout containing live skill files.

During ordinary initial configuration, terminal input may supply a checkout or
search directory for a default that has no usable local match. Enter keeps its
cached proposal. A directory inside a checkout is resolved to its checkout root,
unless that would broaden the search to home or an ancestor. A supplied directory
uses the same bounded scan, repository recognition, and ambiguity rules; it is
not an explicit binding or a remote override. Each answer searches only the new
location and reuses earlier discovery results. Invalid, nonmatching, or ambiguous
locations receive an actionable error and another question, leaving the previous
proposal unchanged. Pasted paths may use surrounding whitespace, quotes, or
backslash escapes; setup never evaluates shell substitutions. Whitespace-only
input keeps the cache. EOF or interrupted input stops before personal writes.

Location questions run before personal writes and without either setup or
configuration locks. They are skipped for `--preview`, `--yes`, non-terminal
input, removal, activation recovery, existing configuration, and missing Git.
They do not replace confirmation for non-additive activation changes. A single
input reader retains answers buffered for later location or confirmation questions.

The preview prints the selected configuration path, named checkout bindings,
and source scopes without writing files or fetching. When configuration is
absent, apply creates it without confirmation from each unambiguous usable
default. It explains skipped defaults and leaves the file absent if none is
usable. Configuration can be created even if no agent is discovered; setup does
not create an agent directory to imply that an agent is installed.

Generated configuration uses the existing `checkouts` mapping and `checkout`
source declarations for local selections. Missing local defaults are proposed as
`repo` declarations with `content: files`, retaining the same source names and
filters. Ambiguous matches and invalid explicit bindings block all configuration
creation without acquisition. Cached declarations
are published only after [successful acquisition](#acquisition-during-setup).
Setup creates neither a personal bundle nor an issue mirror. Existing
valid, invalid, unreadable, or dangling-link configuration remains untouched.
Setup and recall resolve the selected configuration path with the same filesystem
semantics. A `..` component after a symlink refers to the target's parent, so
setup must not clean that pathname lexically before checking or creating it.
On rerun, setup never adds a newly available default to an existing file.
Additional sources require an explicit configuration edit; adding a future
automatic default requires review of its repository identity and read scope.

Configuration creation is independent of activation recovery. Setup commits
successful skill activation before attempting the configuration write. A write
failure leaves those links and their ownership record committed, reports the
activation and configuration outcomes separately, gives a retry instruction,
and exits nonzero. Repair the problem and run setup again. An unavailable recall
checkout never blocks an unfinished activation. Recovery does not run recall
discovery or require Git for it; configuration initialization waits until a
subsequent setup after recovery completes.

Configuration-only setup creates no activation journal or ownership record and
skips activation's PATH check. Installing an agent later can therefore produce
the ordinary activation hint. Deliberately empty ownership records from removal
retain their existing hint-suppression behavior.

Before creating activation state, apply checks configuration paths for overlap
with setup-managed directories. Destination identity checks belong to
configuration creation and do not gate activation. Backup safety checks remain
strict.
Before configuration writes, apply checks that the destination still matches the
preview. It binds the resolved parent to the filesystem identity of its nearest
existing ancestor. Configuration directory creation uses verified directory
handles. Directory opens reject FIFO replacements without blocking. Lock creation,
temporary-file cleanup, publication, and directory sync use the pinned parent
directory. A symlink replacement cannot redirect these writes to another directory.

Publication uses a private temporary file beside the destination. Setup writes
and syncs the complete proposal, publishes it with an atomic no-overwrite rename,
and syncs the parent directory. The file has mode `0600`. Apply validates the
preview's selected checkouts again, using the approved repository identity and
explicit-binding choice stored in the proposal, their local fetch remotes, and
strict scope scans. It does not repeat the directory search. A new competing
checkout does not change that selection. A concurrently created configuration is preserved;
a collision during the exclusive rename is reported as a configuration failure.

Writers serialize publication with `.daim-config.lock` in the configuration's
parent directory. Setup refuses to create configuration named `.daim-config.lock`
or `.daim-config-NUMBER.tmp`, ignoring case, because these names are reserved for
locking and cleanup. Existing configuration selected at a reserved name is left
unchanged.

Before publishing, setup removes abandoned temporary files
only when their names have the form `.daim-config-NUMBER.tmp`, they are regular
mode-`0600` files, and their first line is `# Created by daim setup.`. It verifies
the opened file's type and identity before reading the marker and rechecks
identity before deletion. It preserves unrelated files and symlinks and never
cleans during preview. A temporary file that vanishes during cleanup is skipped.
A process interrupted before publication leaves configuration absent; the next
setup cleans its marked temporary files and
retries. If publication already happened, the existing configuration remains
user-owned and is preserved.

Creation checks both literal and resolved configuration paths, including aliases.
The destination must stay outside setup state, agent skill directories (including
legacy `~/.codex/skills`), the selected package's inventoried `share/daim` subtree,
and the selected development checkout's `skills` directory. The checkout rule
prevents new configuration from becoming a skill asset; configuration elsewhere
in the checkout remains allowed.
Configuration-only setup recognizes an explicit package prefix or the running
Homebrew layout for this check without requiring payload verification or a PATH
match. Other directories beneath the package prefix are outside this inventory
restriction. An existing configuration is preserved before these location checks;
an unrelated missing or unresolvable agent root
is not an overlap. Backup planning separately checks the filesystem identities
along an existing configuration's literal and resolved paths, including each
intermediate symlink needed to reach it. A move that would relocate configuration
or one of those dependencies is refused before writes, including during activation
recovery. Inspection errors other than nonexistence also prevent backup moves.
Removal never creates or deletes recall configuration.

See [Acquisition during setup](#acquisition-during-setup) for cached-source
selection, reader validation, partial results, and recovery.

Automatic configuration depends on confining documentation reads to approved
scopes at read time, including root and Markdown-file symlink escapes and excluded
targets. Preserve intentional symlink support for other source types. Remote
recognition identifies a local checkout; it does not authenticate its contents.
With organization defaults, users can recall documentation without a personal bundle or issue mirror.

Setup leaves agent instructions, hooks, and unrelated settings alone.
`daim init` retains its existing job of scaffolding bundles.

### Acquisition during setup

Setup acquires a cached snapshot when it finds no usable local checkout for a
default. Ambiguous matches and invalid explicit bindings block configuration
creation before any acquisition.
It calls
`snapshot.Acquire(ctx, cacheDir, source, false, now)` with the declaration it
would write and the cache directory that configuration will use:
`config.DefaultCacheDir` when it sets no `cache_dir`; a leading `~` is expanded.
It writes the declaration only when `Result.Usable()` reports a fresh,
unchanged, or newly published snapshot. A refresh reuses an earlier snapshot as
fresh or unchanged only after verifying it, so a usable result is readable.

Acquisition runs after skill activation commits, under the independent
configuration publication lock. Existing configuration, removal, and activation
recovery never acquire. Acquisition failures preserve completed activation and
the other usable defaults. Setup performs a full strict scan of each acquired
source with the normal reader before publishing a declaration, and revalidates
selected local checkouts after acquisitions finish. It persists repository
declarations, never generation paths. Acquisition or reader validation failures
return nonzero. Setup publishes any usable defaults and reports partial setup, completed skill
activation, the configuration created, and the ready and skipped sources
separately. It does not report the whole setup complete.

For each failed default, the partial result prints the actual configuration
path, the exact source declaration to insert under its existing `sources` list,
and `daim sync --config` with that path quoted for the shell. Declarations come
from the same reviewed definitions and encoder as initial configuration. Rerunning
setup preserves the file and cannot add the omitted source; follow the printed
declaration and sync instructions after repairing access. Busy caches use the
same recovery path as other acquisition failures.

If failures leave no usable default, setup returns nonzero, leaves configuration
absent, and recommends repairing access and rerunning setup. Ambiguous matches
require a binding before any configuration is created; invalid explicit bindings
must be corrected before retrying.
An interrupted acquisition exits nonzero and leaves configuration absent; the
next setup may reuse a verified snapshot already acquired.

Preview never acquires; it reports which defaults would be acquired. Acquire
prints nothing, so setup reports progress before each call. Cancelling `ctx`
stops Git and its descendants and returns an interrupted result.

Any other outcome skips that default, and setup reports `Result.Err`. Repair the
cause below, then use the printed declaration and sync command for partial
configuration, or rerun setup if configuration remains absent:

| Cause | Repair |
| --- | --- |
| Git is not installed | Install Git. |
| Neither HTTPS nor SSH reached the repository; both errors are reported | Configure a credential helper or an SSH key with access. |
| The remote does not offer filtered fetches, for example a mirror selected by `url.*.insteadOf` | Use a remote with partial-clone support. |
| The subpath is missing or not a directory | Correct the declaration. |
| Content was incomplete, unexpected, or collided by case | Retry; report a repository with case-colliding paths. |
| A Git command timed out or was interrupted | Retry. |
| Another sync holds the source (`cache.Busy`, with `cache.ErrBusy` as the error) | Retry after it finishes. |

Recall from the other default does not depend on a skipped one.

## Keep activated skills working through upgrades

Each activated skill is an individual absolute symlink to
`<stable-prefix>/share/daim/skills/<skill>`, using the prefix supplied to setup.
For Codex, a Homebrew installation has this relationship:

```text
~/.agents/skills/daim-recall
  -> <brew-prefix>/opt/daim/share/daim/skills/daim-recall

<brew-prefix>/opt/daim
  -> <brew-prefix>/Cellar/daim/<version>
```

Homebrew changes the `opt` link during an upgrade. Existing skill links then
follow the new package, even after cleanup removes the old Cellar directory.
Setup must retain the supplied stable prefix when creating links. It resolves
the prefix only to verify package contents.

A raw archive installation can use a fixed prefix. Its owner must keep that
prefix available or explicitly migrate activation when moving the package.

Upgrading the package never runs setup migrations or updates setup history.
For example, skills can follow package `v0.2.0` while the setup record still
reports that `v0.1.0` performed the last successful setup. Only an explicit,
successful setup operation updates that history.

Adding a supported skill requires a reviewed allowlist change, complete asset
and reference checks, and a new release. Installing its files does not activate
it. Another user-run setup adds all supported skills for discovered agents.
It also reconciles retired owned skills, preserving changed destinations and
requiring confirmation or `--yes` before removing matching links or stale records.

Start fresh agent sessions after upgrading so previously loaded instructions
do not remain in session context.

## Remove activation

Use `--remove` to preview removal of every recorded activation link:

```text
daim setup --remove --preview
```

Omit `--preview` to confirm interactively, or use `--yes` for unattended removal.
With neither an ownership record nor a pending journal, removal reports that
there is nothing to remove and writes nothing, including no lock or record.
Otherwise, removal selects every recorded link, including retired skills and
agents whose configuration roots have disappeared. It does not discover agents, infer a
prefix, load the old payload, or require the developer checkout. It never
recreates agent roots.

`--package`, `--checkout`, and `--migrate` apply to activation and are rejected
with `--remove`.

| Current destination | Removal behavior |
| --- | --- |
| Recorded symlink whose literal target still matches | Delete the link, even if its target is dangling. |
| Recorded link is already absent | Remove its entry from the record. |
| Target changed, or destination is a regular file or directory | Preserve it and report the conflict. |
| No recorded ownership | Leave it alone. |

Removal never deletes backups, recall configuration, bundles, checkouts, caches,
or query logs. After the last link is removed, keep the record with an empty
`links` array to retain compatibility information and setup history.

Run removal before Homebrew uninstall when possible. If uninstall happens
first, a compatible replacement binary can remove recorded dangling links
without the old package or a `--package` argument. It still checks the record's
revisions and refuses to modify state it cannot understand.

## Setup hints and optional capture

`daim query` prints at most one local, read-only setup hint on stderr when a
discovered agent lacks supported skills, owned retired skills need cleanup, or
required setup revisions have not completed. A compatible empty record with no
unfinished journal is inactive, including after removal or final retired-link
cleanup, and suppresses activation reminders. Incompatible or malformed state
receives a diagnostic. Version and commit differences alone do not demand setup.
Pending recovery commands come entirely from their journal: removal, explicit
package prefix, or explicit checkout. An unavailable activation source receives
a diagnostic and the `daim setup --remove` cancellation route. Older successful
links never choose a pending operation's source. Developer hints name
`daim setup --checkout <path>`. A binary that is not part of a package, with
neither a setup record nor a pending journal, gets no hint: its skills may have
been linked by hand, and bare `daim setup` cannot infer its package. A Homebrew
keg whose `opt` link no longer leads back to it receives a diagnostic instead of
being treated as a binary built from source. Hints
preserve query output,
exit behavior, and existing query logging; they do not mutate setup state.

Ordinary setup previews list the distribution's suggested optional sources with
their repository and a scope summary derived from each declaration. They link
the distribution's guide for those sources, or [Configure sources](sources.md)
when the distribution has none. Personal plans, notes, and staging are
described with generic user locations. Guidance
does not enable sources, create a personal bundle, change activation, or prompt
for optional choices. Removal and activation recovery omit these suggestions.

When an existing configuration or a successful initial publication declares
cached shared bundles, meaning cached file sources with `role: bundle` and a
`team` or `world` audience, setup identifies the actual configuration path. For
each such bundle it explains how to obtain an editable source: clone its
repository, then explicitly replace its cached declaration with a local
checkout declaration, preserving its source name, subpath, and filters. It
links the [procedure](sources.md#make-a-cached-bundle-editable), or the
distribution's own guide when its defaults file declares one. Setup does not
offer to
clone, edit existing configuration, switch backends automatically, or suggest
rerunning `--bind-checkout` after configuration exists.

Capture checks for an available personal bundle before synchronization, taxonomy
lookup, or drafting. An absent personal bundle may stop unprompted capture quietly;
explicit capture requests receive an explanation. Invalid configuration or an
unavailable configured bundle is an error to explain. The guard does not change
the synchronization shared by promote and triage. Missing recall configuration
is an explained capture error; run setup with access to a default source or
create configuration manually before capture. Read source JSON from stdout and
keep stderr diagnostics separate.

## Package format and verification

Release assembly and the setup verifier share the following format. A package
prefix contains:

```text
bin/daim
share/daim/manifest.json
share/daim/config.example.yaml
share/daim/LICENSE
share/daim/licenses/<module path>/
share/daim/skills/daim-recall/
share/daim/skills/daim-capture/
share/daim/skills/daim-promote/
share/daim/skills/daim-triage/
share/daim/skills/daim-audit/
```

### Include complete skill directories

The reviewed allowlist is `internal/payload/supported-skills.json`. Assembly
copies each listed directory in full from this repository's `skills/` tree,
including nested assets, and the configuration example from the same checkout.
It must never harvest files from an agent installation.

### Carry the license notices

The package carries daim's `LICENSE` from the checkout, and the license notices
of every module linked into the executable, because their licenses ask for the
notices to travel with the binary. Release packaging reads the modules from the
executable's build information and asks `go mod download` for each module's
directory in the module cache. A module that is not cached yet is downloaded
and checked against the checkout's `go.sum`; a cached module is not rehashed. From each module's
root directory, assembly copies the files whose names start with `LICENSE`,
`LICENCE`, `COPYING`, `NOTICE`, or `PATENTS`, in any case, into
`share/daim/licenses/<module path>/`. A module without such a file, or a
replaced module, fails the build.

### Inventory the payload

The inventory covers `bin/daim` and every regular file under `share/daim`, except
the manifest itself. Directories under `share/daim` other than the supported
skills and `share/daim/licenses` are rejected. Empty supporting directories
within supported skills are permitted. Package-manager files outside this
boundary, such as Homebrew's receipt, are outside the inventory. Under `bin/`,
the verifier checks only `bin/daim`; it ignores additional entries. Release
assembly determines which files belong in the archive.

Schema 1 requires every supported skill and its `SKILL.md` file, and
`share/daim/LICENSE`. The verifier rejects unlisted files within that boundary
and checks every inventoried asset.
Every manifest path must appear with its exact spelling in the directory
entries. Case-insensitive or Unicode-equivalent lookup aliases do not count.
Release assembly must also compare the assembled tree against the source
directories: a verifier cannot detect a source asset omitted from both the
archive and its inventory. Inventory and development-skill directory walks use
directory-only opens so a FIFO replacement fails without blocking. Checkout
metadata, payload files, and the running executable use nonblocking opens and
require a regular opened file before reading bytes. Installed-layout
tests check supporting assets and relative cross-skill references through the
agent links. Agent acceptance tests remain necessary.

### Describe the payload in a manifest

| Field | Meaning |
| --- | --- |
| `schema_version` | Manifest format version, integer `1`. Independent of the daim release version. |
| `build_kind` | `release` or `development`. |
| `identity.version` | Exact version reported by `daim version --json`. |
| `identity.commit` | Full lowercase Git commit hash: 40 or 64 hexadecimal characters. |
| `identity.dirty` | Whether the build checkout was modified. Omission means `false`. |
| `skills` | Unique supported skill directory names, without path components. |
| `files` | One object per file, containing `path` and `sha256`. |

The miniature package under `internal/payload/testdata/package/` provides a
manifest with consistent hashes. Its executable and skills are inert fixtures,
not distributable artifacts.

### Hash files and validate paths

- Each digest is SHA-256 over the complete final file bytes, expressed as 64 lowercase hexadecimal characters. Do not convert encoding or newlines.
- Exclude the manifest from hashing to avoid a self-hash. File order does not affect verification; assembly should sort paths for reproducibility.
- Hash the executable after stripping or signing. Assembly and the formula must both preserve those bytes and its executable permission. Permissions, timestamps, and archive or directory metadata are outside the digests.
- Paths are relative to the package prefix and use `/`. Reject absolute or empty paths, `.`, `..` components, repeated or trailing separators, backslashes, colons, and NUL bytes. Paths must already be clean.
- Match paths case-sensitively, without URL decoding or Unicode normalization. Reject duplicate paths or JSON keys, unknown fields, trailing JSON, unsupported schema versions or skills, and invalid digests.

The verifier checks file bytes, not executable permissions. Assembly and formula
installation are responsible for preserving the executable bit.

The prefix itself may contain symlinks. Inside the payload, symlinks and special
files are rejected, including symlinks in the `bin` and `share` ancestors below
the prefix. Hard links with matching regular-file bytes are accepted.

The verifier resolves the prefix once and opens a confined filesystem root.
Its reads must stay within that root even if path components change during
verification. Symlink rejection applies to the paths observed during the checks.
A concurrent writer can replace a checked component with an in-root symlink
before it is opened. Reads remain confined and opened files are hashed; the
verifier does not guarantee a symlink-free snapshot of a package being modified.

### Match the running executable to the package

The verifier is implemented in `internal/payload`. Setup passes `os.Executable()`
and the version, commit, and dirty fields from `buildMetadata` to
`payload.Verify`. The verifier does not execute the package's candidate binary.
Verification requires:

1. Exact equality of the running executable's version, full commit, and dirty state with the manifest.
2. Matching SHA-256 digests for both the running executable and packaged `bin/daim`, plus every other inventoried file.

A byte-identical copy can pass from another path. Setup separately checks which
executable `PATH` selects, since that determines what an agent invokes. These
checks detect inconsistent builds and files. Publisher authentication and
archive checksums remain the release channel's responsibility.

### Release and development builds

Release builds require a non-placeholder version and `dirty: false`. Assembly
must use the exact tag, such as `v0.1.0`, in both the executable's linker metadata
and manifest. Verification compares the values literally, including `v`.
Archive filenames may use `0.1.0`.

The release workflow must verify that the checkout is at that exact tag. The
verifier cannot establish tag membership from a version string; `git describe`
for an untagged commit cannot replace this release check.

A development package uses `build_kind: development` and records the executable's
exact metadata and hash. It may use version `dev` or a dirty build, but still
needs a full, known commit hash. Rebuild an executable reporting an unknown
commit with VCS stamping or explicit linker metadata.

Development packages receive the same inventory and hash checks as releases;
there is no bypass. Changed skill files need new inventory digests. A changed
executable needs a new executable digest.

## Setup state

Setup records ownership at `~/.local/state/daim/setup.json`, independently of
recall configuration. This user-owned file survives package upgrades and
uninstall, allowing later removal and recovery.

State and backup directories below the home directory must be real directories,
without symlink components, and remain outside agent discovery directories.
Setup serializes writes with `setup.lock` in the state directory. Preview does
not create or acquire that lock; apply checks compatibility and revalidates the
planned decisions before and after acquiring it.

### Record format and meaning

| Field | Meaning |
| --- | --- |
| `schema_version` | Ownership-record format, initially integer `1`. Independent of the package manifest schema and release version. |
| `setup_revision` | Successfully applied setup procedure, initially integer `1`. Selects migrations, including behavior changes that preserve the record format. |
| `last_setup_version` | Version of the binary that last completed a setup operation. Diagnostic provenance from its build metadata. |
| `last_setup_commit` | Commit of that same binary. Diagnostic provenance from its build metadata. |
| `links` | Owned links, each with `agent`, `skill`, absolute `destination`, absolute `target`, and `source` containing `kind` and absolute `root`. |

Each target is the literal value written by `symlink`, retaining the stable
package prefix. Source kind is `package` or `checkout`. Package targets use
`<root>/share/daim/skills/<skill>`; checkout targets use `<root>/skills/<skill>`.
Validate these relationships and the supported agent destinations before trusting
the record for activation or removal.

The two revision fields decide compatibility and migrations. The version and
commit describe the last successful setup operation; they neither select
migrations nor identify the original activation version of every link.

### Check compatibility before writing

The first implementation understands record schema 1 and setup revision 1.
Both activation and removal apply these rules:

| Recorded state | Required behavior |
| --- | --- |
| No record | Treat existing links as unowned, even when they point to the package. |
| Missing, malformed, non-integer, or non-positive revisions | Refuse the operation. Do not assume a default revision or empty installation. |
| Either revision is newer than the binary understands | Refuse all personal writes, including backups and recovery changes. |
| Older revisions | Require an explicit supported migration path for both format and procedure. Refuse unknown older revisions. |

A refusal names the record, its revisions, and the supported revisions, and
explains the recovery action. For newer state, direct the user to install or run
a compatible binary and retry. This also applies to removal after uninstall.
Deleting the record or lowering its revisions is not a recovery procedure.

### Apply migrations with explicit scope

Migrations run only through an explicit setup operation with confirmation or
`--yes`. Removal can apply supported state
migrations without the old payload. Preview never migrates state, and
`--migrate` never bypasses compatibility checks.

Define migration paths by revisions and preconditions, rather than release
ordering or Git commits. Record schema and setup revision are independent
compatibility boundaries even though both start at 1.

A record-wide revision covers every entry and invariant it governs. A selection
of some agents or skills cannot advance it after migrating only that portion.
Migrate all covered state within the confirmed scope before advancing. If the
selection is too narrow, stop and explain the broader selection or recovery
needed. Do not silently change unselected activation links.

## Recovering an interrupted setup

Setup can change several files before it finishes. Before making those changes,
it must durably preserve the last successful ownership record and the information
needed for recovery. It keeps a separate progress journal for completed actions
and backup locations. A journal entry is durable when it has been saved so it
survives a crash.

Only after migrations and selected link changes succeed may setup atomically
commit the successful activation record. Configuration publication has its own
atomic retry behavior and does not delay that commit. At that point it
advances revisions and records the running binary's version and commit.
Successful removal also updates this provenance.

Keep recovery information until that commit is durable. Failure or interruption
must leave successful revisions and provenance unchanged. On first setup, an
interrupted attempt must not create a record claiming that revision 1 completed.
Concurrent setup operations must not overwrite each other's ownership or
recovery state.

### Recover a move into the backup folder

Before moving a conflict, setup durably journals the source path, backup path,
and the original object's device and inode from `lstat`. For a symlink it also
records the literal target. This records the object itself, without following
the link. After the move, setup syncs both parent directories before saving the
completion note. Successful setup revisions and provenance still wait for the
whole operation to finish.

On recovery, compare the journal with both locations:

| Observed state | Recovery action |
| --- | --- |
| Original identity remains at the source; backup is absent | Retry the move after confirmation. |
| Original identity is in the backup; source is absent | The move completed. Continue without moving or copying the backup again. |
| Original identity is in the backup; source contains a new entry | Preserve the backup. Apply the ownership rules to the new entry before continuing. |
| Backup is occupied by a different object, both locations contain the original object, or the original is missing from both | Preserve everything present and stop with manual recovery guidance. |
| Source changed and the backup does not contain the original identity | Preserve the source and stop; the earlier confirmation does not authorize moving the replacement. |

The pre-move identity is enough to recognize a completed rename because that
identity survives the move. Setup must never infer completion merely because a
backup filename exists. It does not restore or delete backup contents during
automatic recovery.

The progress journal is `~/.local/state/daim/setup.pending.json`, with its own
schema and setup revision checks. This binary reads journal schemas 1 and 2
and writes schema 2. The ownership record remains schema 1 and setup revision 1.
Schema 2 records planned link creations and can retain an original activation
journal inside a cancellation transition; older binaries must refuse it. The
retired `selection.skills` field is accepted only in schema 1 journals. Recall
configuration is not part of the activation journal.

The journal preserves the last committed ownership record, operation selections,
backup intents, and post-create link evidence.
Recover the journaled agents, destinations, skill inventory, and source before
rediscovery. Agent roots appearing or disappearing must not widen or block the
operation. A fresh unrelated activation waits until pending work completes.
Confirmed removal can cancel reconcilable pending activation as described below. Recovery
previews show frozen selections and any additional migration authorization needed.
Unknown or malformed journal versions refuse personal writes.

Before marking the journal ready, setup syncs the parent directories of link
changes identified by both the plan and journal evidence. This includes recovered
creations and already absent links whose deletion needs to become durable.
If a directory is gone, setup syncs its nearest existing ancestor without
recreating agent roots. A sync failure retains the unfinished journal and prior
successful record.

After all actions finish, setup durably marks the journal ready before publishing
the success record. If recovery finds that marker and the matching success
record, the operation completed and only journal cleanup remains. A new removal
can perform that cleanup without the old payload or original activation flags.
An intended success-record image without the ready marker is insufficient.

### Decide whether a link belongs to the interrupted operation

On the next explicit setup, diagnose pending work and preview recovery actions
before making changes. Committed links use the ownership checks described under
[Remove activation](#remove-activation). Newly created links require stronger
evidence because they have not yet entered the committed record:

| Evidence for a new link | Recovery action |
| --- | --- |
| Durable post-create journal entry and matching current link | Recover the link into the pending operation. |
| Destination is absent | An explicit setup rerun can retry creation. |
| Any combination of an intention, preflight absence, and a matching target, without a durable post-create entry | Preserve the link; require explicit conflict migration or manual recovery. |
| Filesystem identity or target differs from the journal | Preserve the destination and handle it as a conflict. |

A post-create entry must contain the absolute destination, literal target, and
the symlink's own device and inode from `lstat`, without following its target.
Recovery is allowed only if the current destination is still a symlink with that
same identity and exact `readlink` value. Recovering the link does not advance
successful revisions or provenance before the whole operation completes.
If syncing the new link's directory fails, setup attempts to save the observed
post-create identity before reporting the failure. Recovery still requires that
identity and target to match.

For example, setup may crash after `symlink()` succeeds but before its
post-create journal entry becomes durable. The link then exists, but setup
cannot establish ownership. It must leave the link untouched and identify the
uncertain path. The user can authorize `--migrate` with a backup preview or
recover it manually before setup manages it.

Throughout recovery, preserve user configuration, knowledge, backups, and links
whose targets have changed.

### Cancel pending activation

Preview cancellation with `daim setup --remove --preview`, then confirm with
`daim setup --remove` or use `--yes`. Cancellation needs neither the original
package nor checkout and does not rediscover agents. It removes committed links
under the normal target checks and includes newly created links only when durable
post-create device, inode, and target still match. Changed destinations are
preserved and reported. The intended final record does not establish ownership.

Setup reconciles backup identities but performs no outstanding activation moves,
restores no backups, and recreates no agent roots. It preserves all backups.
Completion reports cancellation separately and lists retained backups with their
original paths.
Before deleting a link, it durably replaces the pending journal with a schema 2
removal transition containing the original committed record, activation
evidence, and the reconciled moves that cancellation will not perform. Another
interruption resumes cancellation without mistaking its own link deletions for
lost backup objects. The original evidence
remains until the removal result is durable; no intermediate successful
activation record is published.

Unrecorded new links or ambiguous backup evidence stop cancellation with the
paths and the manual procedure below. A missing activation source alone does not
block cancellation. Resume diagnostics distinguish an unavailable source from a
request to switch to a different source.

### Clear an unchanged failed attempt

A caught failure of a fresh operation may clear its journal only when the process
knows that no relevant action succeeded and no earlier operation needs recovery.
Successful symlink creation or removal, backup rename, or successful-record
write retains recovery information even when a later journal
update or directory sync fails. Crashes and uncertain outcomes also retain it.
An empty completion list is insufficient evidence. Keep created directories and
report any failure to remove the journal durably. This rule lets an ordinary
permission refusal before the first link return to a usable state.

### Recover manually without losing evidence

The manual procedure has one copy, in the user guide: [Recover manually without
losing evidence](setup.md#recover-manually-without-losing-evidence). It applies
when cancellation reports an unrecorded link or ambiguous backup evidence, and it
preserves the ownership record, journal, and backups before anything moves.
