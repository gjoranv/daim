<img src="assets/logo.svg" alt="daim: durable AI memory" width="360">

# daim

Durable AI memory that outlives the session and stays under your control.

Every agent session starts with limited context. Useful decisions, discoveries,
and failed approaches are easily forgotten, so later sessions repeat the same
work. Much of that knowledge is already written down, but it is scattered
across documentation, notes, records, and plan issues in different
repositories. Agents and people need an easy way to find it, and to keep what
they learn without exposing material that should remain private.

`daim` searches the Markdown you already have, where it already lives:
documentation, notes, and records in your repositories, and GitHub issues that
hold plans and decisions. It reads these sources without converting them or
importing them into a separate store, and it never writes to them. What a
session learns that is worth keeping goes into **bundles**: directories of
Markdown files, normally kept in Git, that `daim` writes to.

`daim` is zero-infrastructure: there is no memory service, database, or vector
store to run. It works directly from files you control and is not tied to one
agent tool.

## The memory loop

daim is built around a loop: each session recalls what earlier sessions
captured, then captures what later sessions should know. Existing sources give
recall more to find, and promotion shares selected knowledge with your team.

```mermaid
flowchart LR
  subgraph Existing[Existing sources, read only]
    direction TB
    Docs[Markdown docs, notes, and records<br/>in your repositories]
    Plans[GitHub issues<br/>plans and decisions]
  end
  subgraph Bundles[Bundles daim writes]
    direction TB
    Personal[(Personal bundle)]
    Common[(Common bundle)]
    Personal -->|promote after review| Common
  end
  Agent[Agent session<br/>Claude Code or Codex]
  Docs -->|recall| Agent
  Plans -->|recall| Agent
  Common -->|recall| Agent
  Personal -->|recall| Agent
  Agent -->|capture| Personal
  classDef readonly stroke-dasharray: 5 4
  class Docs,Plans readonly
```

- **Recall** searches every configured source for the task at hand, existing
  sources and bundles alike. It shows compact results and fetches only the
  entries that matter. GitHub issues are searched in a local copy that `daim
  sync` refreshes.
- **Capture** distills durable knowledge from finished work into your personal
  bundle. It records useful context, such as decisions, gotchas, and failed
  approaches, not a transcript of the session. Nothing is written until you
  confirm the proposed entries.
- **Promote** moves selected personal entries into the team's common bundle
  through a pull request, and only the entries you have checked against their
  evidence.

The dashed sources are read only: recall reads them, and capture writes only to
bundles. The agent skills in this repository make the judgment calls in
Claude Code or Codex. The `daim` CLI provides the shared commands for finding,
reading, writing, and checking the knowledge.

Code remains the source of truth for what the software does. But it rarely
captures the full context around it: why a decision was made, which alternatives
failed, what was learned in operation, how behavior spans repositories, or which
processes and constraints shaped the result. This is the context daim preserves
and retrieves, without trying to replace code or conventional documentation.

## Knowledge you control

