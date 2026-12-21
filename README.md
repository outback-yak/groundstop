<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/lockup-on-dark.svg">
    <img src="assets/lockup-on-light.svg" alt="Groundstop" height="44">
  </picture>
</p>

# Groundstop

Groundstop gives a coding agent a computer of its own: a small virtual machine on your Mac. You
hand it a task and a folder. It works on a copy of that folder, talks to a model that runs on
your own Mac, and reaches nothing else unless you let it. When it is done, you read what it
changed and take it, or not.

- **Your folder is copied in, never shared.** Nothing reaches it until you apply the changes.
- **The network is sealed by default.** The agent reaches its model and nothing else. Every
  request it makes is decided on your Mac, outside the machine, and written to a log.
- **It all stays on your Mac, the model too.** No account, no API key, no cloud.
- **On a Mac, it is an app.** Download the disk image, drag Groundstop to Applications, and its
  guide sets up the rest: the daemon, the engine, a model that fits your Mac. Everything the app
  does, the `groundstop` command does too.
- **A 24 GB Mac is enough to start.** A MacBook Air serves Qwen4-35B-A3B, a 35-billion-parameter
  model, at 2 bits, with room for a sandbox beside it. A bigger Mac serves the same model at
  4 bits, faster and with more context ("Which Mac?" below).

<p align="center">
  <img src="docs/architecture.svg" alt="How Groundstop fits together: the cli and web app talk to the daemon; one supervisor per sandbox runs a virtual machine, decides every request in its gateway and logs it; the model runs on your Mac; your folder is copied in and comes back as a change set you apply or discard." width="100%">
</p>

The contract is in [docs/SPEC.md](docs/SPEC.md). What it defends against is in
[docs/THREAT-MODEL.md](docs/THREAT-MODEL.md). How the code fits together is in
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). How models are fetched and served is in
[docs/MODELS.md](docs/MODELS.md). How a new computer is set up is in
[docs/ONBOARDING.md](docs/ONBOARDING.md).

> **This is an early build.** The `gondolin` driver runs an agent in a real virtual machine
> (below), on an engine that its authors have not released yet, and parts of the specification
> are still missing: see "Not built yet". The `fake` driver isolates nothing.

## Which Mac?

Real sandboxes need a Mac with Apple silicon, M1 or newer. How much memory it has decides the
model, and the model decides how many sandboxes fit beside it. `groundstop setup` makes this
choice for you; this is what it chooses and why.

The recommended model is **Qwen4-35B-A3B**, in the largest form that leaves room for sandboxes.
Its three recipes are built in. On 96 GB there is room for a larger model as well.

| Your Mac | Start with | What it is | Download | Memory when served | Left for sandboxes |
|---|---|---|---|---|---|
| 24 GB | `qwen4-iq2xs` | 2 bits, text only, 65,536 tokens of context | 24.5 GB | 16.9 GB | about 5 GB: one sandbox |
| 32 or 36 GB | `qwen4-iq2xs` | the same | 24.5 GB | 16.9 GB | about 12 GB: four sandboxes |
| 48 GB | `qwen4` | 4 bits, reads images, 131,072 tokens of context | 37.1 GB | 35.2 GB | about 8.6 GB: three sandboxes |
| 64 GB | `qwen4s` | the same 4-bit files on Splash: faster, 400,000 tokens of context | 37.9 GB | 40.4 GB | about 18 GB: seven sandboxes |
| 96 GB or more | NemoChonk-Nano-95B-A7B, a preview with a setup of its own (below); `qwen4s` out of the box | Mistral's 95B model at 4 bits, reads images, 131,072 tokens of context | 63.3 GB | about 71 GB | about 16 GB: six sandboxes |
| 16 GB | a small model you serve yourself: "A smaller Mac" in [docs/MODELS.md](docs/MODELS.md) | | | | |

- **"Memory when served" is measured**, on an M2 Max, as the memory the model server holds after
  a long prompt. **"Left for sandboxes" is a sum**, not a run on each size of Mac: what
  Groundstop's rule leaves of 85% of memory after the model, with each sandbox counted at its
  most (2.6 GB at the default setting). "Memory" below has the measurements.
- **What 2 bits cost.** In this project's 20-task suite the 2-bit model passed as many tasks as
  the 4-bit one (39 of 40 each) and called tools as cleanly, but it wrote 73% more tokens and
  took about 1.5 times as long for the same work. The tasks take under a minute each, so this
  says nothing yet about runs of hours. It is served without the vision tower to save 2 GB, so
  the agent reads no screenshots. The numbers are in
  [docs/research/qwen4-memory-2026-12-18.md](docs/research/qwen4-memory-2026-12-18.md).
- **Why not 4 bits on 32 GB.** The 4-bit weights alone put 24.7 GB on the GPU. Served with the
  smallest useful context and no vision tower they held 28.7 GB, which leaves a 32 GB Mac no
  room for a sandbox.
- **`qwen4s` runs on an unofficial fork of Splash** for M1 and M2 Macs that one person
  publishes, and needs macOS 26.4 or newer. It writes about 1.6 times as fast as llama.cpp and
  holds eight conversations of 400,000 tokens in the memory llama.cpp needs for three of
  131,072. If you would rather use the official runtime, `qwen4` runs on any Mac from 48 GB up.
