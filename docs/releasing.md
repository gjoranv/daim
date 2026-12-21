# Release daim

This guide is for maintainers who publish daim releases, including
organizations that build their own daim distribution. A release publishes
platform archives of the daim CLI and its skills, and a Homebrew formula for
them. The [release workflow](../.github/workflows/release.yml) builds,
verifies, and publishes every release. Each distribution decides how Homebrew
downloads its archives and which tap, if any, receives the formula.

The [package contract](package-contract.md#package-format-and-verification)
defines what each archive contains. Users install a release as the [Quick
start](../README.md#quick-start) describes and activate it with [`daim
setup`](setup.md).

## Publish a release

You need permission to push tags to the release repository. The workflow
publishes with its own token.

1. Merge the intended changes to `main`, then run the checks:

   ```sh
   go test ./...
   go vet ./...
   ```

2. Dry-run the release workflow on the commit you intend to release:

   ```sh
   gh workflow run release.yml --ref main
   gh run watch
   ```

   A dry run does everything a release does except publish. It tests, builds,
   and verifies the packages, uploads them to a draft release under a
   throwaway version such as `v0.0.0-dry-run.12`, checks the draft, and
   deletes it. It creates no tag, publishes nothing, and updates no tap, but it
   asks the [tap hook](#publish-to-a-tap) to check its credentials. Inspect the
   whole run before you tag. GitHub starts a manual run only for a workflow
   that exists on the default branch; with `--ref`, it runs that branch's
   version of the workflow.

3. Choose a version `vMAJOR.MINOR.PATCH` that is greater than every existing
   stable release. A suffix such as `-rc.1` makes a prerelease, which never
   updates a tap. Create the tag on the commit from the dry run and check it
   locally before you push it:

   ```sh
   git fetch origin --tags
   git tag -a vX.Y.Z <full-commit-sha> -m "daim vX.Y.Z"
   .github/scripts/check-release-tag.sh vX.Y.Z
   ```

   If the check fails, delete the local tag with `git tag -d vX.Y.Z` and choose
   again.

4. Push the tag:

   ```sh
   git push origin vX.Y.Z
   ```

   The workflow publishes the release when every check passes.

Published releases are final: the workflow never replaces a published release
or its assets. To correct a release, publish a new version. Enable immutable
releases in the repository settings so that GitHub enforces this as well.

### Why versions only move forward

The workflow refuses a tag that is not on `origin/main`, and a version that is
not greater than the latest stable release. There are no maintenance releases
of older versions. As a result, the most recently published stable release is
always the newest version, and a tap update that follows the latest release
never moves users back to an older version.

## What the workflow checks

Each run, whether a dry run or a release, goes through these checks in order.
A failed check stops the release before anything is published.

| Check | What it verifies |
| --- | --- |
| Tag | The tag is `vMAJOR.MINOR.PATCH` with an optional prerelease suffix, its commit is on `origin/main`, and its version is greater than every stable release. Dry runs skip this check. |
| Tests | `go test ./...` passes on Linux and on macOS. |
| Build | The CLI builds for macOS and Linux on ARM64 and amd64, and each build is packaged with the skills from the same commit. The packaging step refuses a release build from a modified checkout. |
| Native verification | On an Apple Silicon runner, the macOS ARM64 package runs and reports the expected version and commit, its files match its manifest, and `daim setup --preview` succeeds in an empty home directory without changing it. |
| Draft | Every asset is uploaded to a draft release, downloaded again, and checked against `SHA256SUMS` before the draft is published. |

macOS ARM64 is the required platform. If a build for another platform fails,
the release omits that platform, its formula declares the platform
unsupported, and the release notes list it as omitted. A build that succeeds
on another platform is not tested there.

The workflow tests and builds with the newest patch release of the supported Go
series that is available when it runs. `GO_VERSION` in the workflow names that
series. The `go` line in `go.mod` separately sets the oldest Go version that can
build daim, which instructions for building from source should state.

These are two policies. Releases can move to a newer Go series while the minimum
stays, as long as daim still builds and passes its tests with that minimum, and
the minimum can rise within the release series without changing `GO_VERSION`.
When you change either one, check that the other still fits, and update only the
settings and installation guidance that the change affects.

## Release assets

| Asset | Contents |
| --- | --- |
| `daim_<version>_<os>_<arch>.tar.gz` | One package: a single top-level directory with `bin/daim` and `share/daim/`. The version has no leading `v`. |
| `daim_<version>_<os>_<arch>.manifest.json` | A copy of the package's manifest, for checking a download before installing it. |
| `daim.rb` | The Homebrew formula for the archives in this release. |
| `SHA256SUMS` | Checksums of all the other assets. |

The release notes list which platforms were included, link to the Quick start
of the repository that published the release, and end with GitHub's generated
list of changes.

## Build a package locally

To try a package before releasing it, build and package the CLI with the
output outside your checkout. Go marks a build from a checkout with extra files
as modified.

```sh
out=$(mktemp -d); commit=$(git rev-parse HEAD)
go build -o "$out/daim" -ldflags "-X main.version=v0.0.0-dev -X main.commit=$commit" ./cmd/daim
go run ./internal/release/mkpackage -executable "$out/daim" -version v0.0.0-dev -commit "$commit" -kind development -out "$out"
```

On an Apple Silicon Mac, verify the package as the release workflow does:

```sh
.github/scripts/verify-package.sh "$out/daim_0.0.0-dev_darwin_arm64.tar.gz" "$out/daim_0.0.0-dev_darwin_arm64.manifest.json"
```

Render a formula for existing archives. Pass the GitHub `owner/name` of the
repository that publishes them; the formula's homepage and download URLs name
that repository. The download policy comes from this checkout's [formula
section](#choose-how-homebrew-downloads-the-archives):

```sh
go run ./internal/release/mkformula -repository owner/name -version v0.1.0 -out daim.rb daim_0.1.0_*.tar.gz
```

## Choose how Homebrew downloads the archives

The `formula` section of `distribution/defaults.yaml` decides how the
formula downloads release archives. The formula is rendered from the file in
the commit being released, so a change applies from the next release.

If your release repository is public, leave the section empty. Homebrew then
downloads the archives without authentication:

```yaml
formula: {}
```

If your release repository is private, Homebrew needs credentials to download
from it. Your tap then includes a download strategy: a Ruby class that fetches
GitHub release assets with those credentials. Name the file that defines it,
relative to the formula in your tap's `Formula/` directory, and the class:

```yaml
formula:
  require_relative: ../lib/download_strategy
  download_strategy: AuthenticatedReleaseDownloadStrategy
```

Set both fields or neither. The path may contain letters, digits, `_`, `-`,
and `.`, with `.` or `..` only as directory segments, and the class must be a
Ruby constant name. How the credentials reach each machine is up to the
distribution. For example, a managed Homebrew service such as Workbrew can
distribute them to the machines it manages, or each user can provide a token.

Whichever you choose, the formula only installs files. It never runs
`daim setup`, so personal setup stays with each user.

## Publish to a tap

The release workflow calls `.github/workflows/publish-tap.yml`, the tap hook.
Each distribution owns this file and replaces it to publish to its own tap.
A distribution without a tap keeps a hook that only reports that no tap is
configured. To see what your distribution's hook does, read its
`publish-tap.yml`.

The workflow calls the hook twice at most:

- **During a dry run**, with `dry_run: true`, while the packages are being
  built. The hook should check that its tap credentials work, without changing
  anything. This catches a missing or expired credential before a real release
  needs it.
- **After publishing a stable release**, with `dry_run: false`. The hook should
  update the tap with the release's formula asset, or propose the update for
  review.

The workflow does not call the hook for prereleases, or when publication
failed or was cancelled. It does call it when a release was published without
a secondary platform.

### Inputs

| Input | Type | Meaning |
| --- | --- | --- |
| `repository` | string | GitHub `owner/name` of the repository that published the release. |
| `tag` | string | The release tag, such as `v0.4.0`, or the throwaway tag of a dry run. |
| `version` | string | The version without the leading `v`. |
| `prerelease` | boolean | Whether the release is a prerelease. |
| `dry_run` | boolean | Check only; no release was published. |
| `formula_asset` | string | Name of the release asset that holds the formula, `daim.rb`. |

### Credentials and permissions

The workflow passes all of the repository's secrets to the hook, because only
the hook knows which ones it needs. The hook comes from the same commit as the
release workflow. If it calls another reusable workflow, pass that workflow
only the secrets it needs, by name. Repository and organization variables are
available to the hook as well.

The release workflow lets the hook's token read the release repository's
contents, which is enough to download the formula asset; the hook cannot raise
that. Publishing to a tap in another repository needs the tap's own
credentials, such as a GitHub App's key stored as a secret.

### Rules for a replacement hook

- In a dry run, change nothing: no tap branches, pull requests, or commits.
- Never update a tap for a prerelease, even if called with `prerelease: true`.
- Publish the formula exactly as the release contains it. To change the
  formula, change the renderer or the formula section and release again.
- Never change the release or its assets.

A failure in the hook fails the workflow run, but the release stays published.
Fix the cause, then update the tap yourself from the release's formula asset,
or let the next release update it.

## Verify an upgrade

The release workflow verifies each package on its own. It does not upgrade an
installed release. Before users upgrade, check that an activated installation
of the previous release moves to the new one cleanly. macOS ARM64 is the
required platform for this check as well.

Two checks cover this, and they prove different things:

| Check | Uses | Shows |
| --- | --- | --- |
| Archive rehearsal | The previous and new release archives, unpacked into a Homebrew-like directory | How the new daim treats skills that the previous release activated |
| Real upgrade | `brew upgrade` of an installed previous release | That Homebrew installs the new version, switches `opt/daim` to it, and removes the old version without breaking activation |

The rehearsal needs no tap, so run it after publishing and before the tap
update reaches users. The real upgrade needs the new formula in your tap. Run
it at least when the release adds or removes a supported skill in
`internal/payload/supported-skills.json`.

### Prepare a test home

Run every setup command in a separate home directory, never your own. Setup
writes skill links and its own state under the home directory it runs in. The
`.claude` and `.codex` directories make setup activate skills for both agents,
and the existing configuration keeps setup from creating one and fetching
sources:

```sh
work=$(mktemp -d); home=$work/home
mkdir -p "$home/.claude" "$home/.codex" "$home/.config/daim" "$work/notes"
printf '# Note\n\nUpgrade test.\n' > "$work/notes/note.md"
printf 'sources:\n  - name: notes\n    audience: operator\n    role: docs\n    path: %s\n' "$work/notes" > "$home/.config/daim/config.yaml"
shasum -a 256 "$home/.config/daim/config.yaml" > "$work/config.sha"
```

This helper runs a daim command from inside the test home, with `PATH`
limited to the package directory given as its first argument:

```sh
run() { (cd "$home" && env -i HOME="$home" TERM=dumb PATH="$1:/usr/bin:/bin" "$1/daim" "${@:2}"); }
```

### Rehearse with the release archives

Set `old` and `new` to the two versions without the leading `v`, and
`repo` to the `owner/name` of the release repository. Unpack the previous
release as Homebrew would install it, and activate it:

```sh
prefix=$work/brew
mkdir -p "$prefix/Cellar/daim" "$prefix/opt"
for v in "$old" "$new"; do
  gh release download "v$v" -R "$repo" -p "daim_${v}_darwin_arm64.*" -D "$work"
  tar -xzf "$work/daim_${v}_darwin_arm64.tar.gz" -C "$work"
  mv "$work/daim_${v}_darwin_arm64" "$prefix/Cellar/daim/$v"
done
ln -s "../Cellar/daim/$old" "$prefix/opt/daim"
run "$prefix/opt/daim/bin" setup </dev/null
```

Switch to the new version as `brew upgrade` would, then make the checks in
[Check the switch](#check-the-switch) with `bin=$prefix/opt/daim/bin`:

```sh
ln -sfn "../Cellar/daim/$new" "$prefix/opt/daim"
```

To remove the old version as `brew cleanup` would, delete
`$prefix/Cellar/daim/$old`.

### Upgrade an installed release

Start from a newly prepared test home, as in [Prepare a test
home](#prepare-a-test-home), even if you ran the rehearsal first. The
rehearsal's links point into its own directory, so setup would treat the
installed package as a different activation source and refuse without
`--migrate`. The rehearsal's cleanup also deletes the test home.

Install the previous release through your tap, and keep it pinned until the
test, so that no other `brew upgrade` run upgrades it first. If you also run
a development build of daim, keep the package unlinked as well: a linked
package can put its `daim` ahead of yours on `PATH`.

```sh
brew update
brew info <tap>/daim
run "$(brew --prefix)/opt/daim/bin" setup </dev/null
```

`brew info` should show the new version as stable and the old one as
installed. Then upgrade, keeping the old version installed:

```sh
brew unpin daim
HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_AUTO_UPDATE=1 brew upgrade <tap>/daim
```

Depending on the Homebrew version, the upgrade can link the new version even
when the old one was unlinked. Check `$(brew --prefix)/bin/daim`, and run
`brew unlink daim` again if you keep the package unlinked. Then make the checks
in [Check the switch](#check-the-switch) with
`bin=$(brew --prefix)/opt/daim/bin`. Remove the old version with
`brew cleanup daim`, and pin the package again with `brew pin daim` if you
keep it pinned.

### Check the switch

After the switch and before removing the old version:

1. `"$bin/daim" version --json` reports the new version and its commit. The
   executable's SHA-256 matches `bin/daim` in the release's
   `daim_<version>_darwin_arm64.manifest.json` asset.
2. Every link the previous release created keeps its target under
   `opt/daim/share/daim/skills/`. Links to skills that the new release still
   supports now resolve into the new version. A link to a skill that the new
   release removes no longer resolves, because the new version has no
   directory for it. Setup removes that link once you confirm, in check 4.
3. `run "$bin" setup --preview` plans only what the change in the supported
   skill list implies:
   - an added skill: one new link per agent, through `opt/daim`;
   - a removed skill: removal of its links, which setup applies only after
     confirmation or `--yes`, and never for a link the user replaced;
   - no change to the list: nothing.
4. Apply the plan:
   - If the release removes no skills, `run "$bin" setup </dev/null` exits 0.
     With input closed, a step that needs confirmation fails instead of
     waiting, so a 0 exit also shows that setup asked for nothing.
   - If the release removes a skill, that command exits 1 with `this
     operation requires confirmation or --yes`. Once the preview from check 3
     shows only the expected additions and removals, run
     `run "$bin" setup --yes`, and check that only the removed skill's links
     are gone.

   In both cases, `shasum -a 256 -c "$work/config.sha"` confirms that
   `config.yaml` is unchanged.

After removing the old version, check that every remaining link resolves and
that another `run "$bin" setup </dev/null` changes nothing. Then delete `$work`.

The [setup guide](setup.md#upgrade) describes the same upgrade from a user's
side.

### If the upgrade fails

Homebrew cannot switch back to an older version once `opt/daim` points to the
new one, and a tap offers only its current formula. Leave the new version
unlinked, or uninstall it, and correct the problem in a new release. To keep
other users from upgrading in the meantime, revert the formula in your tap.

## Update dependencies

In the daim repository, Dependabot proposes updates to the Go modules and to the
commit-pinned GitHub Actions every week, as `.github/dependabot.yml` configures.
A distribution can use its own update bot instead, as [In a
distribution](#in-a-distribution) describes. Dependabot's proposals are version
updates; Dependabot security updates are a separate repository setting. Review
each proposal like any other change; nothing merges automatically. Run the checks
from [Publish a release](#publish-a-release) on it, and for an action update,
check that the pinned commit and its version comment name the same release.

A dependency update can also raise the `go` line in `go.mod`, when the new
version needs a newer Go. That changes the minimum Go version, so decide it as
[What the workflow checks](#what-the-workflow-checks) describes rather than
merging it as a routine update.

The configuration file alone does not show that updates run. Until you have
seen Dependabot open proposals in the repository, keep checking for new
versions and updating by hand. That applies again to a new repository, even
one created from a copy of this one. For a Go module:

```sh
go get example.com/module@vX.Y.Z
go mod tidy
go test ./...
```

For an action, replace the pinned commit and its version comment together.

### In a distribution

A distribution keeps `go.mod`, `go.sum`, `.github/workflows/release.yml`, and
`.github/workflows/ci.yml` identical to the daim repository it is built from,
except that `go.mod` names the distribution's own module path. Make routine updates to
them in daim first, and bring the result into the distribution with the next
[mirror](mirroring.md).

If the distribution runs its own update bot, keep it reading these files, so
that it still detects and fixes security problems in them. To avoid a second
proposal for each routine update, the bot can hold routine updates to these
files for a maintainer's approval while security fixes still open at once.
Check that such a setting behaves this way before you rely on it.

A security fix may land in the distribution first. Record the distribution
commit and make the same change in daim before the next mirror or release.
Until then, the two copies differ, and that difference is drift to resolve,
not a distribution difference.
