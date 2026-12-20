---
title: Your first sandbox
description: Install Groundstop, set it up with one command, start an agent in a sandbox on a copy of a folder, and apply its first change.
---

By the end of this page an agent has worked in a virtual machine on a copy of one of your
folders, and you have read what it changed and written it to the folder yourself.

The typing takes a few minutes. The waiting takes longer: the first setup installs what
sandboxes run on (a few minutes) and downloads a model of 25 to 38 GB.

## Before you begin

You need a Mac with Apple silicon, and on it:

- 24 GB of memory or more for a built-in model, and disk space for it;
- nothing else to install first: no Go, git, Rust or Homebrew.

[Requirements](../requirements/) has the figures for each size of Mac. On a Mac with 16 GB
nothing built in fits: you serve a smaller model yourself, as
[Your own model or model server](../../guides/your-own-model/#on-a-mac-with-16-gb) says.

## On a Mac: the app

The Mac app does everything on this page through a guide, and is how most people start.
Download `Groundstop-<version>.dmg` from the
[releases page](https://github.com/outback-yak/groundstop/releases) (until the first release, the
newest release candidate has it), drag Groundstop to Applications and open it. The app needs
macOS 26. It is not notarized, so the first time, open System Settings › Privacy & Security and
click **Open Anyway**.

Its guide installs the `groundstop` command and its engine, starts the daemon, suggests a model
for your Mac and downloads it, and starts your first sandbox. The rest of this page does the same
from a terminal, and every command on it works beside the app.

## 1. Install the command

```bash
curl -fsSL https://github.com/outback-yak/groundstop/releases/latest/download/install.sh | sh
```

Until the first release there are only release candidates, which `latest` does not pick: put
`GROUNDSTOP_VERSION=v0.1.0-rc2` before `sh`, and the candidate's address
(`releases/download/v0.1.0-rc2/install.sh`) in place of `latest/download/install.sh`.

The installer downloads the latest release, checks it against the checksums the release
publishes, and puts `groundstop` in `~/.local/bin`, for your user only. It says so when that
folder is not on your `PATH`. Add it, or call the binary by its full path.

To build from source instead, with Go 1.21 or newer, git and Rust's `cargo`: clone the
repository and run `make install` in it.

## 2. Set it up

One command checks this computer and does what is missing, step by step:

```bash
groundstop setup
```

It first shows where the computer stands, one line per step, with the command that does each
step by hand:

```text
1  ok    This computer          macOS on Apple silicon, 64 GB of memory, 212 GB of disk free
2  todo  The daemon             not running
                                by hand: groundstop start
3  todo  What sandboxes run on  not installed yet: engine, agent, base disk
                                by hand: groundstop start
4  todo  A model                qwen4s suits this computer: 38 GB to download, about 40 GB of memory when it runs
                                by hand: groundstop model pull qwen4s
5  wait  A first sandbox        after the steps above
```

Then it says what it will do, and asks once before it changes anything. When you say yes, it:

1. starts the daemon, as a login service that needs no administrator rights;
2. installs what sandboxes run on: the engine, the agent and the base disk;
3. downloads a model that suits this computer's memory and free disk, and starts it;
4. starts a first sandbox in a new, empty folder, with the network sealed, and gives its agent a
   small task: to write `hello.txt`, and to say what it can and cannot reach from where it runs.

While the model downloads, setup prints [a short tour](../../concepts/tour/) of the parts. It is
worth reading while you wait.

- Run `groundstop setup` again at any time. A step that is done is left alone, and a download
  goes on from where it stopped.
- `groundstop setup --check` only reports.
- When a step fails, `groundstop doctor` says what is wrong and how to fix it:
  [When something is broken](../../guides/troubleshooting/).

## 3. Start a sandbox on a folder of your own

Go to a project folder and give an agent a task. The folder is copied in; the network is sealed.

```bash
groundstop run . --task "Write NOTES.md with a short summary of what this project does."
```

`run` prints the sandbox's identifier, and `groundstop ls` lists it:

```bash
groundstop ls
```

Talk to the agent in the terminal. Where a command says `<sandbox>`, give the identifier, the
start of one, or the sandbox's name:

```bash
groundstop sandbox chat <sandbox>
```

## 4. Read what it changed, and apply it

Nothing reaches your folder until you apply. When the agent finishes a turn, what it changed is
copied out of the sandbox and waits as a change set. Look at it:

```bash
groundstop sandbox diff <sandbox>
```

Then write it to your folder:

```bash
groundstop sandbox apply <sandbox>
```

`groundstop sandbox discard <sandbox>` drops the changes instead.

## It worked

`NOTES.md` is now in your folder, and it got there because you put it there. That is the whole
loop: a copy of the folder goes in, the agent works in a machine of its own, and what comes out
is a change you read first.

Three things did not happen, and that is the point:

- the agent did not see any file outside the folder you named;
- it reached the model and nothing else;
- nothing under `.git` was written, and files that run code on your computer, such as git hooks
  and editor settings, are held until you release them.

## Next steps

- **See the same in your browser.** `groundstop web start` opens the web app, signed in. It
  shows what the commands show.
- **Stop or remove a sandbox.** `groundstop sandbox stop <sandbox>`, then
  `groundstop sandbox rm <sandbox>`. [Command line](../../reference/cli/) has every command.
- **Give a sandbox more.** More memory, package registries, a list of hosts, a task and a
  deadline: [The sandbox file](../../guides/sandbox-file/).
- **Use another model.** One from Hugging Face, or a server you run:
  [Your own model or model server](../../guides/your-own-model/).
- **Tell the agent about your project.** [Instructions and skills](../../guides/instructions-and-skills/).
- **Understand what protects you.** [A two-minute tour](../../concepts/tour/), then the
  [threat model](../../concepts/threat-model/): what Groundstop defends against, and what it
  does not.
