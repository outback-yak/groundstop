#!/usr/bin/env bash
# Builds a release of Groundstop for macOS on Apple silicon: one tarball that
# needs nothing else on the computer it is installed on (no Go, git or Rust).
#
#   scripts/dist.sh v0.2.0            writes dist/:
#     groundstop-v0.2.0-darwin-arm64.tar.gz
#     install.sh                      the installer (scripts/install.sh)
#     SHA256SUMS                      both of the above
#
# The tarball holds one folder, groundstop-<version>-darwin-arm64/:
#
#   bin/groundstop                    the binary
#   libexec/groundstop/engine/        Gondolin's engine, built here from the
#                                     commit scripts/runtime.sh pins, and the
#                                     libkrun runner, with an ENGINE stamp
#   LICENSE, licenses/                Groundstop's licence, and those of what
#                                     it ships of others (Gondolin, libkrun)
#
# "groundstop start" finds the engine beside the binary and copies it into
# the data directory instead of building it (internal/setup).
#
# It runs on a Mac with Apple silicon, with Go, git and cargo: a developer's
# or the release workflow's (.github/workflows/release.yml). GONDOLIN_SRC
# reuses a checkout of Gondolin, as for scripts/runtime.sh.
set -euo pipefail

die() { printf 'dist.sh: %s\n' "$*" >&2; exit 1; }

VERSION="${1:-}"
[[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || die "usage: scripts/dist.sh v<major>.<minor>.<patch>[-pre], not '${VERSION}'"
[ "$(uname -s)-$(uname -m)" = "Darwin-arm64" ] || die "a release is built on macOS on Apple silicon, where its engine runs"
for tool in go git cargo shasum tar; do command -v "$tool" >/dev/null || die "$tool is needed to build a release"; done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
NAME="groundstop-$VERSION-darwin-arm64"
OUT="$ROOT/dist"
WORK="$(mktemp -d)"; trap 'rm -rf "$WORK"' EXIT
STAGE="$WORK/$NAME"
mkdir -p "$STAGE/bin" "$STAGE/libexec/groundstop" "$STAGE/licenses"

echo "== groundstop $VERSION"
(cd "$ROOT" && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath \
  -ldflags "-s -w -X github.com/outback-yak/groundstop/internal/version.Version=$VERSION" \
  -o "$STAGE/bin/groundstop" ./cmd/groundstop)
got="$("$STAGE/bin/groundstop" version | head -1)"
case "$got" in *"$VERSION"*|*"${VERSION#v}"*) ;; *) die "the binary says '$got', not $VERSION";; esac

echo "== Gondolin's engine and the libkrun runner"
# runtime.sh builds them into a data directory of its own and stops there.
# Its Gondolin checkout stays in WORK unless GONDOLIN_SRC names one.
GROUNDSTOP_DATA_DIR="$WORK/data" GROUNDSTOP_ENGINE_ONLY=1 bash "$ROOT/scripts/runtime.sh"
cp -R "$WORK/data/engine" "$STAGE/libexec/groundstop/engine"
for f in gondolind gondolin ENGINE LICENSE krun-runner/bin/gondolin-krun-runner krun-runner/LICENSE; do
  [ -e "$STAGE/libexec/groundstop/engine/$f" ] || die "the engine has no $f"
done
# The runner must keep the entitlement that lets it use the hypervisor.
codesign -d --entitlements - "$STAGE/libexec/groundstop/engine/krun-runner/bin/gondolin-krun-runner" 2>/dev/null \
  | grep -q com.apple.security.hypervisor || die "the libkrun runner lost its hypervisor entitlement"

cp "$ROOT/LICENSE" "$STAGE/LICENSE"
cp "$STAGE/libexec/groundstop/engine/LICENSE" "$STAGE/licenses/gondolin-LICENSE"
cp "$STAGE/libexec/groundstop/engine/krun-runner/LICENSE" "$STAGE/licenses/gondolin-krun-runner-and-libkrun-LICENSE"
cat > "$STAGE/licenses/README" <<EOF
Groundstop $VERSION ships, in libexec/groundstop/engine, programs it did not write:

- gondolind and gondolin: Gondolin's native host engine and its command,
  built from https://github.com/earendil-works/gondolin at the commit in
  ENGINE. Apache-2.0: gondolin-LICENSE.
- krun-runner: the @earendil-works/gondolin-krun-runner-darwin-arm64 package
  from npm, as published, with libkrun (https://github.com/containers/libkrun).
  Apache-2.0: gondolin-krun-runner-and-libkrun-LICENSE.
EOF

echo "== $NAME.tar.gz"
mkdir -p "$OUT"
rm -f "$OUT/$NAME.tar.gz"
# COPYFILE_DISABLE keeps macOS's ._ files of extended attributes out.
COPYFILE_DISABLE=1 tar -C "$WORK" -czf "$OUT/$NAME.tar.gz" "$NAME"
cp "$ROOT/scripts/install.sh" "$OUT/install.sh"
(cd "$OUT" && shasum -a 256 "$NAME.tar.gz" install.sh > SHA256SUMS && cat SHA256SUMS)
du -h "$OUT/$NAME.tar.gz"
