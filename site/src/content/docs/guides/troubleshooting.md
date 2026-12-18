---
title: When something is broken
description: groundstop doctor checks every part of the installation and says how to fix what is wrong. What to look at when a sandbox, a model or setup does not work.
---

Start with the doctor:

```bash
groundstop doctor
```

It prints one line per check, with the fix under each check that fails, and exits with a
non-zero code when one does. It checks the state directory, the configuration, the driver and
its parts (the engine, the agent, the base disk), the model server and each provider, disk
space, the login service and the binary. It works when the daemon does not, with fewer checks.

`groundstop doctor --json` prints the same for a script or a bug report.

## Setup stopped at a step

Run the doctor to see what is wrong, fix it, then run setup again. It goes on from where it
stopped: a step that is done is left alone.

```bash
groundstop setup
```

`groundstop setup --check` only reports where the computer stands.

## `groundstop: command not found`

The installer, and `make install` in a checkout, put the binary in `~/.local/bin`. Add that
folder to your `PATH`, or call the binary by its full path.

## The daemon is not running

A command that needs the daemon exits with code 3 when it is not there. See what runs, and start
it again:

```bash
groundstop status
```

```bash
groundstop start
```

`start` can be run at any time: it says that Groundstop is running, or repairs it. Sandboxes
keep running while the daemon is stopped, and the next daemon finds them again.

## A model does not start

A model starts only when it fits in 85% of the computer's memory beside the models that already
run. One that does not fit is refused, or with `--switch` makes room.

```bash
groundstop model ls
```

```bash
groundstop model log <id>
```

`model log` prints what the model server printed. [Requirements](../../start/requirements/#memory)
has the memory each size of Mac leaves, and
[Your own model or model server](../your-own-model/) the ways to a smaller one.

## The agent cannot reach something

A sealed sandbox reaches the model and nothing else, and a denied request tells the agent that
the sandbox's policy denied it. See what was asked for and refused, then decide whether to allow
it:

```bash
groundstop sandbox requests <sandbox> --denied
```

```bash
groundstop sandbox net <sandbox> gated --allow <host>
```

[The sandbox file](../sandbox-file/) has the modes and rules.

## A change did not reach my folder

Nothing reaches your folder until you apply, and some files wait even then:

- **Held files.** Git hooks, editor and agent configuration and the like are written only when
  you release them: `groundstop sandbox apply <sandbox> --release <path>`.
- **Conflicts.** A file you changed in the meantime is left alone.
- **`.git`.** Nothing under `.git` is ever written. The agent's commits stay in the sandbox; you
  get the files.

`groundstop sandbox diff <sandbox>` shows what waits. `groundstop sandbox collect <sandbox>`
copies the workspace out now, without waiting for the agent to finish its turn.

## What a sandbox did

```bash
groundstop sandbox show <sandbox>
```

```bash
groundstop sandbox events <sandbox> --follow
```

`show` is one sandbox in detail. `events` prints its event log: one line per thing that
happened, with what the agent said kept apart from what Groundstop determined.

## Things earlier runs left behind

The doctor also lists what earlier runs left behind that nothing owns. Remove them, after being
asked:

```bash
groundstop doctor --clean
```

## The binary does not start at all

With an old Go toolchain on a recent macOS (seen with Go 1.21.1 on macOS 26), a binary linked
with cgo enabled is refused by the system with `missing LC_UUID load command`. Groundstop uses
no cgo, and a release's binary is built without it. When you build from a checkout, use
`make install`, or set `CGO_ENABLED=0` by hand.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Failure |
| 2 | Usage error |
| 3 | The daemon is not running |
| 4 | Waiting on the user |

## Report a problem

A way around the sandbox is reported in private: [Reporting a security problem](../../concepts/security/).
