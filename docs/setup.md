# Set up daim for your agents

`daim setup` makes daim's skills available to Claude Code and Codex. It links
each supported skill into the agent's skill directory and records the links it
owns, so it can later update or remove them without touching anything else.
When no recall configuration exists, it can also create one from your
distribution's default sources.

This guide covers everyday use. The detailed rules are in the [package and setup
contract](package-contract.md).

## Activate the skills

First install the daim CLI as the [Quick start](../README.md#quick-start)
describes, and start each agent you use at least once, so that its
configuration directory exists. If you completed the whole Quick start, setup
has already activated the skills; use this guide to change or repair that.
Otherwise, preview the setup and apply it. If you installed daim from a
package, such as a Homebrew formula:

```sh
daim setup --preview
daim setup
```

Setup finds the package from the running executable. If it cannot, pass the
package prefix, the directory that contains `bin/` and `share/`:

```sh
daim setup --package /path/to/package-prefix --preview
daim setup --package /path/to/package-prefix
```

If you work from a clone of the daim repository, activate the skills from the
clone instead:

```sh
daim setup --checkout ~/git/daim --preview
daim setup --checkout ~/git/daim
```

Skill edits in the clone take effect when your agent reloads them. Setup checks
that the `daim` on your `PATH` is the binary you are running and that it
supports the same skills as the clone, so rebuild and reinstall the CLI after
pulling code changes.

Setup activates every supported skill for each agent whose configuration
directory exists: `~/.claude` for Claude Code and `~/.codex` for Codex. It
creates links under `~/.claude/skills` and `~/.agents/skills`. It never creates
an agent directory for an agent you have not installed. Adding links needs no
confirmation; the preview shows every change before it happens.

## Recall configuration

Setup never changes an existing recall configuration. It looks for one at the
path given by `--config`, then `DAIM_CONFIG`, then `~/.config/daim/config.yaml`.

When no configuration exists, what happens depends on your distribution:

- **With default sources**, setup configures them. It prefers a local clone of
  each source's repository, found in common development directories such as
  `~/git` and `~/src`. Otherwise it fetches a cached copy of just the selected
  files. Use `--search-root PATH` to search another directory, or
  `--bind-checkout NAME=PATH` to choose a clone yourself. In a terminal, setup
  can also ask where a missing clone is; pressing Enter keeps the cached copy.
- **Without default sources**, setup leaves configuration absent and shows how
  to create a personal bundle and the configuration that uses it.

If one default cannot be fetched, setup still configures the others, exits with
an error, and prints the exact declaration and `daim sync` command to add the
missing one after you fix access.

If no default can be fetched or used, setup leaves configuration absent, exits
with an error, and prints no declarations. If several clones match a default,
it also creates no configuration and lists the `--bind-checkout` choice to make.
Skill activation may already have completed in either case. Fix the reported
problem, or add the listed `--bind-checkout`, and run setup again. It keeps the
activated skills and creates the configuration.

See [Configure sources](sources.md) for everything else you can add.

## Migrate existing skills

Links that setup created and recorded are kept as they are. If a directory,
file, or link that setup did not create exists where setup wants to create a
link, setup reports a conflict and changes nothing. This happens, for example, when
you linked the skills by hand before. To let setup take over, preview and apply
a migration:

```sh
daim setup --migrate --preview
daim setup --migrate --yes
```

Add `--checkout` or `--package` as you would for activation. Setup moves each
conflicting entry to a backup under `~/.local/state/daim/setup-backups/` and
then creates its own link. Switching between a package and a clone works the
same way. Skills inside a project directory are never moved; remove those
yourself.

## Upgrade

After a package upgrade, existing skill links keep working: they point at the
package's stable location and follow the new version. Run `daim setup` again
after an upgrade to finish it. It activates skills that the new version added,
offers to clean up links to retired ones, and applies any change to its own
state that the new version needs. It asks for confirmation before removing
links or changing its state.

If you activated the skills from a clone, pulling or checking out another
version changes the skills in place. Rebuild and reinstall the CLI from the
clone, then run setup again with the same `--checkout` path. It links skills
that the new version added and offers to clean up links to retired ones, as
after a package upgrade.

Start a fresh agent session after upgrading, so instructions from the old
version do not linger in its context.

## Remove the skills

```sh
daim setup --remove --preview
daim setup --remove --yes
```

Removal deletes only the links that setup recorded and that still point where
setup left them. It keeps changed entries and reports them. It never deletes
backups, recall configuration, bundles, clones, caches, or query logs. Remove
the skills before uninstalling a package or deleting the clone you activated
them from. If you did that first, a compatible `daim` binary can still remove
the links.

## Hints from daim query

`daim query` may print one short line on stderr when setup needs attention, for
example after an interrupted run or when an installed agent is missing skills.
The hint names the command to run. It never changes your query results or
setup state. A `daim` built from source that has never run setup gets no hint,
since its skills may have been linked by hand.

## Recover an interrupted setup

If setup is interrupted, run the command that the hint or the error names. It
continues the same operation. To cancel an unfinished activation instead,
preview and run removal:

```sh
daim setup --remove --preview
daim setup --remove --yes
```

Cancellation keeps all backups and reports them with their original paths. It
does not need the original package or clone.

If cancellation reports a link it cannot prove setup created, or a backup it
cannot account for, it stops and names the procedure below. Follow it exactly.

### Recover manually without losing evidence

Use this procedure when cancellation reports an unrecorded link or ambiguous
backup. A compatible binary, permission to inspect and move the reported entries,
and enough storage for a preserved state copy are prerequisites. Stop all other
setup processes. If permissions caused the failure, have the directory owner
restore access first. Do not continue after any command fails.

Create an archive outside both setup state and agent discovery directories:

```text
mkdir -p ~/.local/state/daim-recovery
mktemp -d ~/.local/state/daim-recovery/recovery.XXXXXX
```

Use the printed directory wherever `<archive>` appears. Preserve all ownership,
journal, and backup evidence before moving anything:

```text
cp -R -P ~/.local/state/daim <archive>/state
```

Read the preserved journal and ownership record. Inspect each reported source,
backup, planned creation, and post-create destination without following symlinks.
Use `ls -ld` and `readlink` for symlinks. The source kind and root describe link
targets; do not move those package or checkout directories. Preserve user
configuration, bundles, checkouts, and unrelated files.

For every existing activation destination not proven by the committed record,
move the entry itself into a distinct, unused archive path. Include uncertain
new links and changed uncommitted entries. The following command moves a symlink
without moving its target; it also preserves a directory's complete contents:

```text
mv -n <uncommitted-destination> <archive>/uncertain-entry
```

Repeat with a different archive filename for each entry. Verify that every move
completed and that no destination was overwritten. Leave backup objects at their
original locations, including occupied or ambiguous backup paths. Their full copy
and journal evidence are also in the archive. Do not infer backup completion from
a filename or discard an object to make the journal agree. The procedure cannot
reconstruct an original object that was already missing.

Only after every uncommitted activation destination has been inspected and any
existing entry quarantined, all present backup/source objects are preserved, and
the committed record is unchanged may you retire the blocking journal. Move it
into the archive, preserving it rather than deleting it:

```text
mv -n ~/.local/state/daim/setup.pending.json <archive>/setup.pending.json
daim setup --remove --preview
daim setup --remove --yes
```

Removal can then finish using committed ownership without the missing activation
source. It preserves changed committed destinations and forgets missing links.
Keep the archive and backups until their owner has reviewed them. If working
activation is desired, restore or select an available source and run explicit
setup again, using `--migrate` for any remaining conflicts. Never lower revisions
or remove a journal without first satisfying these evidence-preservation checks.
