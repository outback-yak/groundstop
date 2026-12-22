# Onboarding

How a new computer gets from an installed `groundstop` to a first sandbox, what the user reads on
the way, and why it is built this way. The command is `groundstop setup`; the web app shows the
same on its Welcome page; `groundstop doctor` is for when something is broken.

## What it has to do

A new user has four things to get right before anything works: a daemon that runs, a virtual
machine engine with its agent and base disk, a model of 25 to 38 GB that has to fit in memory
beside the sandboxes, and a first sandbox. Each was a command of its own, found by reading the README.
Onboarding makes that one command, which:

- **says where the computer stands** before it changes anything, one line per step;
- **says what it will do, and asks once.** Every question has a flag, and without a terminal it
  changes nothing;
- **can be run again.** A step that is done is left alone, and a download goes on from where it
  stopped;
- **suggests a model from this computer's memory and free disk**, shows the sums, and lets the
  user choose another, or none;
- **ends with what to do next**, the most useful lines last;
- **runs the commands the user would run.** It has no way of its own to do a step, so what it
  does can be done by hand, and what the user learns from it stays true.

## The steps

| | Step | Done when | Command that does it |
|---|---|---|---|
| 1 | This computer | Always, unless the platform has no virtual machine driver, which stops here. Memory, free disk and whether `groundstop` is on the `PATH` are shown as warnings; so are git and Rust's cargo when the engine is missing and this binary came from a checkout, which builds it from source (a release ships the engine). | |
| 2 | The daemon | It runs, as a login service or in a terminal, on this build. | `groundstop start` |
| 3 | What sandboxes run on | The engine, the agent and the base disk are installed. | `groundstop start` |
| 4 | A model | A model server answers: one Groundstop started, or one of the user's. | `groundstop model pull <id>`, `groundstop model start <id>` |
| 5 | A first sandbox | Any sandbox exists. | `groundstop run --scratch --task "…"` |

The computer is **ready** when steps 2 to 4 are done. The first sandbox waits for that.

```
groundstop setup            the steps, the plan, one question, then the steps
groundstop setup --check    only the report; exit code 4 while something is to do
groundstop setup --yes      no question: for scripts and for a second computer
groundstop setup --model qwen4       this model instead of the suggested one
groundstop setup --model none        leave the model out: I run a server myself
groundstop setup --no-sandbox        do not start a first sandbox
groundstop setup --json     the report as JSON (with --yes, after the steps)
```

- Without a terminal and without `--yes`, setup prints the steps and their commands, changes
  nothing, and exits with code 4.
- Progress goes where the commands it runs put it. The model's download runs in the daemon:
  Ctrl-C stops following it, not the download.
- While the first model downloads, setup prints the tour (below). There is nothing else to do
  for those minutes, and it is the one moment a new user reads it.
- When a step fails, setup stops, names `groundstop doctor`, and says that running it again
  goes on from there.

## Which model

Package `onboard` decides, from figures only:

- Models may use 85% of the computer's memory, the daemon's rule when a model starts. What a
  model leaves of that is for sandboxes: about 0.4 GB each when idle, 1.6 GB with the browser
  open, 2.6 GB at the most with the default setting (measured; [REQUIREMENTS.md](REQUIREMENTS.md), "Memory").
- A model is **usable** when it starts and leaves room for one sandbox at its most, and
  **comfortable** when it leaves room for two.
- The order of preference: a model that is running; one whose files are here; one whose download
  fits on the disk with 10 GB to spare; a comfortable one before a usable one; the default before
  the others; then the one its recipe prefers most (`prefer`), which is how the built-in recipes
  say that 4 bits are better than 2; the larger before the smaller.
- A download that does not fit on the disk is never started. Setup says how much to free.
- When nothing fits, the advice says so and names the two ways on: `groundstop model add` for a
  smaller model, or `groundstop provider add` for a server the user runs.

| Mac sold with | Suggested | Room for sandboxes |
|---|---|---|
| 16 GB | none built in | |
| 24 GB | `qwen4-iq2xs` | one |
| 32 GB | `qwen4-iq2xs` | four |
| 36 GB | `qwen4-iq2xs` | six |
| 48 GB | `qwen4` | three |
| 64 GB | `qwen4s` | seven |
| 96 GB | `qwen4s` | eighteen |

These are sums on the recipes' figures, each measured as the memory its server held on an M2 Max
([research/qwen4-memory-2026-12-18.md](research/qwen4-memory-2026-12-18.md)), tested in
`internal/onboard`, not runs on such Macs.

## What the user reads

- **`groundstop help tour`**: the problem Groundstop solves, the six parts (the command, the
  daemon, a sandbox, the gateway, the model, the web app), what crosses the line in each
  direction, and where things are on disk. About forty lines.
- **`groundstop help extend`**: the sandbox file, your own model (a recipe or a provider),
  instructions and skills in the project, what a sandbox does not load on purpose (the agent's
  own extensions and anything from outside the project), the base disk, and `--json` and the API.
