#!/usr/bin/env bash
# Installs what the gondolin driver needs to run a machine into Groundstop's
# data directory (~/.local/share/groundstop unless GROUNDSTOP_DATA_DIR or
# XDG_DATA_HOME says otherwise):
#
#   engine/gondolind, engine/gondolin   Gondolin's native host engine and its
#                                       command, built from source with cargo
#   engine/krun-runner/                 the program that runs one libkrun machine
#   guest/kernel, guest/initrd          what boots a guest
#   guest/rootfs.ext4                   the stock root file system that
#                                       "groundstop image build" starts from
#
# Two parts are then made by Groundstop itself, in a machine:
#
#   groundstop image agent              installs pi, the agent, into agent/
#   groundstop image build              builds images/base.img
#
# Safe to run again: each step replaces what an earlier run left.
#
# Settings (environment):
#   GONDOLIN_ENGINE_DIR  an engine already built: gondolind, gondolin, ENGINE
#                      and krun-runner/, as a release of Groundstop ships it
#                      in libexec/groundstop/engine. It is copied, so neither
#                      git nor cargo is needed, and nothing is downloaded but
#                      the guest's kernel.
#   GONDOLIN_SRC       a checkout of Gondolin to build from. Without it the
#                      pinned commit is cloned into <data>/src/gondolin.
#   KRUN_RUNNER_DIR    a folder with bin/gondolin-krun-runner and lib/ to copy.
#                      Without it the pinned release is downloaded and checked.
#   GUEST_IMAGE        the Gondolin guest image to take the kernel and the
#                      stock root file system from. Without it the pinned
#                      release is used, and its build is checked: Gondolin
#                      names a build by the checksums of its files, and
#                      checks the files it downloads against them. An image
#                      named here is used as Gondolin resolves it, unchecked.
#   GROUNDSTOP_ENGINE_ONLY=1  stop after the engine and the runner, as
#                      scripts/dist.sh does to package them.
set -euo pipefail

GONDOLIN_REPO="https://github.com/earendil-works/gondolin.git"
GONDOLIN_COMMIT="b941ae92d3d538bd983bcd2699a5f7c4cbf433aa"   # main on 2026-12-07; gondolind is not in a release yet
RUNNER_VERSION="0.14.0"
RUNNER_SHA512="fvuhz1CZPaEbmXC0luZoXd1obAb0bjaaGJz33Jo63bhMlosYunAahItakh7cU0dnTlNFzufOSnpGOPqtuYjnpQ=="   # darwin-arm64
PINNED_GUEST_IMAGE="alpine-base:0.5.0"
PINNED_GUEST_BUILD="54dcf475-f250-58af-9aec-79b62dab0ad1"   # aarch64; what alpine-base:latest was on 2026-12-08
GUEST_BUILD=""
if [ -z "${GUEST_IMAGE:-}" ]; then GUEST_IMAGE="$PINNED_GUEST_IMAGE"; GUEST_BUILD="$PINNED_GUEST_BUILD"; fi

if [ -n "${GROUNDSTOP_DATA_DIR:-}" ]; then DATA="$GROUNDSTOP_DATA_DIR"
elif [ -n "${XDG_DATA_HOME:-}" ]; then DATA="$XDG_DATA_HOME/groundstop"
else DATA="$HOME/.local/share/groundstop"; fi

say() { printf '\n== %s\n' "$*"; }
die() { printf 'runtime.sh: %s\n' "$*" >&2; exit 1; }
# clone copies a file without copying its content where the file system can share it
clone() {
  rm -f "$2"
  if [ "$(uname -s)" = Darwin ]; then cp -c "$1" "$2"; else cp --reflink=auto "$1" "$2"; fi
}

[ "$(uname -s)-$(uname -m)" = "Darwin-arm64" ] || die "this script knows macOS on Apple silicon only; the Linux driver is not built yet"
mkdir -p "$DATA/engine" "$DATA/guest" "$DATA/images" "$DATA/agent"
chmod 700 "$DATA"
RUNNER="$DATA/engine/krun-runner"

if [ -n "${GONDOLIN_ENGINE_DIR:-}" ]; then
say "Gondolin's engine, as shipped ($GONDOLIN_ENGINE_DIR)"
E="$GONDOLIN_ENGINE_DIR"
for f in gondolind gondolin ENGINE krun-runner/bin/gondolin-krun-runner; do
  [ -e "$E/$f" ] || die "$E has no $f: not an engine a release of Groundstop ships"
done
for bin in gondolind gondolin; do
  install -m 755 "$E/$bin" "$DATA/engine/$bin"
done
rm -rf "$RUNNER"; mkdir -p "$RUNNER"
cp -R "$E/krun-runner/." "$RUNNER/"
for f in ENGINE LICENSE; do [ ! -e "$E/$f" ] || cp "$E/$f" "$DATA/engine/$f"; done
"$DATA/engine/gondolin" version
else
command -v cargo >/dev/null || die "cargo is needed to build Gondolin's engine (brew install rust)"

