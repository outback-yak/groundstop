#!/bin/sh
# Builds the Mac app's executable with Swift Package Manager. Needs the Command
# Line Tools only. Arguments are passed on to `swift build`.
set -eu
cd "$(dirname "$0")/.."
FLAGS=""
# Some installs of the Command Line Tools lack the C++ headers where the
# compiler looks for them; the SDK has them. One of FluidAudio's targets is C++.
if ! printf '#include <cmath>\n' | xcrun clang++ -fsyntax-only -x c++ - >/dev/null 2>&1; then
  SDK="$(xcrun --show-sdk-path)"
  FLAGS="-Xcxx -isystem -Xcxx $SDK/usr/include/c++/v1"
fi
# --disable-keychain: SwiftPM otherwise asks the Keychain for a GitHub password
# before it downloads FluidAudio's prebuilt part, and waits on the prompt.
# shellcheck disable=SC2086
exec swift build --disable-keychain $FLAGS "$@"