- The last lines of setup: `run`, `ls`, `web start`, the two topics, `doctor`.

## The web app

The Welcome page (`/welcome`) reads `GET /v1/onboarding`, the report setup prints, and shows:
the five steps with their state and the command for each, with a button to copy it; how each
model fits this computer; what Groundstop is; how to make it yours; and the doctor. It looks
again every few seconds while a step is to do, so a download that ends in a terminal shows here.
It does no step itself, except through what the web app already has: the models sheet downloads
and starts a model, and New sandbox starts one.

A first visit to the web app lands on Welcome for as long as something is left to set up, and on
the overview after that. The page is plain files built into the binary, like the rest of the web
app: no build step, nothing fetched.

## The Mac app

The Mac app ([macos/README.md](../macos/README.md)) has a setup guide that reads the same report
and opens by itself on a Mac that is not set up; Help › Setup Guide opens it again. Its steps:
what Groundstop is; what this Mac can run; the daemon and what sandboxes run on; a model;
dictation; where files are kept; ready.

- It does no step in a way of its own. The daemon and the parts are `groundstop start`, run for
  the user with its output shown; a model is the same download and start the models sheet of the
  web app uses; the first sandbox is New sandbox.
- On a Mac with no `groundstop` command, the app carries one, copies it to `~/.local` as
  `install.sh` does, and starts the daemon from there.
- The model step shows every model of `advice.fits` with its sums (memory, download, room for
  sandboxes, the reason), marks the pick, and leaves the choice to the user. It says, on the same
  page, that the list is not a limit: any GGUF repository of Hugging Face (`groundstop model
  add`), or a server the user runs (`groundstop provider add`).
- It takes a Hugging Face token there, says what it is for and where it is kept, and sends it
  with a download and nowhere else.
- Two steps have no counterpart in `groundstop setup`: dictation (a speech model of the app's
  own, with what it costs), and where everything is kept on disk, with the size of each part.

## When something is broken

`groundstop doctor` stays the command for that. It has one line per check, the fix under each
failure, a non-zero exit code when a check fails, `--json`, and it works when the daemon does
not. The steps of setup are made of the doctor's checks, so the two never disagree.

## How it is built

- `internal/onboard`: the report's types, and `Advise`, which picks the model. No I/O.
- `internal/daemon/host_onboard.go`: fills the report from the doctor's checks, the models and
  the sandboxes. `GET /v1/onboarding` serves it; `daemon.Onboarding` computes it without a
  daemon, for the first run.
- `internal/cli/onboard.go`: `groundstop setup`. It adds what only the command sees (the `PATH`,
  the tools), prints, asks, and calls `start`, `model pull`, `model start` and `run`.
- `internal/cli/topics.go`: the two help topics.
- `internal/webapp/web/welcome.js`: the Welcome page.

## Not built, and open

- **A model for a Mac with 16 GB.** The smallest built-in model, Qwen4-35B-A3B at 2 bits, needs
  24 GB. The advice is made of the recipes' own figures, so a built-in recipe that fits 16 GB
  becomes the suggestion there without any change here. What such a recipe needs first: files
  that run on the GPU as published, a runtime Groundstop can install, and an agent run that
  shows it calls tools reliably.
- **Recipes do not adapt to the computer.** Each built-in recipe is sized for one size of Mac,
  so a 32 GB Mac gets the layout that fits 24 GB.
- **Sandboxes are not counted when a model starts.** The advice counts them; the daemon's check
  does not, so a second model can still be started into memory that sandboxes use.
- **A public documentation site** is built but published nowhere: `site/`, an Astro Starlight
  project that makes its reference pages from `docs/` and the help topics on every
  build, so they cannot drift (`site/README.md`). It needs Node 22 to build. The Welcome page
  stays in the binary: it shows this computer's state, which a static site cannot.
- **A checkout still builds the engine.** A release ships the binary and the engine, so the
  installer needs no Go, git or Rust. A binary built from a checkout has no engine beside it and
  builds one from source with cargo.
- **`groundstop` with no arguments** prints the usage. On a computer that is not set up, it could
  print the steps instead.
- **Doctor**: named subsets of checks, and a verbose form for bug reports.

## What this follows

- Command Line Interface Guidelines, https://clig.dev: prompt only in a terminal, never require
  a prompt, say when state changes, suggest the next command, put what matters most last.
- Homebrew's installer and `fly launch`: show the plan, then one confirmation, with a flag that
  skips it.
- `flutter doctor` and `brew doctor`: the fix under each failing check, a non-zero exit code.
- minikube's and Tailscale's getting-started pages: requirements, a few numbered steps, one
  moment of success, then what to do next.
- Diátaxis, https://diataxis.fr: the tour is explanation, setup is the tutorial, `help extend`
  points to how-to and reference, and they are kept apart.
