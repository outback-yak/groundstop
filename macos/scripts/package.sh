#!/bin/sh
# Packs macos/build/Groundstop.app for handing to someone else: a disk image
# with the app, a shortcut to Applications and a page of first steps, and the
# same app as a zip, with checksums, in macos/dist/.
#
#   ./scripts/package.sh            builds the app first (a release build)
#   SKIP_BUILD=1 ./scripts/package.sh
#
# The app is signed ad hoc and not notarized (that needs an Apple Developer
# ID): the first steps say how the other Mac is told to open it.
set -eu
cd "$(dirname "$0")/.."
VERSION="${VERSION:-0.1.0}"
[ "${SKIP_BUILD:-}" = 1 ] || VERSION="$VERSION" ./scripts/build-app.sh
APP="build/Groundstop.app"
[ -d "$APP" ] || { echo "no $APP: run ./scripts/build-app.sh" >&2; exit 1; }
[ -x "$APP/Contents/Resources/cli/bin/groundstop" ] || echo "note: this app carries no groundstop command (CLI=none); the other Mac must install one" >&2

OUT="dist"
# NAME is the files' name: Groundstop-v0.2.0-rc1 for a release candidate,
# whose app still reports a plain version (macOS wants numbers there).
NAME="${NAME:-Groundstop-$VERSION}"
rm -rf "$OUT"
mkdir -p "$OUT/stage"
cp -R "$APP" "$OUT/stage/Groundstop.app"
ln -s /Applications "$OUT/stage/Applications"
cp scripts/READ-ME-FIRST.txt "$OUT/stage/Read Me First.txt"
cp scripts/READ-ME-FIRST.txt "$OUT/Read Me First.txt"

hdiutil create -quiet -volname "Groundstop" -srcfolder "$OUT/stage" -ov -format UDZO "$OUT/$NAME.dmg"
ditto -c -k --keepParent "$APP" "$OUT/$NAME.zip"
rm -rf "$OUT/stage"
(cd "$OUT" && shasum -a 256 "$NAME.dmg" "$NAME.zip" > SHA256SUMS)

echo "Packed:"
ls -lh "$OUT" | awk 'NR>1 {print "  " $5 "  " $9 " " $10 " " $11}'
