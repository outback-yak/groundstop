---
name: macos-tools
description: Shell commands on the user's Mac - BSD versions of sed, date, stat, grep and friends that differ from Linux, Homebrew, Xcode and Swift builds, iOS simulators, and which Mac commands reach beyond your folder (open, osascript, defaults, screencapture, the clipboard). Use before writing shell commands that edit files in place, parse dates or file sizes, build Apple projects, or when a command works on Linux but fails here.
---

# macos-tools

You run on macOS, not Linux. The shell tools are the BSD ones, and some flags you know from Linux fail or do something else.

## BSD tools that differ

| Task | Linux habit | On this Mac |
|---|---|---|
| Edit a file in place | `sed -i 's/a/b/' f` | `sed -i '' 's/a/b/' f` (the empty argument is required), or use `edit` |
| Extended regex | `sed -r` | `sed -E` |
| Yesterday | `date -d yesterday +%F` | `date -v-1d +%F` |
| Parse a date | `date -d "2026-12-01"` | `date -j -f %F 2026-12-01 +%s` |
| File size | `stat -c %s f` | `stat -f %z f` |
| Modified time | `stat -c %Y f` | `stat -f %m f` |
| Perl regex | `grep -P` | not there: `grep -E`, or `rg` if installed |
| Absolute path | `readlink -f p` | `realpath p` |
| CPU count | `nproc` | `sysctl -n hw.ncpu` |
| Free memory | `free -m` | `vm_stat`, or `memory_pressure` |
| Ports in use | `ss -ltnp` | `lsof -nP -iTCP -sTCP:LISTEN` |
| Packages | `apt`, `apk` | Homebrew (`brew`), and only with the user's OK |

`timeout` is not part of macOS. Run anything that may hang with `job_start` and `job_wait`, which have their own timeouts. File names may contain spaces (`~/Library/Application Support`): quote every path.

## Where things are

- Homebrew's programs are in `/opt/homebrew/bin` on Apple silicon. `brew list` and `brew info <name>` only look; `brew install`, `upgrade` and `uninstall` change the Mac for every project, so ask first.
- Languages may be managed per user (`nvm`, `pyenv`, `rbenv`, `asdf`, `mise`). Use the version the project names (`.nvmrc`, `.python-version`, `.tool-versions`) and install packages into the project (`npm install`, a `.venv`), never globally.
- `xcode-select -p` says where the developer tools are. If it fails, the user has to install them; tell them.

## Apple projects

```bash
swift build                     # a Swift package
swift test
xcodebuild -list                # the schemes of a .xcodeproj or .xcworkspace in this folder
xcodebuild -scheme App -destination 'platform=macOS' build
xcodebuild -scheme App -destination 'platform=iOS Simulator,name=iPhone 17' test
xcrun simctl list devices available
```

- `xcodebuild` prints thousands of lines. Run it with `job_start` and read the end with `job_wait`, or pipe it to `tail -n 60`; search the log for `error:` first.
- Builds go to `~/Library/Developer/Xcode/DerivedData`, outside your folder. That is normal; do not delete it.
- A simulator takes memory and appears on the user's screen. Boot one only when the task needs it, and shut down the ones you booted (`xcrun simctl shutdown <id>`).
- Code signing for a real device, notarisation and the keychain are the user's. Build for the simulator or with `CODE_SIGNING_ALLOWED=NO` unless they ask for more.

## Commands that reach beyond your folder

These act on the user's Mac, not on files. Do not run them unless the user asked for that effect:

- `open` (opens apps, windows and browser tabs on the user's screen), `osascript` (controls other apps), `screencapture` (photographs the user's screen), `pbcopy` and `pbpaste` (their clipboard);
- `defaults write`, `launchctl`, `systemsetup`, `pmset` (system and app settings);
- `security` (the keychain), `sudo` (never);
- `kill`, `pkill` and `killall` on anything you did not start: `lsof -nP -iTCP:<port>` tells you what holds a port, and the answer to a port that is taken is another port.

`trash <file>` (macOS 15 and later) moves a file to the user's Trash, where they can get it back; prefer it to `rm` for anything that was not yours.
