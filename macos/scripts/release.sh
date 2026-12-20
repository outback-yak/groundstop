#!/bin/sh
# Adds the Mac app to a release the workflow has published:
#
#   macos/scripts/release.sh v0.2.0-rc1
#
# downloads that release's tarball, checks it against the release's
# SHA256SUMS, builds Groundstop.app around it (so the app carries exactly the
# command and engine of the release), packs Groundstop-<tag>.dmg, and uploads
# it, with its line added to the release's SHA256SUMS. Needs gh, signed in to
# an account that can edit the repository's releases.
set -eu
cd "$(dirname "$0")/.."
TAG="${1:-}"
REPO="${REPO:-outback-yak/groundstop}"
case "$TAG" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "usage: macos/scripts/release.sh v<major>.<minor>.<patch>[-pre]" >&2; exit 2 ;; esac
command -v gh >/dev/null || { echo "gh is needed: brew install gh" >&2; exit 1; }

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
TARBALL="groundstop-$TAG-darwin-arm64.tar.gz"
gh release download "$TAG" -R "$REPO" -p "$TARBALL" -p SHA256SUMS -D "$WORK"
(cd "$WORK" && grep " $TARBALL\$" SHA256SUMS | shasum -a 256 -c -)

# The app reports the version without its pre-release part.
VERSION="${TAG#v}"
VERSION="${VERSION%%-*}"
NAME="Groundstop-$TAG"
TARBALL="$WORK/$TARBALL" CLI=dist VERSION="$VERSION" NAME="$NAME" ./scripts/package.sh

DMG="dist/$NAME.dmg"
"$(pwd)/build/Groundstop.app/Contents/Resources/cli/bin/groundstop" version | grep -F "$TAG" >/dev/null \
  || { echo "the app does not carry $TAG" >&2; exit 1; }
(cd dist && shasum -a 256 "$NAME.dmg") >> "$WORK/SHA256SUMS"
gh release upload "$TAG" -R "$REPO" "$DMG" "$WORK/SHA256SUMS" --clobber
echo "Added $NAME.dmg to $TAG: https://github.com/$REPO/releases/tag/$TAG"