Existing sources keep their own format and ownership. A source can be a
directory of notes, one directory per project matched by a pattern, a
repository you have checked out, or a read-only cached copy of selected files
from a GitHub repository you do not keep checked out. Each source declares its
audience, and the agent skills use it to keep knowledge shared with a team from
depending on private material; see [Share without making everything
public](#share-without-making-everything-public).

Bundles hold the curated knowledge, one concept per Markdown file. They follow
the [Open Knowledge Format
(OKF)](https://github.com/GoogleCloudPlatform/open-knowledge-format/blob/main/SPEC.md),
including YAML frontmatter for classification and provenance. Git supplies
history, review, and a normal way to share a bundle.

Markdown is the system of record. Indexes and caches are derived or local state,
so deleting them does not delete the knowledge.

## Quick start

### Install daim

With [Homebrew](https://brew.sh) on macOS or Linux, install the latest release
from the project's tap:

```sh
brew install gjoranv/tap/daim
daim version
```

Homebrew installs the CLI and the agent skills, but does not activate the
skills; [Install the agent skills](#install-the-agent-skills) does that.

To modify daim or follow its main branch, install it from a clone instead. You
need Go 1.26.1 or newer:

```sh
git clone https://github.com/gjoranv/daim.git ~/git/daim
go -C ~/git/daim install ./cmd/daim
```

Make sure `~/go/bin` is on `PATH`. Keep the clone: setup links the agent skills
from it.

### Create a personal bundle

Create a personal bundle, then keep that directory in a Git repository you
control:

```sh
daim init ~/git/you/daim-personal
git -C ~/git/you/daim-personal init --initial-branch=main
git -C ~/git/you/daim-personal add .
git -C ~/git/you/daim-personal commit -m "Initialize personal daim bundle"
mkdir -p ~/.config/daim
```

A bundle can stay local. To keep a hosted copy that the skills synchronize,
add it as `origin` as
[Create and configure a bundle](docs/bundles.md#create-and-configure-a-bundle)
shows.

Configure it in `~/.config/daim/config.yaml`. Give the bundle's local checkout
a name under `checkouts`, then use that name in the source definition:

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

A named checkout path must be absolute or start with `~/`.

Check that daim can see it:

```sh
daim sources
```

### Install the agent skills

Start each agent you use at least once, so that its configuration directory
exists. Then preview the setup and apply it. After a Homebrew install:

```sh
daim setup --preview
daim setup
```

From a clone, pass its path, so that the skills come from the clone:

```sh
daim setup --checkout ~/git/daim --preview
daim setup --checkout ~/git/daim
```

Setup links every supported skill into `~/.claude/skills` for Claude Code and
`~/.agents/skills` for Codex, for each agent whose configuration directory
exists, and records the links it owns. The preview shows every change first.
Setup checks that the `daim` on your `PATH` is the binary you are running. From
a clone, it also checks that the CLI supports the same skills as the clone, and
skill edits in the clone take effect when your agent reloads them.

If you linked the skills by hand before, setup reports those links as conflicts
and changes nothing. Migrate them explicitly, adding `--checkout ~/git/daim` for
a clone; setup moves the old links to a backup under
`~/.local/state/daim/setup-backups/`:

```sh
daim setup --migrate --preview
daim setup --migrate --yes
```

`daim setup --remove` removes the links that setup created. See
[Setup](docs/setup.md) for previews, upgrades, removal, and recovery.

### Try the memory loop

Use the memory loop with short, natural requests. For example:

```text
Before work:  "Check what we know about cache invalidation."
After work:   "Anything to capture from this session?"
Next session: "What do we know about cache invalidation?"
```

The first capture gives a later session something to recall. Later captures
organize findings by concept rather than by session: they may update existing
knowledge, connect related entries, or create a new entry when needed.

## Agent skills

The five skills in [`skills/`](skills/) are agent-neutral and discover sources
from the local daim configuration:

| Skill | Purpose |
| --- | --- |
| [`daim-recall`](skills/daim-recall/SKILL.md) | Find and selectively read knowledge relevant to the current task. |
| [`daim-capture`](skills/daim-capture/SKILL.md) | Distill finished work into durable entries, personal-first by default. |
| [`daim-triage`](skills/daim-triage/SKILL.md) | Review an agent's built-in memory and preserve durable findings in a personal bundle. |
| [`daim-promote`](skills/daim-promote/SKILL.md) | Select and review candidates from the personal bundle for promotion to a common bundle. |
| [`daim-audit`](skills/daim-audit/SKILL.md) | Review what a capture, triage, or promotion wrote, with fresh context, before it is pushed or published. |

`daim-recall` at the start and `daim-capture` at the end are the normal daily
loop. After the Quick start, Claude Code users can [configure existing project
memory as staging](docs/sources.md#add-built-in-agent-memory-as-staging) and ask
the agent to triage it. Triage reviews the often noisy memory in a batch and
preserves selected durable findings in the personal bundle. It modifies migrated
memory files, so read the [sharing and migration
guidance](skills/README.md#sharing-and-migration) before running it.

## Share without making everything public

Every source declares an **audience**, which describes who may read it:

- `operator`: private to one person;
- `team`: shared with a group;
- `world`: publicly readable.

The audience broadens from private to shared to public, from top to bottom.
References may stay within an audience or point to a broader one, never to a
more private one. Private knowledge can therefore reference shared or public
sources, and shared knowledge can reference public sources. A shared entry that
cites a private note would be unusable to the rest of the team.

Blue boxes are bundles daim manages. Amber boxes are sources daim reads without
taking ownership of their format.

```mermaid
flowchart TB
  subgraph Operator["Private (operator)"]
    PB["Personal bundle:<br/>capture starts here"]
    PO["Private records, plans,<br/>and staging"]
  end

  subgraph Team["Shared (team)"]
    CB["Common bundle:<br/>share after review"]
    TO["Shared records, plans,<br/>and other sources"]
  end

  subgraph World["Public (world)"]
    WB["Third-party bundles"]
    WO["Public knowledge sources"]
  end

  PB -->|review and promote| CB
  CB ~~~ WB
  TO ~~~ WO

  style Operator fill:#f6f8fa,stroke:#8c959f,color:#24292f
  style Team fill:#f6f8fa,stroke:#8c959f,color:#24292f
  style World fill:#f6f8fa,stroke:#8c959f,color:#24292f
  style PB fill:#e1f5ff,stroke:#1565c0,color:#000
  style CB fill:#e1f5ff,stroke:#1565c0,color:#000
  style PO fill:#fff4e1,stroke:#e65100,color:#000
  style TO fill:#fff4e1,stroke:#e65100,color:#000
  style WB fill:#fff4e1,stroke:#e65100,color:#000
  style WO fill:#fff4e1,stroke:#e65100,color:#000
```

Capture is personal-first by default. The `promote` skill selects useful
personal entries, checks that they do not depend on private material, and moves
only the entries the responsible operator has checked against their evidence
into the common bundle. daim records that factual check as `verified` on each
entry before the common-bundle PR, after the change has been audited. Knowledge
that should remain private never needs to leave the personal layer.

When a capture proposal identifies an exceptional, clearly team-ready entry, you
may choose direct common capture. After the audit, the agent asks whether you
checked each entry against its listed evidence, records that factual
verification, then opens a PR to publish it. It never infers that choice
or pushes directly to the common bundle's default branch. Ordinary PR review
does not repeat the evidence check, though a reviewer may add their own
verification event after independently checking an entry. PR approval or merge
alone adds no event.

`audience` is classification, not access control. Keep private sources in
directories and repositories that only the intended readers can access. daim
reads whatever the local configuration points to.

## Bundles and other sources

A **bundle** is a directory tree daim manages. `daim init` creates one, `daim
catalog` maintains its generated entry lists, and `daim lint` checks its authoring
rules. The agent skills write curated knowledge into bundles.

Other configured sources remain under their existing ownership and format.
Examples include completed records, mutable work plans, repository
documentation, and an agent's built-in memory. The last category covers notes
the agent writes on its own, such as Claude Code's per-project memory.

daim reads these sources and does not write to them, with one exception: the
`daim-triage` skill changes agent memory configured as a staging source, after
you confirm the batch it proposes. It replaces each note it migrates into your
personal bundle with a stub. The stub keeps the note's original frontmatter,
adds a `superseded-by` field naming the destination bundle entry, and links to
that entry. The field deprioritizes the stub in recall. Triage can also delete
notes you agree to drop, write the decision and its reason into a note it
leaves in place, and repair links between notes. See [sharing and
migration](skills/README.md#sharing-and-migration) before running it.

Each source has two classifications:

| Field | Purpose |
| --- | --- |
| `audience` | Who may read it: `operator`, `team`, or `world`. |
| `role` | What it contributes: `bundle`, `docs`, `plans`, `records`, or `staging`. |

The roles are:

- `bundle`: curated, living knowledge that daim manages.
- `docs`: documentation that daim reads in its existing format.
- `plans`: mutable narratives of ongoing work.
- `records`: accounts of finished work kept unchanged once written, such as
  ADRs or postmortems.
- `staging`: unreviewed material awaiting curation.

Audience and role are independent. A records source, for example, may be
private, shared with a team, or public.

A GitHub plan source lets daim search issues used for ongoing work, such as
plans, decisions, and progress logs. `daim sync` refreshes a local copy, with
each issue body and comment as a separate searchable chunk. Plan sources are
optional. A setup can use file trees alone.

A file source can also read a repository you do not keep checked out, from a
read-only cached copy of selected files that `daim sync` refreshes. See [Read
repository files from a cache](docs/sources.md#read-repository-files-from-a-cache).

Issues structured as plans, for example with
[`claude-plan-skills`](https://github.com/gjoranv/claude-plan-skills), work best,
but any repository whose issues record ongoing work can be mirrored.

See [Working with bundles](docs/bundles.md) to create a bundle and capture,
review, correct, or share knowledge with your agent.

## Installation options

To upgrade a Homebrew installation, upgrade the package and run setup again:

```sh
brew upgrade gjoranv/tap/daim
daim setup
```

In a clone, check out a tagged release or pull main, then reinstall the CLI and
run setup again. The skill links point into the clone, so they follow the same
version:

```sh
git -C ~/git/daim checkout vX.Y.Z
go -C ~/git/daim install ./cmd/daim
daim setup --checkout ~/git/daim
```

Setup links any skill the new version added; see [Upgrade](docs/setup.md#upgrade).
`daim version` identifies the installed build. Start a fresh agent session after
upgrading or switching versions.

Run `daim setup --remove` before `brew uninstall daim` or before deleting the
clone, so that no skill links are left behind.

Each release also publishes package archives for macOS and Linux, on arm64 and
amd64. The test suite runs on Linux and macOS, but only the macOS arm64 package
is verified on its own platform before release; the other three are built but
not tested natively. A release may omit one of those three if its build fails.

Cached repository files need Git, and GitHub plan mirrors need the optional
[`gh`](https://cli.github.com/) CLI. `daim sync` uses your existing Git
credentials and `gh` authentication to refresh them. Local file trees, queries,
and fetches work offline, reading caches from the last successful sync.

## Configure

Follow [Configure sources](docs/sources.md) to build a setup from a personal
bundle through optional shared and external sources. The full commented
configuration is in [`config.example.yaml`](config.example.yaml). If you
already have a configuration, such as the one from the Quick start, copy only
the sources you need from the example rather than replacing the file.

When no configuration exists yet, you can start from the example. Copy it from
a Homebrew installation:

```sh
mkdir -p ~/.config/daim
cp "$(brew --prefix)/opt/daim/share/daim/config.example.yaml" ~/.config/daim/config.yaml
```

Or from a clone:

```sh
mkdir -p ~/.config/daim
cp ~/git/daim/config.example.yaml ~/.config/daim/config.yaml
```

Open `~/.config/daim/config.yaml` in your preferred editor. The example starts
with one active personal bundle source. Replace its checkout path, then
uncomment and edit any optional sources you want to add. Queries report an
unavailable source on stderr and continue with the usable ones; `daim sources`
shows which sources need repair.

Set `DAIM_CONFIG` to use another path. Configuration is strict, so unknown keys
and enum values fail with an error rather than being ignored.

Add only the sources useful to you. A solo setup needs just one personal bundle.
Add any existing knowledge sources you want daim to search alongside it, such as
a notes directory, repository documentation, or an agent's built-in memory. A
team also adds a common bundle for reviewed, shared knowledge.

## CLI

### Search and read

```sh
daim query exponential backoff     # search all sources
daim get personal:path/entry.md    # fetch a full entry by id
daim sync                          # refresh cached files and plan mirrors
```

### Manage bundles

```sh
daim init ~/git/you/daim-personal  # scaffold a bundle
daim catalog personal              # regenerate bundle catalogs
daim catalog --check personal      # report stale catalogs, write nothing
daim catalog --check               # the same for every generated bundle
daim lint personal                 # check one bundle
daim lint                          # check all bundles and references
```

Run `daim --help` for the complete command list. Add `--json` to read commands
for machine-readable output.

Query results are compact: title, description, id, type, audience, role, and
declared applicability. `daim get <id>` returns the full entry and its
provenance. See [Retrieval](docs/retrieval.md) for querying and fetching,
terminal and JSON output, matching, ranking, review status, grouping, and query
logging.

## Local state

The CLI may write three kinds of local state outside the knowledge repositories:

- a disposable cache for cached repository files and GitHub plan mirrors
- a JSONL query log for measuring recall frequency and distinguishing human
  from agent queries
- setup state under `~/.local/state/daim`: the record of the skill links setup
  owns, and backups of anything it migrated

The cache and query log paths come from the local configuration. None of this
state is part of a bundle, and none of it contains the authoritative knowledge.

## Project status

daim is maintained by Gjøran Voldengen as a personal open-source project. It is
not an official Vespa.ai product, and Vespa.ai provides no support for it.
Issues and pull requests are welcome; responses are best effort, with no
guaranteed response time. To report a security problem, see
[SECURITY.md](SECURITY.md).

daim is pre-1.0, so commands, configuration, and the bundle format can still
change between releases; the release notes describe what changed. The
contract files that `daim init` scaffolds into a bundle are seeds: daim never
changes a bundle's contract after `daim init`, so a bundle keeps the rules it
was created with. To see the rules a newer daim scaffolds, run `daim init` on an
empty directory and compare its `index.md` and `routing-taxonomy.md` with your
bundle's. Adopt the rules you want by editing your bundle's contract.

## Further reading

- [Configure sources](docs/sources.md): build a setup from personal memory,
  existing documentation, agent staging, shared knowledge, and plan issues.
- [Working with bundles](docs/bundles.md): create a bundle, capture and review
  knowledge with your agent, correct existing knowledge, and share selected
  entries.
- [Bundle reference](docs/bundle-reference.md): bundle contracts, entry format,
  lifecycle fields, catalogs, and linting.
- [Source reference](docs/source-reference.md): source declarations, scope
  enforcement, source views, and the cache lifecycle.
- [Setup](docs/setup.md): skill activation, initial configuration, upgrades,
  removal, and recovery.
- [Package and setup contract](docs/package-contract.md): for maintainers, the
  package format and the rules that setup follows.
- [Release daim](docs/releasing.md): for maintainers, publishing a release, how
  the Homebrew formula downloads it, and the tap hook.
- [Mirror daim into a distribution](docs/mirroring.md): for maintainers of a
  distribution, which files it shares with daim, how to check it, and how to
  mirror daim changes.
- [Retrieval](docs/retrieval.md): querying and fetching, output, ranking, review
  status, grouping, history, and recall frequency.
- [Agent skills](skills/README.md): everyday and occasional workflows, with
  links to the complete skill definitions.
- [`config.example.yaml`](config.example.yaml): complete configuration schema and
  source examples.

## License

daim is released under the [MIT License](LICENSE).
