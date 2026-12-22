#!/bin/sh
# Installs Groundstop on a Mac with Apple silicon, from a release on GitHub:
#
#   curl -fsSL https://raw.githubusercontent.com/outback-yak/groundstop/main/scripts/install.sh | sh
#
# It downloads the release's tarball, checks it against the release's
# SHA256SUMS, and puts two things in place, for your user only (no sudo):
#
#   ~/.local/bin/groundstop                  the binary
#   ~/.local/libexec/groundstop/engine/      the virtual machine engine it ships
#
# Nothing else is changed: not your shell's profile, not a running Groundstop.
# Run it again to update. Then: groundstop setup.
#
# Settings (environment):
#   GROUNDSTOP_VERSION  a release's tag, such as v0.2.0 (default: the latest, or
#                       the newest release candidate while there is no release)
#   GROUNDSTOP_PREFIX   where bin/ and libexec/ go (default: ~/.local)
#   GH_TOKEN            a GitHub token, for a repository that is private
#   GROUNDSTOP_FROM     a folder holding a release's files (scripts/dist.sh's
#                       dist/), to install without GitHub
#   GROUNDSTOP_REPO     owner/name of the repository (default: outback-yak/groundstop)
set -eu

REPO="${GROUNDSTOP_REPO:-outback-yak/groundstop}"
VERSION="${GROUNDSTOP_VERSION:-latest}"
PREFIX="${GROUNDSTOP_PREFIX:-$HOME/.local}"
TOKEN="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
FROM="${GROUNDSTOP_FROM:-}"

say() { printf '%s\n' "$*"; }
die() { printf 'groundstop install: %s\n' "$*" >&2; exit 1; }

# Real sandboxes run on macOS on Apple silicon only. A shell under Rosetta
# says x86_64, so ask the hardware.
[ "$(uname -s)" = Darwin ] || die "Groundstop's releases are for macOS on Apple silicon; on $(uname -s), build it from source (docs/INSTALL.md)"
[ "$(sysctl -n hw.optional.arm64 2>/dev/null || echo 0)" = 1 ] || die "this Mac has an Intel processor; Groundstop's virtual machines need Apple silicon (M1 or newer)"
for tool in curl shasum tar; do command -v "$tool" >/dev/null 2>&1 || die "$tool is missing"; done

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT INT TERM

# newest_candidate prints the tag of the newest published pre-release that is a
# version ("v..."; the release tagged "catalog" is not one), or nothing.
newest_candidate() {
  if [ -n "$TOKEN" ]; then
    curl -fsSL -H "Authorization: Bearer $TOKEN" -H "Accept: application/vnd.github+json" \
      "https://api.github.com/repos/$REPO/releases?per_page=30" -o "$TMP/list.json" 2>/dev/null || return 0
  else
    curl -fsSL -H "Accept: application/vnd.github+json" \
      "https://api.github.com/repos/$REPO/releases?per_page=30" -o "$TMP/list.json" 2>/dev/null || return 0
  fi
  n=0
  while tag="$(plutil -extract "$n.tag_name" raw -o - "$TMP/list.json" 2>/dev/null)"; do
    draft="$(plutil -extract "$n.draft" raw -o - "$TMP/list.json" 2>/dev/null || true)"
    case "$tag" in v[0-9]*) [ "$draft" = true ] || { printf '%s\n' "$tag"; return 0; } ;; esac
    n=$((n + 1))
  done
}

# The release's tag: as asked, or the latest.
if [ "$VERSION" = latest ]; then
  if [ -n "$FROM" ]; then
    VERSION="$(sed -n 's/.*groundstop-\(v[^ ]*\)-darwin-arm64\.tar\.gz$/\1/p' "$FROM/SHA256SUMS" | head -1)"
  elif [ -n "$TOKEN" ]; then
    curl -fsSL -H "Authorization: Bearer $TOKEN" -H "Accept: application/vnd.github+json" \
      "https://api.github.com/repos/$REPO/releases/latest" -o "$TMP/release.json" 2>/dev/null || true
    VERSION="$(plutil -extract tag_name raw -o - "$TMP/release.json" 2>/dev/null || true)"
  else
    # github.com/<repo>/releases/latest redirects to the latest release's tag.
    url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null || true)"
    VERSION="${url##*/}"
  fi
  # Before the first release there are only release candidates, which "latest"
  # leaves out: take the newest one, and say so.
  case "$VERSION" in
    v[0-9]*) ;;
    *)
      VERSION="$(newest_candidate)"
      [ -z "$VERSION" ] || say "There is no final release yet. Taking the newest release candidate, $VERSION."
      ;;
  esac
  case "$VERSION" in
    v[0-9]*) ;;
    *) die "found no release of $REPO (if the repository is private, set GH_TOKEN, for instance GH_TOKEN=\$(gh auth token))" ;;
  esac