say "Gondolin's engine"
SRC="${GONDOLIN_SRC:-}"
if [ -z "$SRC" ]; then
  SRC="$DATA/src/gondolin"
  if [ ! -d "$SRC/.git" ]; then
    mkdir -p "$(dirname "$SRC")"
    git clone --filter=blob:none "$GONDOLIN_REPO" "$SRC"
  fi
  git -C "$SRC" fetch --quiet origin "$GONDOLIN_COMMIT" 2>/dev/null || git -C "$SRC" fetch --quiet origin
  git -C "$SRC" checkout --quiet "$GONDOLIN_COMMIT"
fi
[ -f "$SRC/native/Cargo.toml" ] || die "$SRC is not a checkout of Gondolin with its native engine"
have="$(git -C "$SRC" rev-parse HEAD 2>/dev/null || echo unknown)"
[ "$have" = "$GONDOLIN_COMMIT" ] || echo "note: building $have, not the pinned $GONDOLIN_COMMIT"
(cd "$SRC/native" && cargo build --release -p gondolin-cli -p gondolind)
for bin in gondolind gondolin; do
  install -m 755 "$SRC/native/target/release/$bin" "$DATA/engine/$bin"
done
cp "$SRC/LICENSE" "$DATA/engine/LICENSE"
"$DATA/engine/gondolin" version

say "The libkrun runner"
if [ -n "${KRUN_RUNNER_DIR:-}" ]; then
  [ -x "$KRUN_RUNNER_DIR/bin/gondolin-krun-runner" ] || die "$KRUN_RUNNER_DIR has no bin/gondolin-krun-runner"
  rm -rf "$RUNNER"; mkdir -p "$RUNNER"
  cp -R "$KRUN_RUNNER_DIR/bin" "$KRUN_RUNNER_DIR/lib" "$RUNNER/"
else
  tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
  url="https://registry.npmjs.org/@earendil-works/gondolin-krun-runner-darwin-arm64/-/gondolin-krun-runner-darwin-arm64-$RUNNER_VERSION.tgz"
  curl -fsSL "$url" -o "$tmp/runner.tgz"
  got="$(openssl dgst -sha512 -binary "$tmp/runner.tgz" | base64 | tr -d '\n')"
  [ "$got" = "$RUNNER_SHA512" ] || die "the runner's checksum is $got, not the pinned one: not installed"
  tar -xzf "$tmp/runner.tgz" -C "$tmp"
  rm -rf "$RUNNER"; mkdir -p "$RUNNER"
  cp -R "$tmp/package/bin" "$tmp/package/lib" "$tmp/package/LICENSE" "$RUNNER/"
fi
chmod 755 "$RUNNER/bin/gondolin-krun-runner"
ls "$RUNNER/bin" "$RUNNER/lib"
# What this engine is, so that a release can tell an engine of its own from
# an older one: the commit of Gondolin it was built from, and the runner.
printf 'gondolin %s\nkrun-runner %s\n' "$have" "${KRUN_RUNNER_DIR:-$RUNNER_VERSION}" > "$DATA/engine/ENGINE"
fi
cat "$DATA/engine/ENGINE"
[ -z "${GROUNDSTOP_ENGINE_ONLY:-}" ] || exit 0

say "The guest's kernel ($GUEST_IMAGE)"
# inspect fetches the image from Gondolin's registry when it is not here yet
assets="$("$DATA/engine/gondolin" image inspect "$GUEST_IMAGE" | sed -n 's/^assetDir: //p')"
[ -n "$assets" ] && [ -f "$assets/krun-kernel" ] || die "Gondolin did not say where $GUEST_IMAGE is"
if [ -n "$GUEST_BUILD" ] && [ "$(basename "$assets")" != "$GUEST_BUILD" ]; then
  die "$GUEST_IMAGE is build $(basename "$assets"), not the pinned $GUEST_BUILD: not installed"
fi
clone "$assets/krun-kernel" "$DATA/guest/kernel"
clone "$assets/krun-empty-initrd" "$DATA/guest/initrd"
clone "$assets/rootfs.ext4" "$DATA/guest/rootfs.ext4"
basename "$assets" > "$DATA/guest/BUILD"
echo "build $(cat "$DATA/guest/BUILD")"

say "Installed in $DATA"
# groundstop start runs this script itself, and the steps after it
[ -z "${GROUNDSTOP_SETUP:-}" ] || exit 0
echo "Next, with the groundstop command:"
[ -x "$DATA/agent/bin/pi" ] || echo "  groundstop image agent     install pi, the agent"
[ -f "$DATA/images/base.img" ] || echo "  groundstop image build     build the base disk"
echo "  groundstop doctor          check every part"
