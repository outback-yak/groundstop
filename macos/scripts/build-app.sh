#!/bin/sh
# Builds Groundstop.app into macos/build/, with the Command Line Tools alone.
#
#   ./scripts/build-app.sh                 a release build
#   CONFIG=debug ./scripts/build-app.sh    a debug build, quicker to make
#   VERSION=0.2.0 ./scripts/build-app.sh   the version the app reports
#   CLI=none|bin|dist ./scripts/build-app.sh
#       which groundstop command the app carries for a Mac that has none:
#       dist  the release in ../dist (the command and its engine), the default when there is one
#       bin   ../bin/groundstop alone (it builds its engine from source when asked to start)
#       none  no command: the guide then gives the line that installs one
#
# The app is signed ad hoc: it runs on this Mac, and on another after
# "xattr -dr com.apple.quarantine Groundstop.app". A signature that changes
# with every build also means macOS asks again for the microphone after one.
set -eu
cd "$(dirname "$0")/.."
ROOT="$(cd .. && pwd)"
CONFIG="${CONFIG:-release}"
VERSION="${VERSION:-0.1.0}"
BUILD="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo 0)"

./scripts/build.sh -c "$CONFIG"
BIN="$(swift build --disable-keychain -c "$CONFIG" --show-bin-path)"

APP="build/Groundstop.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN/Groundstop" "$APP/Contents/MacOS/Groundstop"

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Groundstop</string>
  <key>CFBundleDisplayName</key><string>Groundstop</string>
  <key>CFBundleIdentifier</key><string>io.github.outback-yak.groundstop.app</string>
  <key>CFBundleExecutable</key><string>Groundstop</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$BUILD</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSMicrophoneUsageDescription</key><string>Groundstop listens while you hold the dictation key, turns what you say into text on this Mac, and puts it in the composer. The audio is never stored and never leaves this Mac.</string>
  <key>NSHumanReadableCopyright</key><string>Apache License 2.0</string>
</dict>
</plist>
PLIST

# The icon, drawn from the mark.
ICONSET="build/AppIcon.iconset"
rm -rf "$ICONSET"
swift scripts/make-icon.swift "$ICONSET"
iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppIcon.icns"
rm -rf "$ICONSET"

# The model catalog as it is now, for a Mac that cannot reach GitHub: the app
# reads the published one when it can (catalog/README.md).
if command -v go >/dev/null 2>&1; then
  (cd "$ROOT" && CGO_ENABLED=0 go run ./cmd/groundstop-catalog -o "$ROOT/macos/$APP/Contents/Resources/catalog.json")
else
  echo "no go: the app carries no copy of the model catalog" >&2
fi

# The groundstop command, for a Mac that has none: the guide copies it to
# ~/.local, as install.sh would, and starts the daemon from there.
# TARBALL names a release's tarball; else the newest in dist/.
TARBALL="${TARBALL:-$(ls "$ROOT"/dist/groundstop-*-darwin-arm64.tar.gz 2>/dev/null | tail -1 || true)}"
CLI="${CLI:-}"
if [ -z "$CLI" ]; then
  if [ -n "$TARBALL" ]; then CLI=dist; elif [ -x "$ROOT/bin/groundstop" ]; then CLI=bin; else CLI=none; fi
fi
case "$CLI" in
  dist)
    [ -n "$TARBALL" ] || { echo "no release in $ROOT/dist: run make dist, or use CLI=bin" >&2; exit 1; }
    mkdir -p "$APP/Contents/Resources/cli"
    tar -xzf "$TARBALL" -C "$APP/Contents/Resources/cli" --strip-components 1
    ;;
  bin)
    mkdir -p "$APP/Contents/Resources/cli/bin"
    cp "$ROOT/bin/groundstop" "$APP/Contents/Resources/cli/bin/groundstop"
    ;;
  none) ;;
  *) echo "CLI must be dist, bin or none" >&2; exit 1 ;;
esac

codesign --force --deep --sign - --identifier io.github.outback-yak.groundstop.app "$APP" 2>&1 | grep -v 'replacing existing signature' || true
codesign --verify --deep "$APP"

echo "Built $APP ($VERSION, build $BUILD, $CONFIG, command: $CLI)"
du -sh "$APP" | awk '{print "  " $1}'