fi
NAME="groundstop-$VERSION-darwin-arm64"
TARBALL="$NAME.tar.gz"

# fetch <file> copies one file of the release into TMP.
fetch() {
  if [ -n "$FROM" ]; then
    cp "$FROM/$1" "$TMP/$1" 2>/dev/null || die "$FROM has no $1"
  elif [ -n "$TOKEN" ]; then
    # A private repository's files are reached through the API, by id.
    [ -f "$TMP/tag.json" ] || curl -fsSL -H "Authorization: Bearer $TOKEN" -H "Accept: application/vnd.github+json" \
      "https://api.github.com/repos/$REPO/releases/tags/$VERSION" -o "$TMP/tag.json" || die "$REPO has no release $VERSION"
    i=0; asset=""
    while name="$(plutil -extract "assets.$i.name" raw -o - "$TMP/tag.json" 2>/dev/null)"; do
      if [ "$name" = "$1" ]; then asset="$(plutil -extract "assets.$i.url" raw -o - "$TMP/tag.json")"; break; fi
      i=$((i + 1))
    done
    [ -n "$asset" ] || die "release $VERSION of $REPO has no $1"
    curl -fL --progress-bar -H "Authorization: Bearer $TOKEN" -H "Accept: application/octet-stream" "$asset" -o "$TMP/$1" \
      || die "could not download $1"
  else
    curl -fL --progress-bar "https://github.com/$REPO/releases/download/$VERSION/$1" -o "$TMP/$1" \
      || die "could not download $1 of release $VERSION"
  fi
}

say "Groundstop $VERSION, for macOS on Apple silicon"
fetch SHA256SUMS
fetch "$TARBALL"
(cd "$TMP" && grep " $TARBALL\$" SHA256SUMS | shasum -a 256 -c - >/dev/null 2>&1) \
  || die "$TARBALL does not match the checksum its release publishes: nothing was installed"
say "Checked $TARBALL against the release's SHA256SUMS."

tar -xzf "$TMP/$TARBALL" -C "$TMP"
SRC="$TMP/$NAME"
[ -x "$SRC/bin/groundstop" ] && [ -f "$SRC/libexec/groundstop/engine/ENGINE" ] || die "$TARBALL is not laid out as a release of Groundstop"

# Each part is copied beside its place and then moved into it, so that an
# interrupted install leaves the previous one whole, and a daemon or a
# sandbox still running the old files keeps them.
mkdir -p "$PREFIX/bin" "$PREFIX/libexec/groundstop"
ENGINE="$PREFIX/libexec/groundstop/engine"
rm -rf "$ENGINE.new" "$ENGINE.old"
cp -R "$SRC/libexec/groundstop/engine" "$ENGINE.new"
[ ! -e "$ENGINE" ] || mv "$ENGINE" "$ENGINE.old"
mv "$ENGINE.new" "$ENGINE"
rm -rf "$ENGINE.old"
cp "$SRC/bin/groundstop" "$PREFIX/bin/groundstop.new"
chmod 755 "$PREFIX/bin/groundstop.new"
mv -f "$PREFIX/bin/groundstop.new" "$PREFIX/bin/groundstop"
rm -rf "$PREFIX/share/doc/groundstop"
mkdir -p "$PREFIX/share/doc/groundstop"
cp -R "$SRC/LICENSE" "$SRC/licenses" "$PREFIX/share/doc/groundstop/"

say ""
say "Installed $("$PREFIX/bin/groundstop" version | head -1)"
say "  $PREFIX/bin/groundstop"
say "  $ENGINE/"
say ""
case ":$PATH:" in
  *":$PREFIX/bin:"*) ;;
  *)
    say "$PREFIX/bin is not on your PATH. Add it for new terminals, then open one:"
    say ""
    say "  echo 'export PATH=\"$PREFIX/bin:\$PATH\"' >> ~/.zprofile"
    say ""
    ;;
esac
say "Next, set this Mac up: it checks memory and disk, installs what sandboxes run on,"
say "and suggests a model that fits. It asks before it changes anything."
say ""
say "  groundstop setup"
say ""
say "Was Groundstop already running? Move it onto $VERSION with: groundstop stop, then"
say "groundstop start. Sandboxes keep running meanwhile."
