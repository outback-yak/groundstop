# Install in detail

What the installer and the Mac app put on your Mac, how to pick a version or build from source, and
what `groundstop start` sets up. The short way is in the [README](../README.md).

## From a release

```bash
curl -fsSL https://raw.githubusercontent.com/outback-yak/groundstop/main/scripts/install.sh | sh
```

A release is four files on the
[releases page](https://github.com/outback-yak/groundstop/releases). Three are made by
[.github/workflows/release.yml](../.github/workflows/release.yml) from a tag; the disk image is
built on a Mac around that release's own tarball and added to it ([DEVELOPMENT.md](DEVELOPMENT.md), "Making a release"):

| File | What |
|---|---|
| `Groundstop-<version>.dmg` | The Mac app, with this release's `groundstop` and engine inside it, a shortcut to Applications, and "Read Me First". The app's guide installs the command and the engine as the installer does. |
| `groundstop-<version>-darwin-arm64.tar.gz` | `bin/groundstop`; `libexec/groundstop/engine/`, Gondolin's engine built at the commit `scripts/runtime.sh` pins, and the libkrun runner; the licences of both |
| `install.sh` | The installer, `scripts/install.sh` |
| `SHA256SUMS` | The checksums of the files above |

The installer refuses anything but macOS on Apple silicon, checks the tarball against
`SHA256SUMS` before it unpacks anything, and then replaces each part whole, so an interrupted
install leaves the previous one working. A running daemon keeps running on the files it started
from: `groundstop start` moves it onto the new version (sandboxes keep running). Its settings:

| Variable | What |
|---|---|
| `GROUNDSTOP_VERSION` | A release's tag, such as `v0.2.0`. Without it, the latest release, or the newest release candidate while there is no release yet. |
| `GROUNDSTOP_PREFIX` | Where `bin/` and `libexec/` go. Default `~/.local`. |
| `GH_TOKEN` | A GitHub token, sent with the installer's requests. The repository is public, so none is needed; it is for a private fork, or when GitHub limits requests without one. |
| `GROUNDSTOP_FROM` | A folder with a release's files, to install without GitHub. |

A newer copy of the Mac app offers, on its Overview, to move the command and the daemon onto the
version it carries. Sandboxes keep running.

To remove it: `groundstop stop`, then delete `~/.local/bin/groundstop`,
`~/.local/libexec/groundstop` and `~/.local/share/doc/groundstop`. What Groundstop keeps of
sandboxes and models is in the state and data directories ([DEVELOPMENT.md](DEVELOPMENT.md), "Where things are").

The release's binaries are signed ad hoc, as the Go and Rust linkers sign them, not with an
Apple Developer ID, and are not notarized. macOS runs them as they are because `curl` does not
mark what it downloads as quarantined; a tarball downloaded with a web browser is, and macOS
then refuses to open its programs until you remove the mark
(`xattr -dr com.apple.quarantine <folder>`). The Mac app is signed ad hoc too, so a disk image
downloaded with a browser needs "Open Anyway" once (Quick start); the app clears the mark from
the command and the engine it installs.

## From a checkout

For your own use, with Go 1.21 or newer:

```bash
make install
```

That builds the binary and copies it to `~/.local/bin/groundstop`, which needs no administrator
rights. `PREFIX=/usr/local make install` puts it elsewhere, and `make uninstall` removes it.
`groundstop version` says which commit the binary was built from, with `.dirty` when the
checkout had uncommitted changes. The installed binary is a copy, so a rebuild never changes it
under a running daemon; run `make install` again to move onto new code.

Such a binary ships no engine, so the first `groundstop start` builds it from source, which needs
git and Rust's `cargo` (`xcode-select --install`, `brew install rust`) and takes about two
minutes. To run real sandboxes, start the daemon next, which sets up the data directory as "Real
sandboxes" above describes.

## Real sandboxes: the `gondolin` driver

With this driver a sandbox is a libkrun virtual machine run by
[Gondolin](https://github.com/earendil-works/gondolin)'s native host engine, `gondolind`, and
its agent is pi, running inside the machine. Groundstop drives `gondolind` directly from Go; no
other runtime runs on the host.

After installing, one command sets it up and starts the daemon. On macOS on Apple
silicon the daemon uses the `gondolin` driver without being told (`--driver` names another):

```bash
groundstop start
```

The first time, `start` installs what a machine needs into the **data directory**,
`~/.local/share/groundstop` (or `$GROUNDSTOP_DATA_DIR`, or `$XDG_DATA_HOME/groundstop`), which
holds nothing of any sandbox. It runs only the steps whose parts are missing, so running it again
after an interruption goes on from there. This takes a minute or two:

- **Engine**: `scripts/runtime.sh`, which is part of the binary. A release ships Gondolin's
  engine already built (`gondolind` is not in a Gondolin release yet), and the step copies it;
  a binary built from a checkout has none, and the step builds the engine from source at a
  pinned commit, which needs git and Rust's `cargo`. Either way it installs the libkrun runner,
  checked against a pinned checksum, and fetches the guest's kernel and stock root file
  system. It knows macOS on Apple silicon only. In a checkout, `make runtime` runs it alone.
  When a new release ships another engine, the next `groundstop start` installs it.
- **Agent**: installs pi into `agent/`, inside a machine that can reach only the npm registry.
  Every guest sees it read-only at `/opt`. `groundstop image agent` runs it alone.
- **Base disk**: builds `images/base.img` inside a machine: Alpine with git, ripgrep, Chromium on
  software GL and playwright-core. `groundstop image build` runs it alone, and keeps the previous
  disk as `base.previous.img`; `groundstop image ls` lists the images.

The daemon is already running while `start` sets up, and refuses to start sandboxes until the
parts are in place; it then finds them without a restart. `groundstop doctor` checks every part,
and works while the daemon is not running.

| Data directory | What |
|---|---|
| `engine/` | `gondolind`, the `gondolin` command, and `krun-runner/`. |
| `guest/` | The guest's kernel, its initrd, and the stock root file system an image is built from. |
| `images/base.img` | The disk every sandbox starts from, as a copy-on-write clone. |
| `agent/` | pi. |
| `src/gondolin/` | The checkout of Gondolin the engine was built from. |
| `runtimes/`, `weights/` | The model runtimes and model files that `groundstop model pull` installs ([MODELS.md](MODELS.md)). |

A part that lives somewhere else is named in the `[gondolin]` table of `config.toml` in the
state directory, by absolute path: `gondolind`, `krun_runner`, `kernel`, `initrd`, `base_disk`,
`agent_dir`, and `pi_models`, an optional model list in pi's own format that is asked before
Groundstop's catalog. Without such a table nothing needs configuring. `start` installs only into
the data directory.

Then get a model ([MODELS.md](MODELS.md)) and start a sandbox, as in the README's quick start. What happens:

- The sandbox's disk is a copy-on-write clone of the base disk; a sandbox starts in well under a
  second. Your folder is copied in, never shared live.
- pi runs in RPC mode with Groundstop's own extensions, which are part of the `groundstop`
  binary and shown to the guest read-only at `/usr/local/lib/groundstop`: `gate.ts` asks before
  commands that delete, install or reach the network, `environment.ts` tells the model where it
  runs and what it can reach, and `kit.ts` repairs and guards the tool calls of weaker models,
  checks the syntax of files the agent changed, and gives it background jobs. Beside them are
  a web page checker (`pagecheck.mjs`) and a few skills; the workspace's `AGENTS.md` and
  `.agents/skills` are read too. None of them is a control; the controls are on the host.
- For a long task, `--until 8h` (or `07:30`, or `until` in the sandbox file's `[agent]` table)
  keeps the agent working: it is told the time left, and told to go on when it stops early.
- Every request the guest makes is decided by `internal/gateway` and written to the sandbox's
  event log as `net.decision`. A sealed sandbox reaches the model and nothing else. The model
  is reached under a fixed name; the guest never learns the provider's address, the two model
  calls are the only ones let through, and media in a model request must be inline.
- When the agent finishes a turn, when you ask (`groundstop sandbox collect`), and when the
  sandbox stops, the guest's workspace is copied out and compared with what was copied in. What
  changed waits as a change set: `groundstop sandbox diff` shows it, `apply` writes it to your
  folder, `discard` drops it. Nothing under `.git` is ever written back; git hooks, `.envrc` and
  editor and agent configuration wait until you release them; a file you changed meanwhile is a
  conflict and is left alone.
