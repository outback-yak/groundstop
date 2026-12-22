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

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/start-dark.png">
    <img src="docs/images/start-light.png" alt="The Mac app's start screen: a box to describe the task, set to a new folder and a sealed network." width="80%">
  </picture>
</p>

- **Your folder is copied in, never shared.** Nothing reaches it until you apply the changes.
- **The network is sealed by default.** The agent reaches its model and nothing else. Every
  request it makes is decided on your Mac, outside the machine, and written to a log.
- **It all stays on your Mac, the model too.** No account, no API key, no cloud.

> **This is a release candidate.** It works, and it has rough edges: see "Not built yet". Tell us
> where you got stuck: [open an issue](https://github.com/outback-yak/groundstop/issues).

## What you need

- A Mac with **Apple silicon** (M1 or newer). There is no Linux or Intel version yet.
- **24 GB of memory or more** for a built-in model. With 16 GB, you serve a small model yourself.
- **macOS 26** for the app. The command line does not need it.
- **30 to 45 GB of free disk**, most of it one model download of 25 to 38 GB.

Setup picks the model for you:

| Your Mac | Model | Download | Room for |
|---|---|---|---|
| 24 GB | Qwen4-35B-A3B at 2 bits (`qwen4-iq2xs`) | 24.5 GB | one sandbox |
| 32 or 36 GB | the same | 24.5 GB | four sandboxes |
| 48 GB | Qwen4-35B-A3B at 4 bits (`qwen4`) | 37.1 GB | three sandboxes |
| 64 GB or more | the same at 4 bits, faster (`qwen4s`: an unofficial fork of the Splash runtime, for macOS 26.4 or newer) | 37.9 GB | seven sandboxes or more |

[docs/REQUIREMENTS.md](docs/REQUIREMENTS.md) has the measurements behind this table, what 2 bits
cost, and the choices for 16 GB and 96 GB.

## Quick start

### The Mac app

1. **Download** `Groundstop-<version>.dmg` from the newest release on the
   [releases page](https://github.com/outback-yak/groundstop/releases).
2. **Drag Groundstop to Applications, and open it.** The app is not notarized yet, so the first
   time macOS says it cannot check it. Open System Settings › Privacy & Security and click
   **Open Anyway**.
3. **Follow the guide.** It installs what is needed, with no administrator password, and suggests
   a model for your memory. The model is the long wait; the rest takes a few minutes.
4. **Start a sandbox.** Say what the agent should do, and pick a folder. Its work comes back as
   changes you review before anything is written to that folder.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/review-dark.png">
    <img src="docs/images/review-light.png" alt="The review sheet: the agent's change to app.js as a diff, with Discard All and Apply All." width="80%">
  </picture>
</p>

### The command line

Install it. No `sudo`: it goes in `~/.local`, for your user only.

```bash
curl -fsSL https://raw.githubusercontent.com/outback-yak/groundstop/main/scripts/install.sh | sh
```

Set this Mac up. It says what it will do and asks once before it changes anything. If a step
fails, `groundstop doctor` says how to fix it.

```bash
groundstop setup
```

Start an agent on a copy of the folder you are in:

```bash
groundstop run . --task "Add a dark mode to this page."
```

`run` prints the sandbox's identifier. Look at what the agent changed, then take it:

```bash
groundstop sandbox diff <sandbox>
```

```bash
groundstop sandbox apply <sandbox>
```

`groundstop sandbox chat <sandbox>` talks to the agent, `groundstop sandbox discard <sandbox>`
drops its changes, and `groundstop web start` shows it all in your browser.
[docs/COMMANDS.md](docs/COMMANDS.md) has the rest.

## How it works

<p align="center">
  <img src="docs/architecture.svg" alt="How Groundstop fits together: the cli and web app talk to the daemon; one supervisor per sandbox runs a virtual machine, decides every request in its gateway and logs it; the model runs on your Mac; your folder is copied in and comes back as a change set you apply or discard." width="100%">
</p>

- Each sandbox is a virtual machine with its own copy-on-write disk, run by
  [Gondolin](https://github.com/earendil-works/gondolin)'s engine. The agent inside is pi.
- Nothing under `.git` is ever written back. Git hooks, `.envrc`, and editor and agent
  configuration are held until you release them. A file you changed meanwhile is a conflict, and
  is left alone.
- A sandbox can be given the package registries, a list of hosts, or the open network, and it asks
  before it widens.
- Any GGUF model on Hugging Face is one command away (`groundstop model add <owner/repo>`), and a
  model server you already run, such as Ollama or LM Studio, can be used as it is.
- There is also a mode that runs the agent on your Mac itself, for work that needs Xcode or your
  own browser. **It is not a sandbox**; it is off until you turn it on, and asks at every start.
  [docs/COMMANDS.md](docs/COMMANDS.md) says what it can reach.

What Groundstop defends against, what it does not, and which threats are still open are in
[docs/THREAT-MODEL.md](docs/THREAT-MODEL.md). To report a way through, see
[SECURITY.md](SECURITY.md).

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
  there the built-in model is the 2-bit one ([docs/REQUIREMENTS.md](docs/REQUIREMENTS.md)).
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

## Documentation

| | |
|---|---|
| [Requirements](docs/REQUIREMENTS.md) | Which Mac, which model, and what they take from memory. |
| [Install in detail](docs/INSTALL.md) | What is installed where, picking a version, building from source, removing it. |
| [Commands](docs/COMMANDS.md) | The commands used every day. |
| [Models](docs/MODELS.md) | Built-in models, your own, and model servers you run. |
| [Setup](docs/ONBOARDING.md) | What `groundstop setup` does, and when something is broken. |
| [The Mac app](macos/README.md) | What it shows, and how it is built. |
| [Architecture](docs/ARCHITECTURE.md) | How the parts fit together. |
| [Specification](docs/SPEC.md), [API](docs/API.md) | The contract. |
| [Threat model](docs/THREAT-MODEL.md) | What it defends against, and the evidence so far. |
| [Development](docs/DEVELOPMENT.md), [Contributing](CONTRIBUTING.md) | Building, testing, a demo with no virtual machine, and making a release. |

## Licence

[Apache-2.0](LICENSE).
