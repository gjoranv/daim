#!/usr/bin/env bash
#
# Verifies a release archive on the platform it was built for, by running its
# executable. Cross-compiled packages are checked from build information on
# the build host; this check runs the real binary and the real setup verifier.
#
#   - The unpacked manifest equals the separately published manifest.
#   - `daim version --json` reports the manifest's version, commit, and state.
#   - The unpacked executable has the manifest's SHA-256 and executable bit.
#   - `daim setup --package <prefix> --preview` verifies the whole payload, in
#     an empty home directory that it must leave unchanged.
#
# Usage: verify-package.sh <archive> <manifest>

set -euo pipefail

readonly ARCHIVE="${1:?usage: $0 <archive> <manifest>}"
readonly MANIFEST="${2:?usage: $0 <archive> <manifest>}"

die() {
  echo "error: $*" >&2
  exit 1
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/unpacked" "$work/home"
tar -xzf "$ARCHIVE" -C "$work/unpacked"

root="$(basename "$ARCHIVE" .tar.gz)"
prefix="$work/unpacked/$root"
[[ "$(ls -A "$work/unpacked")" == "$root" ]] || die "archive must contain only the $root directory"

cmp "$prefix/share/daim/manifest.json" "$MANIFEST" || die "archived manifest differs from $MANIFEST"

[[ -x "$prefix/bin/daim" ]] || die "bin/daim is not executable"
want_hash="$(jq -r '.files[] | select(.path == "bin/daim") | .sha256' "$MANIFEST")"
have_hash="$(shasum -a 256 "$prefix/bin/daim" | cut -d ' ' -f 1)"
[[ "$have_hash" == "$want_hash" ]] || die "bin/daim has SHA-256 $have_hash; manifest has $want_hash"

reported="$("$prefix/bin/daim" version --json | jq -c '{version, commit, dirty: (.dirty // false)}')"
expected="$(jq -c '.identity | {version, commit, dirty: (.dirty // false)}' "$MANIFEST")"
[[ "$reported" == "$expected" ]] || die "daim version reports $reported; manifest has $expected"

# Setup discovers Claude Code from ~/.claude. Running from the empty home keeps
# skill directories in the caller's working tree out of its duplicate checks.
mkdir "$work/home/.claude"
before="$(cd "$work/home" && find . | sort)"
(
  cd "$work/home"
  env -i HOME="$work/home" PATH="$prefix/bin:/usr/bin:/bin" \
    "$prefix/bin/daim" setup --package "$prefix" --preview
)
after="$(cd "$work/home" && find . | sort)"
[[ "$before" == "$after" ]] || die "setup preview changed the home directory"

echo "verified $root: $reported"
