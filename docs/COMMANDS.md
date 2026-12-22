# Commands

The commands used every day. `groundstop help` lists every one, and section 12 of
[SPEC.md](SPEC.md) is the contract.

## Every day

Groundstop has three parts: the **daemon**, which runs the sandboxes; the **command line**,
`groundstop`, which does everything; and the **web app**, an optional page in your browser that
shows what the commands show. The commands follow that shape. On a Mac, the **Mac app** is the
way most people start: a native window onto the same daemon, with everything the
web app has, plus what takes what memory and disk, tokens by model, and dictation on the Mac
([macos/README.md](../macos/README.md)).

| | |
|---|---|
| `groundstop setup` | Set up a new computer, step by step, or see what is left to do (`--check`). |
| `groundstop doctor` | Check the installation, and say how to fix what is wrong. |
| `groundstop start` | Start the daemon. It keeps running: at every login, and again whenever it exits. The first time, it also installs what sandboxes need. |
| `groundstop stop` | Stop the daemon and the web app. Sandboxes keep running. |
| `groundstop status` | What is running: the daemon, the web app, sandboxes. |
| `groundstop web start` | Start the web app and open it in your browser, signed in. |
| `groundstop web stop` | Stop the web app, which signs every browser out. |
| `groundstop run`, `groundstop ls` | Start a sandbox in this folder (or with `--scratch`, in a new, empty one), and list sandboxes. |
| `groundstop sandbox show\|events\|stop\|start\|rm <sandbox>` | One sandbox. |
| `groundstop sandbox rename <sandbox> "name"` | Give a sandbox a name of your own. Without one, a sandbox gets the first words of its task at once, and then a short title from its own model (`[naming]` in `config.toml`, or Settings in the web app). |
| `groundstop sandbox chat\|send <sandbox>` | Talk to the agent in the terminal, or send it one message. |
| `groundstop sandbox diff\|apply\|discard <sandbox>` | What the agent changed: look at it, write it to your folder, or drop it. |
| `groundstop model ls\|pull\|start\|stop\|log\|check\|add` | The models Groundstop can download and serve: recipes with checksummed files ([MODELS.md](MODELS.md)). |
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