- **NemoChonk-Nano-95B-A7B on 96 GB or more** is Mistral's 95-billion-parameter preview. It is
  not built in yet, because no llama.cpp release can load it: it takes a llama.cpp you build
  yourself and a recipe you copy, five steps in "A bigger Mac" in
  [docs/MODELS.md](docs/MODELS.md). `groundstop setup` therefore suggests `qwen4s` there. On an
  M2 Max it passed Groundstop's model check and ran a sandbox's task, and it writes about a
  third as fast as `qwen4s`; whether it does an agent's work better was not measured.

Any other GGUF model is one command away (`groundstop model add <owner/repo>`), and a model
server you run yourself can be used as it is ("Models" below).

## Requirements

**Real sandboxes run on macOS on Apple silicon, and nowhere else yet.** The `gondolin` driver is
the only virtual machine driver there is. On an Intel Mac or on Linux the code builds, but there
is no driver: only the two-minute demo below works there, and it uses the fake driver, which
isolates nothing.

On a Mac with Apple silicon you need:

- **Nothing else to install first.** A release is one download: the Mac app's disk image, which
  carries the `groundstop` command and the virtual machine engine, already built; or, for the
  command line alone, the same command and engine as a tarball. No Go, git, Rust or Homebrew.
  (Building from a checkout instead needs Go, git and Rust's `cargo`: "Install in detail" below.)
- **macOS 26 (Tahoe) or newer for the app.** The command line needs no particular version
  beyond what the engine needs; `qwen4s` needs macOS 26.4 ("Which Mac?").
- **A model that fits your memory.** "Which Mac?" above says which to start with. Groundstop
  downloads it, checks every file against its checksum, and serves it for you.
- **Memory for the model and the sandboxes together.** "Memory" below has the figures.
- **Disk** for that model, and for the sandboxes: the disk every sandbox starts from is an 8 GB
  sparse file, of which each sandbox gets a copy-on-write clone. Each sandbox's machine gets
  4 virtual CPUs and 2G of memory unless its sandbox file says otherwise.

### Memory

Groundstop starts a model only when it fits in 85% of the computer's memory beside the models
that already run, and leaves the other 15% to macOS. **Sandboxes are not part of that check.**
What is left of the 85% after the model is yours to budget, and nothing stops you from starting
more sandboxes than fit.

What one sandbox takes from the computer, measured with the `gondolin` driver in December 2026:

| | Memory |
|---|---|
| The daemon and the web app, together | under 50 MB |
| A sandbox that has just started | about 0.2 GB |
| A sandbox whose agent is idle | about 0.4 GB |
| A sandbox with its browser open on one page | about 1.6 GB |
| A sandbox at most | its memory setting and about 0.4 GB more: 2.6 GB at the default of 2G |

- **The memory setting is a ceiling, not a reservation.** A sandbox takes what it has used, so a
  larger setting costs almost nothing until the agent needs it.
- **A running sandbox does not give memory back.** What it takes stays at the most it ever
  used, also after the browser is closed or a build has ended. Stopping the sandbox frees it.
  Whether macOS can take some of it back when memory runs short was not tested.
- **There is no swap in a sandbox.** A program that asks for more than the setting fails in the
  sandbox, and the computer is not affected.
- **2G is tight for the browser and a build at once.** Chromium alone took about 0.7 GB with one
  page open. Give such a sandbox more in its sandbox file: `memory = "4G"` under `[resources]`.

What a built-in model holds when it is served, measured on an M2 Max in December 2026 as the
memory the server keeps wired after a prompt of 34,000 tokens (and an image, where it reads
them):

| Model | Served as | Memory |
|---|---|---|
| `qwen4-iq2xs` | 2 lanes sharing 65,536 tokens, text only | 16.9 GB |
| `qwen4` | 3 lanes sharing 131,072 tokens, with the vision tower | 35.2 GB |
| `qwen4s` | 8 lanes of 400,000 tokens, with the vision tower | 40.4 GB |

- **Context is what costs.** On llama.cpp, memory grows faster than the context: the 4-bit
  model held 28.7 GB with 2 lanes sharing 65,536 tokens and 71.5 GB with 8 lanes sharing
  524,288. The recipes are sized so that each fits the Mac it is meant for; a larger context is
  a line in the recipe (`groundstop model edit`) once you know your memory allows it.
- **The 11.5 GB table in every Qwen4 download stays on disk.** It is read as it is needed and
  is not part of these figures, but it is faster when macOS has memory left to cache it.

What is left for sandboxes after the model, by the 85% rule. These are sums on the figures
above, not runs on such Macs. All figures are in billions of bytes, as the models' sizes are; a
Mac sold with 32 GB has 34.4 of them.

| Mac | With `qwen4-iq2xs` | With `qwen4` | With `qwen4s` |
|---|---|---|---|
| 24 GB | about 5 GB: one sandbox | does not start | does not start |
| 32 GB | about 12 GB: four sandboxes | does not start | does not start |
| 48 GB | about 27 GB | about 8.6 GB: three sandboxes | about 3.4 GB: one sandbox |
| 64 GB | about 41 GB | about 23 GB: nine sandboxes | about 18 GB: seven sandboxes |
| 96 GB | about 71 GB | about 52 GB | about 47 GB |

## Quick start

On a Mac with Apple silicon.

### The Mac app

1. **Download** `Groundstop-<version>.dmg` from the
   [releases page](https://github.com/outback-yak/groundstop/releases). Until the first release,
   the newest release candidate has it.
2. **Drag Groundstop to Applications, and open it.** The app is not notarized (that takes an
   Apple Developer ID), so the first time macOS says it cannot check it: open System Settings ›
   Privacy & Security and click **Open Anyway**, or run
   `xattr -dr com.apple.quarantine /Applications/Groundstop.app`.
3. **Follow the guide.** It shows what this Mac can run, installs the `groundstop` command and
   its engine under `~/.local` and starts the daemon (no administrator password), suggests a model
   for your memory and downloads it, and says where everything is kept on disk. Every step says
   what it will do first, and can be skipped.
4. **Start a sandbox:** say what the agent should do, in a folder of yours or a new one. The
   model it will use is at the left of the box you type in; click it to choose another. The
   agent's work comes back as changes you review before anything is written to your folder.

A newer copy of the app offers, on its Overview, to move the command and the daemon onto the
version it carries; sandboxes keep running. "Read Me First" on the disk image says the same,
with how to remove Groundstop. [macos/README.md](macos/README.md) says what the app shows and how
it is built.

### The command line

**1. Install the command.**

```bash
curl -fsSL https://github.com/outback-yak/groundstop/releases/latest/download/install.sh | sh
```

Until the first release there are only release candidates, which `latest` does not pick: name
one, as in
`curl -fsSL https://github.com/outback-yak/groundstop/releases/download/v0.1.0-rc3/install.sh | GROUNDSTOP_VERSION=v0.1.0-rc3 sh`.

The installer downloads the latest release, checks it against the checksums the release
publishes, and puts `groundstop` in `~/.local/bin` and its engine in `~/.local/libexec/groundstop`,
for your user only: no `sudo`, and nothing else changed. If `~/.local/bin` is not on your `PATH`,
it prints the line that adds it. Run it again to update. "Install in detail" below says what it
does, how to pick a version, and how to build from source instead.

**2. Set it up.** One command checks this computer and does what is missing, step by step:
it starts the daemon as a login service, installs what sandboxes run on (the engine, the agent
and the base disk, a few minutes), gets a model that suits this computer's memory and disk, and
starts a first sandbox. It says what it will do and asks once before it changes anything.

```bash
groundstop setup
```

```
1  ok    This computer          macOS on Apple silicon, 64 GB of memory, 212 GB of disk free
2  todo  The daemon             not running
                                by hand: groundstop start
3  todo  What sandboxes run on  not installed yet: engine, agent, base disk
                                by hand: groundstop start
4  todo  A model                qwen4s suits this computer: 38 GB to download, about 40 GB of memory when it runs
                                by hand: groundstop model pull qwen4s
5  wait  A first sandbox        after the steps above
```

- Run it again at any time. A step that is done is left alone, and a download goes on from
  where it stopped. `groundstop setup --check` only reports; `--yes` does not ask, for scripts.
- It suggests a model from this computer's memory and free disk ("Which Mac?" above), shows how
  each one fits, and lets you choose another, or none when you run a model server yourself.
  On a Mac with 16 GB nothing built in fits, and it says what to do instead.
- While the model downloads it prints a short tour: what the parts are and what crosses the
  line between a sandbox and your computer. `groundstop help tour` prints it again, and
  `groundstop help extend` says how to bring your own models, sandbox files, instructions and
  skills.
- When a step fails, `groundstop doctor` checks every part of the installation and says how to
  fix what is wrong. It works when the daemon does not.
- The web app shows the same steps on its Welcome page: `groundstop web start`.

**3. Or do the steps by hand.** They are the commands setup runs. `start` starts the daemon and
installs what sandboxes need. The model here is the one for a Mac with 24 or 32 GB, a download
of 24.5 GB; on 48 GB use `qwen4`, and on 64 GB or more `qwen4s` ("Which Mac?" above). `pull`
checks every file against its checksum and can be run again to resume.

```bash
groundstop start
```

```bash
groundstop model pull qwen4-iq2xs
```

```bash
groundstop model start qwen4-iq2xs
```

**4. Start a sandbox in a project folder.** The folder is copied in; the network is sealed.

```bash
groundstop run . --task "build a voxel pagoda in pagoda.html"
```

`run` prints the sandbox's identifier, and `groundstop ls` lists it. Talk to the agent:

```bash
groundstop sandbox chat <sandbox>
```

**5. Review what it changed, and take it or not.** Nothing reaches your folder until you apply.

```bash
groundstop sandbox diff <sandbox>
```

```bash
groundstop sandbox apply <sandbox>
```

`groundstop sandbox discard <sandbox>` drops the changes instead. `groundstop doctor` checks
every part of the installation and says how to fix what is wrong.

## Every day

Groundstop has three parts: the **daemon**, which runs the sandboxes; the **command line**,
`groundstop`, which does everything; and the **web app**, an optional page in your browser that
shows what the commands show. The commands follow that shape. On a Mac, the **Mac app** is the
way most people start ("Quick start"): a native window onto the same daemon, with everything the
web app has, plus what takes what memory and disk, tokens by model, and dictation on the Mac
([macos/README.md](macos/README.md)).

| | |
|---|---|
| `groundstop setup` | Set up a new computer, step by step, or see what is left to do (`--check`). |
| `groundstop doctor` | Check the installation, and say how to fix what is wrong. |
| `groundstop start` | Start the daemon. It keeps running: at every login, and again whenever it exits. The first time, it also installs what sandboxes need (below). |
| `groundstop stop` | Stop the daemon and the web app. Sandboxes keep running. |
| `groundstop status` | What is running: the daemon, the web app, sandboxes. |
| `groundstop web start` | Start the web app and open it in your browser, signed in. |
| `groundstop web stop` | Stop the web app, which signs every browser out. |
| `groundstop run`, `groundstop ls` | Start a sandbox in this folder (or with `--scratch`, in a new, empty one), and list sandboxes. |
| `groundstop sandbox show\|events\|stop\|start\|rm <sandbox>` | One sandbox. |
| `groundstop sandbox rename <sandbox> "name"` | Give a sandbox a name of your own. Without one, a sandbox gets the first words of its task at once, and then a short title from its own model (`[naming]` in `config.toml`, or Settings in the web app). |
| `groundstop sandbox chat\|send <sandbox>` | Talk to the agent in the terminal, or send it one message. |
| `groundstop sandbox diff\|apply\|discard <sandbox>` | What the agent changed: look at it, write it to your folder, or drop it. |
| `groundstop model ls\|pull\|start\|stop\|log\|check\|add` | The models Groundstop can download and serve: recipes with checksummed files ([docs/MODELS.md](docs/MODELS.md)). |
| `groundstop runtime ls\|install\|update\|use` | The programs that serve them: llama.cpp and Splash versions, checked by checksum. |
| `groundstop provider ls\|add\|rm\|start\|stop\|log` | Every model endpoint: the recipes above, servers you run yourself, and remote ones. |

- `start` installs a login service for your user (a launchd agent on macOS, a systemd user unit
  on Linux; no administrator rights) and returns when the daemon answers, and when the parts the
  driver is missing are installed. Run it again at any time: it says that Groundstop is running,
  or repairs it.
- `web start` signs your browser in with an address that works once, for 60 seconds. Nothing is
  kept in browser storage. In a project folder it opens at that folder's latest sandbox.
  `web start --print` prints the address instead of opening it. The web app listens on
  `127.0.0.1:4781`; put `[web]` and `port = <number>` in `~/.local/state/groundstop/config.toml`
  to move it.
- A `<sandbox>` is an identifier from `groundstop ls`, the start of one, or a sandbox's name:
  `groundstop sandbox stop 3f` is enough when one identifier starts with `3f`.
- `groundstop help`, `groundstop help web` and `groundstop help sandbox stop` explain the rest.
  `groundstop help tour` and `groundstop help extend` are two pages to read once.

### Agents on this computer, not in a sandbox

Some work needs the Mac itself: Xcode and its simulators, Homebrew's tools, your Chrome with its
GPU. For that, a sandbox can run its agent on this computer instead of in a virtual machine
(SPEC section 14.1). **It is not a sandbox.** The agent has your rights: it can read and change
any of your files, use your accounts and keys, and reach anything on the network, and it works
in the folder itself, so its changes land at once with no review. Groundstop neither limits nor
records what it does.

It is off until you turn it on, after reading that warning:

```bash
groundstop settings host-agents on
```

(or Settings in the web app or the Mac app). Then pick **On this computer** in the composer's seal
menu, or:

```bash
groundstop run --host
```

Every start asks again, with the warning and the folder; nothing of the answer is remembered. The
agent is told where it runs and gets skills written for the Mac (`macos-tools`, `checkpoint`
instead of commits to your repository, `pagecheck` with your Chrome). It needs Node.js 22.19 or
later on your `PATH`. Turn it off with `groundstop settings host-agents off`.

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
| `runtimes/`, `weights/` | The model runtimes and model files that `groundstop model pull` installs ("Models" below). |

A part that lives somewhere else is named in the `[gondolin]` table of `config.toml` in the
state directory, by absolute path: `gondolind`, `krun_runner`, `kernel`, `initrd`, `base_disk`,
`agent_dir`, and `pi_models`, an optional model list in pi's own format that is asked before
Groundstop's catalog. Without such a table nothing needs configuring. `start` installs only into
the data directory.

Then get a model (see "Models") and start a sandbox, as in the quick start. What happens:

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

## Models

[docs/MODELS.md](docs/MODELS.md) is the reference; this is the short form.

A model is a **recipe**: which files it is, where they come from with their checksums, which
runtime serves it and with what values. Three recipes are built in, all Qwen4-35B-A3B:
`qwen4-iq2xs` (2 bits) and `qwen4` (4 bits) on llama.cpp, and `qwen4s`, the 4-bit files on an
unofficial fork of Splash for M1 and M2 Macs that one person publishes. "Which Mac?" above
says which suits which Mac. Groundstop installs each runtime from its release, pinned by
checksum.

```bash
groundstop model ls
```

```bash
groundstop model pull qwen4-iq2xs
```

```bash
groundstop model start qwen4-iq2xs
```

`model start` returns when the model is loaded. The model server keeps running when the daemon
stops, as sandboxes do; `groundstop model stop` ends it, and `groundstop model log` prints what
it printed (`--follow` keeps printing). Each recipe is served at a port of its own, and a model
that does not fit in memory beside the ones that run is refused, or with `--switch` makes room.

Every recipe is also a **provider**, which is any model endpoint. A model server you run
yourself is added as one, and is used as it is and never stopped by Groundstop:

```bash
groundstop provider add mine --url http://127.0.0.1:11434 --model <the name your server answers to>
```

`groundstop model add <owner/repo>` makes a recipe for any other GGUF model on Hugging Face,
picking the largest quantization that fits this computer. On 16 GB, or for a model that is no
GGUF, serve it yourself and add it as a provider. Groundstop then assumes little about it (a
context of 32,768 tokens, text only, no thinking) unless a recipe says more.

A sandbox started from the Mac app or the API can name its provider. A sandbox file that names no
provider uses the only local one, or else the one that runs (one Groundstop runs, or a server you
run yourself, such as Ollama, while it answers), or else, when none or several run, the default that `config.toml` names (`[models]` with
`default = "qwen4s"`). A provider anywhere but on this computer is remote: it can be added and
listed, but no sandbox can use one yet, because the gateway does not handle secrets.

## What exists

- **One binary, `groundstop`**, written in Go, with the commands `setup`, `start`, `stop`, `status`,
  `web start|stop`, `sandbox run|ls|show|rename|events|chat|send|stop|start|rm` and the agent,
  network and workspace commands of [docs/API.md](docs/API.md), `provider
  ls|add|rm|start|stop|log|download`, `model ls|show|add|pull|check|start|stop|log|edit|rm`,
  `runtime ls|install|update|use|rm|trust`, `image agent|build|ls`, `settings`, `doctor`, `daemon`,
  `version` and `help`. Every command accepts `--json`. Exit codes are those of SPEC
  section 12: 0 success, 1 failure, 2 usage error, 3 the daemon is not running, 4 waiting on
  the user.
- **The login service** (SPEC section 3.2). `start` and `stop` install and remove it. Stopping it
  stops no sandbox. A state directory other than the default gets a service of its own, so a
  test directory cannot take over yours.
- **The web app and its sign-in** (SPEC section 13.1). A separate process serves the
  page on loopback and passes a signed-in page's calls to the daemon over the socket. It is
  signed in with a one-use code that becomes an `HttpOnly`, `SameSite=Strict` session cookie
  held in the web app's memory. The page has the sandboxes in a sidebar, the selected one's
  conversation with a composer, a details rail with the seal, the network log and the change
  set, and an overview of the host. It starts, stops, renames and removes sandboxes (rename
  from the More menu, the command palette, or a double-click on the title) and starts model
  servers. A new sandbox starts in a new, empty folder unless you pick one from the composer's
  attachments menu (the paperclip), which also attaches images to the first message. The
  composer also sets the seal a sandbox starts with: sealed, gated with the package registries,
  or open; it asks before it widens, and the next sandbox starts sealed again. Settings
  hold the appearance, notifications, how new sandboxes are named (by their model, by the first
  words of the task, or after the folder), the health checks and Sign out.
  It loads nothing from outside and never puts a sandbox's text into the page as markup.
- **Model providers and the model runner** (SPEC section 8), each in a package of its own.
  `internal/provider` is the list of local and remote providers in `config.toml`.
  `internal/modelrunner` starts and stops a local provider's model server, which outlives the
  daemon the way a sandbox does.
- **Model recipes and runtimes** ([docs/MODELS.md](docs/MODELS.md)). `internal/recipe` holds the
  recipes and runtimes and turns each recipe into a provider; `internal/hf` downloads from
  Hugging Face in ranges, resuming and verifying; `internal/gguf` reads a model's header;
  `internal/modelcheck` tries a served model the way an agent uses it.
- **The daemon.** It serves HTTP and JSON under `/v1` on a Unix socket, `groundstop.sock`
  (mode 0600), inside a state directory only you can enter (mode 0700). It has no TCP listener.
  It keeps no sandbox state in memory: the list of sandboxes is the content of
  `sandboxes/` in the state directory.
- **One supervisor process per sandbox.** The daemon starts it and lets go of it. A sandbox
  keeps running when the daemon stops or is killed, and the next daemon finds it again. A
  supervisor that crashes or is killed takes its own sandbox with it and nothing else.
- **The `gondolin` driver, the gateway and the pi adapter** (SPEC sections 7, 9 and 14), above.
- **Change sets** (SPEC section 6): the baseline made from your own files, collection, review,
  held paths, conflicts, apply with backups, and discard.
- **The sandbox file**, `groundstop.toml` (SPEC section 4). Every field has a default, unknown
  fields and unknown `spec` versions are refused, and a field that widens access (an open
  network, a folder outside the project, and so on) takes effect only after you accept it.
  Acceptance is bound to a hash of those fields and remembered per file and hash, so a file
  that changes is asked about again (SPEC 4.1).
- **The event log** (SPEC section 10): one append-only file of JSON lines per sandbox, numbered
  without gaps, also across supervisor restarts. Values that came from the guest sit under a
  key named `guest` and nowhere else. `GET /v1/sandboxes/{id}/events?after=<seq>` streams it as
  server-sent events.
- **A hostile-guest reader** (SPEC section 9). Everything a guest sends is bounded and checked:
  line length, text size, events per second, bytes per second. Malformed lines are dropped,
  unknown message types ignored. Hitting a bound is recorded as a `limit.hit` event and never
  stops the supervisor.

## Not built yet

SPEC section 18 lists every place where this implementation differs from the specification. In
short:

- OCI images by digest (`groundstop image pull|ls|rm` as SPEC sections 12 and 14 describe
  them). There is one base disk, built on this computer by `groundstop image build`.
- Remote providers and their secrets; the gateway's allow-list of model request fields.
- The `acp` and `command` adapters; `agent.adapter` accepts them and only `pi` runs.
- A driver for Linux or for Intel Macs, and `groundstop` with no arguments (SPEC section 12.1),
  which prints the usage.
- A built-in model for a Mac with 16 GB of memory, and one at 4 bits for a Mac with 32 GB:
  there the built-in model is the 2-bit one ("Which Mac?" above).
- NemoChonk-Nano-95B-A7B as a built-in model: it waits for a llama.cpp release that can load
  it ([docs/MODELS.md](docs/MODELS.md), "A bigger Mac").
- A rule's limits (ports, methods, paths, WebSocket) come from the sandbox file only: a host
  added to a running sandbox gets the defaults.
- The Linux service (systemd) is written and its unit file is tested, but it has not been run on
  a Linux machine. The macOS service has been run against launchd.

Two stand-ins remain, for tests and the demo below:

| Stand-in | What it is |
|---|---|
| The fake driver | Runs a plain local process where a virtual machine should be. **No isolation.** It is used only by tests or when the daemon is started with `--driver fake`, and every command that shows such a sandbox prints a warning. `start` never installs it as a service. |
| The stand-in guest | A hidden subcommand, `groundstop fake-guest`, that plays the agent over the supervisor's own guest protocol. It can also misbehave on request, to show a supervisor surviving it. |

## Install in detail

### From a release

```bash
curl -fsSL https://github.com/outback-yak/groundstop/releases/latest/download/install.sh | sh
```

A release is four files on the
[releases page](https://github.com/outback-yak/groundstop/releases). Three are made by
[.github/workflows/release.yml](.github/workflows/release.yml) from a tag; the disk image is
built on a Mac around that release's own tarball and added to it ("Making a release"):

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
| `GROUNDSTOP_VERSION` | A release's tag, such as `v0.2.0`. Without it, the latest release that is not a pre-release. |
| `GROUNDSTOP_PREFIX` | Where `bin/` and `libexec/` go. Default `~/.local`. |
| `GH_TOKEN` | A GitHub token, sent with the installer's requests. The repository is public, so none is needed; it is for a private fork, or when GitHub limits requests without one. |
| `GROUNDSTOP_FROM` | A folder with a release's files, to install without GitHub. |

To remove it: `groundstop stop`, then delete `~/.local/bin/groundstop`,
`~/.local/libexec/groundstop` and `~/.local/share/doc/groundstop`. What Groundstop keeps of
sandboxes and models is in the state and data directories ("Where things are").

The release's binaries are signed ad hoc, as the Go and Rust linkers sign them, not with an
Apple Developer ID, and are not notarized. macOS runs them as they are because `curl` does not
mark what it downloads as quarantined; a tarball downloaded with a web browser is, and macOS
then refuses to open its programs until you remove the mark
(`xattr -dr com.apple.quarantine <folder>`). The Mac app is signed ad hoc too, so a disk image
downloaded with a browser needs "Open Anyway" once (Quick start); the app clears the mark from
the command and the engine it installs.

### Making a release

Push a tag. A tag with a pre-release part (`v0.2.0-rc1`) makes a pre-release.

```bash
git tag v0.2.0 && git push origin v0.2.0
```

`scripts/dist.sh v0.2.0` builds the same files into `dist/` on a Mac with Apple silicon, Go, git
and cargo, and `GROUNDSTOP_FROM=dist sh dist/install.sh` installs them. GitHub's Macs cannot run
a virtual machine inside theirs, so the workflow tries the installer and the binary there, but
starts no sandbox: try a release candidate on a Mac before tagging the release.

Once the workflow has published the release, add the Mac app to it, on a Mac with the Command Line
Tools for macOS 26 and `gh` signed in:

```bash
macos/scripts/release.sh v0.2.0
```

It downloads the release's tarball and checks it against the release's `SHA256SUMS`, builds the
app around it, packs `Groundstop-v0.2.0.dmg`, and uploads it with its line added to
`SHA256SUMS`. The app is not built by the workflow: it needs Swift 6.2 and the macOS 26 SDK.

### From a checkout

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

## Build and test

You need Go 1.21 or newer. The only dependency outside the standard library is the TOML parser
`github.com/BurntSushi/toml`. Groundstop uses no cgo, and is built and tested with cgo switched
off:

```bash
make check
```

That runs the format check, `go vet`, the tests, and a Linux and macOS cross-build. The same by
hand:

```bash
CGO_ENABLED=0 go vet ./...
```

```bash
CGO_ENABLED=0 go test ./...
```

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
```

`CGO_ENABLED=0` is not decoration. With an old Go toolchain on a recent macOS (seen with
Go 1.21.1 on macOS 26), a binary linked with cgo enabled does not start at all: the system
refuses it with `missing LC_UUID load command`. Newer Go releases do not have this problem.

The tests in `cmd/groundstop` are end to end. The test binary is the `groundstop` binary: each test
starts a real daemon process on a state directory of its own, the daemon re-executes the binary
as one supervisor per sandbox, and each supervisor's fake driver re-executes it once more as
the guest. Only the virtual machine is missing. They show that:

- `start` and `stop` are one command each, refuse what they should (the stand-in driver, a
  daemon already running in a terminal), and `stop` leaves sandboxes running;
- a sign-in code works once; the web app gives nothing to a request with a foreign `Host` or
  `Origin`, or without a session; signing out and `web stop` end sessions; an idle web app
  stops by itself;
- a provider is added, started, stopped and removed with one command each; its model server
  outlives the daemon; a remote provider makes a sandbox file ask for acceptance;
- sandboxes survive a killed daemon and are found again by the next one;
- killing one supervisor leaves the other sandboxes and the daemon running;
- malformed, oversized and endless guest output never stops a supervisor and is recorded as
  `limit.hit`;
- the socket and the state directory have the required modes;
- a sandbox file with a widening field is refused without acceptance, accepted with the right
  hash, and asked about again after the field changes;
- event numbers have no gaps across supervisor restarts.

No test touches a real state directory: each sets `GROUNDSTOP_STATE_DIR`. No test installs a
real service or opens a real browser either: the test binary swaps both for stand-ins that
keep their records beside the test's state directory.

### On a real virtual machine

The suites that need a machine run against the `gondolin` driver, behind the `vm` build tag, so
`go test ./...` and continuous integration skip them. They need the data directory set up as in
"Real sandboxes" above, and macOS on Apple silicon:

```bash
make test-vm
```

- `internal/driver/gondolin`: the conformance suites of SPEC section 16. Probes run inside a
  guest and try to get out: to the host, to other hosts than the mode allows, around a rule, and
  through what the guest hands back as its workspace. A listener on the host that nothing may
  reach must stay silent.
- `internal/eval`: the agent kit (`internal/piext/kit.ts`) against a scripted model, in real
  sandboxes: repaired tool calls, the format, loop and length guards, and the kit switched off.

### Measuring agents

`groundstop-eval` (`make eval` builds `bin/groundstop-eval`) is a developer tool that measures
agents in Groundstop.

- `run` gives 20 small, realistic tasks to agents in sealed sandboxes through a running daemon's
  API, the same one the cli uses. It applies each agent's change set to a fresh project folder
  and grades it with a check the agent never sees, run on this computer and confined by
  `sandbox-exec` on macOS. It writes `results.jsonl` and a table of pass rate, time, tool calls
  and errors, the kit's interventions and cache reuse. Configurations compare thinking levels
  and the kit on and off, and runs are interleaved so that drift does not land on one of them.
- `selftest` proves, without a sandbox or a model, that every check fails the untouched folder
  and passes a reference solution.
- `toolcalls --server <url>` captures the agent's real request through the daemon and replays
  it against a model server, checking tool names, arguments against their schemas, call ids,
  markup that leaked into text and placeholder arguments, with optional prompt-cache tests.

Measure on the charger with the GPU otherwise idle, and keep `--parallel 1` for wall-clock
numbers: sandboxes share one model server.

## A two-minute demo

Everything below uses the fake driver. Nothing is isolated.

Build the binary and choose a throwaway state directory. Keep its path short: a Unix socket
path may be about 100 characters at most.

```bash
CGO_ENABLED=0 go build -o groundstop ./cmd/groundstop
```

```bash
export GROUNDSTOP_STATE_DIR=/tmp/groundstop-demo
```

**1. Start the daemon** in one terminal. It warns that the fake driver isolates nothing.

```bash
./groundstop daemon --driver fake
```

**2. Start a sandbox** in a second terminal (set `GROUNDSTOP_STATE_DIR` there too). With no
sandbox file, the defaults apply: this folder, a sealed network.

```bash
./groundstop run . --task "say hello"
```

```bash
./groundstop ls
```

Copy the identifier from the output into a variable, then look at the event log. What the
agent said is under `guest.`; what the host determined is not.

```bash
ID=$(./groundstop ls --json | sed -n 's/.*"id": "\(.*\)",/\1/p' | head -1)
```

```bash
./groundstop sandbox events $ID
```

**3. Stop the daemon** with Ctrl-C in the first terminal. The sandbox keeps running: `ls` now
exits with code 3, and the supervisor's own state file is still being written.

```bash
./groundstop ls; echo "exit code $?"
```

```bash
cat $GROUNDSTOP_STATE_DIR/sandboxes/$ID/state.json
```

Start the daemon again in the first terminal (`./groundstop daemon --driver fake`). It finds the
sandbox it never started:

```bash
./groundstop sandbox show $ID
```

**4. Ask for more than the default.** A sandbox file that opens the network is not started. It
is shown, with a hash, and the command exits with code 4.

```bash
mkdir -p /tmp/groundstop-open && printf '[network]\nmode = "open"\n' > /tmp/groundstop-open/groundstop.toml
```

```bash
./groundstop run /tmp/groundstop-open
```

At a terminal you can answer `y`. A script passes `--accept <hash>` instead. Change the file
afterwards and Groundstop asks again.

**5. Run a hostile guest.** This one sends valid messages as fast as it can, without end.
Other values to try: `garbage`, `longline`, `noline`, `stubborn`, `crash`.

```bash
mkdir -p /tmp/groundstop-flood && printf '[agent.env]\nGROUNDSTOP_FAKE_BEHAVIOR = "flood"\n' > /tmp/groundstop-flood/groundstop.toml
```

```bash
./groundstop run /tmp/groundstop-flood
```

Wait a few seconds, then look at any sandbox with `./groundstop sandbox show <sandbox>`: the supervisor is
still running, and "guest input" counts what was dropped. Its event log holds `limit.hit`
events and stays small:

```bash
./groundstop sandbox events <sandbox> --json | grep limit.hit | tail -3
```

**6. Look at it in the web app.** From the project folder of step 2, this prints a sign-in
address that works once; open it in a browser. (`./groundstop web start` without `--print` opens
your browser itself.) The page opens at that folder's sandbox, with its event log.

```bash
./groundstop web start --print
```

**7. Clean up.** `stop` and `rm` take one identifier each; `rm` asks first, because removing a
sandbox is final.

```bash
for id in $(./groundstop ls --json | sed -n 's/.*"id": "\(.*\)",/\1/p'); do ./groundstop sandbox stop $id; ./groundstop sandbox rm $id --yes; done
```

```bash
./groundstop web stop
```

Then stop the daemon with Ctrl-C and remove `/tmp/groundstop-demo`, `/tmp/groundstop-open` and
`/tmp/groundstop-flood`.

## Where things are

| Path | What |
|---|---|
| `cmd/groundstop` | The binary, and the end-to-end tests. |
| `cmd/groundstop-eval` | The developer tool that measures agents ("Measuring agents" above). |
| `internal/` | Everything else, one package per part: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) has the map. |
| `docs/SPEC.md`, `docs/API.md` | The contract: the sandbox file, the command line, the API. |
| `docs/THREAT-MODEL.md` | What Groundstop defends against, and the evidence so far. |
| `docs/MODELS.md` | Models: recipes, runtimes, downloads, and what each built-in model needs. |
| `docs/ARCHITECTURE.md` | How the parts fit together. Read it first. |
| `docs/research/` | Measurements, findings and decisions recorded while Groundstop was designed and built. |
| `site/` | The public documentation site: an Astro Starlight project whose pages are written from this README and `docs/` when it is built. [site/README.md](site/README.md) says how to build and preview it. |
| `scripts/runtime.sh` | Installs the `gondolin` driver's engine and guest kernel into the data directory. It is embedded in the binary (`scripts/scripts.go`), which `groundstop start` runs; `make runtime` runs it alone. |
| `scripts/dist.sh`, `scripts/install.sh` | Build a release, and install one ("Install in detail"). |
| `macos/` | The Mac app: a native window onto the daemon, with what takes what memory and disk, and dictation on the Mac. `make app` builds it, `make app-package` packs the disk image, `macos/scripts/release.sh` adds it to a release; [macos/README.md](macos/README.md) says how it is made and checked. |
| `assets` | The mark, wordmark, icons and social card. `python3 assets/build.py` regenerates them; `assets/index.html` shows them. |

The state directory is `$GROUNDSTOP_STATE_DIR`, else `$XDG_STATE_HOME/groundstop`, else
`~/.local/state/groundstop`. The data directory is `$GROUNDSTOP_DATA_DIR`, else
`$XDG_DATA_HOME/groundstop`, else `~/.local/share/groundstop`.

## Where it lives

The Go module is `github.com/outback-yak/groundstop`. Releases are on the
[releases page](https://github.com/outback-yak/groundstop/releases). The workflow in
[.github/workflows/ci.yml](.github/workflows/ci.yml) is set to run on every push to `main` and on
every pull request, and [.github/workflows/release.yml](.github/workflows/release.yml) on every
tag.

## Rules the code keeps

- The standard library, plus one TOML parser.
- No cgo, so that Groundstop ships as one static binary.
- Linux and macOS are equals: nothing platform-specific outside build-tagged files, and
  `GOOS=linux go build ./...` keeps working.
- Everything from a guest is hostile. Code that reads guest bytes bounds every read, checks
  every message, never puts a guest value into a path, a URL path or a command, and stores
  guest values only under the `guest` key of an event.
- A change to the sandbox file, the command line's `--json` output or the API is first a change
  to [docs/SPEC.md](docs/SPEC.md).

## Licence

[Apache-2.0](LICENSE).
