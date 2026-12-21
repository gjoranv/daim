#!/usr/bin/env bash
#
# Checks that a release tag may be published, before anything is built:
#
#   - The tag is vMAJOR.MINOR.PATCH, optionally with a -prerelease suffix.
#   - Its commit is on origin/main.
#   - Its MAJOR.MINOR.PATCH is greater than every existing stable tag.
#
# Releases therefore only move forward, so the shared Homebrew update
# workflow, which treats the most recently published stable release as the
# latest, never proposes a downgrade. Prereleases are allowed for a version
# that has not been released yet and never update the tap.
#
# Usage: check-release-tag.sh <tag>
# Writes version= and prerelease= to $GITHUB_OUTPUT when it is set.

set -euo pipefail

readonly TAG="${1:?usage: $0 <tag>}"
# Each dot-separated prerelease identifier is non-empty, and a numeric one has
# no leading zero (SemVer 2.0.0, item 9). Build metadata is not accepted.
readonly PRERELEASE_ID='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
readonly SEMVER_RE="^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-$PRERELEASE_ID(\.$PRERELEASE_ID)*)?$"
readonly STABLE_RE='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

die() {
  echo "error: $*" >&2
  exit 1
}

[[ "$TAG" =~ $SEMVER_RE ]] || die "$TAG is not vMAJOR.MINOR.PATCH with an optional -prerelease suffix"
core="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}"
prerelease=false
[[ -n "${BASH_REMATCH[4]}" ]] && prerelease=true

git rev-parse -q --verify "refs/tags/$TAG" >/dev/null || die "tag $TAG does not exist"
git merge-base --is-ancestor "$TAG^{commit}" origin/main || die "$TAG is not on origin/main"

latest="$(git tag --list 'v*' | grep -E "$STABLE_RE" | grep -vxF "$TAG" | sed 's/^v//' | sort -V | tail -n 1 || true)"
if [[ -n "$latest" ]]; then
  highest="$(printf '%s\n%s\n' "$latest" "$core" | sort -V | tail -n 1)"
  if [[ "$core" == "$latest" || "$highest" != "$core" ]]; then
    die "$TAG is not greater than the latest stable release v$latest"
  fi
fi

echo "$TAG may be released (prerelease: $prerelease, latest stable: ${latest:+v}${latest:-none})"
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  echo "version=${TAG#v}" >> "$GITHUB_OUTPUT"
  echo "prerelease=$prerelease" >> "$GITHUB_OUTPUT"
fi
