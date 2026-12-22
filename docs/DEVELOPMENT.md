# Development

What is in the repository, how it is built, tested and released, and a demo that needs no virtual
machine. Read [ARCHITECTURE.md](ARCHITECTURE.md) first.

## What exists

- **One binary, `groundstop`**, written in Go, with the commands `setup`, `start`, `stop`, `status`,
  `web start|stop`, `sandbox run|ls|show|rename|events|chat|send|stop|start|rm` and the agent,
  network and workspace commands of [API.md](API.md), `provider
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
- **Model recipes and runtimes** ([MODELS.md](MODELS.md)). `internal/recipe` holds the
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
[INSTALL.md](INSTALL.md), and macOS on Apple silicon:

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
still running, and the guest is made to wait, so its
event log holds `limit.hit` events and stays small:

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
| `internal/` | Everything else, one package per part: [ARCHITECTURE.md](ARCHITECTURE.md) has the map. |
| `docs/SPEC.md`, `docs/API.md` | The contract: the sandbox file, the command line, the API. |
| `docs/THREAT-MODEL.md` | What Groundstop defends against, and the evidence so far. |
| `docs/MODELS.md` | Models: recipes, runtimes, downloads, and what each built-in model needs. |
| `docs/ARCHITECTURE.md` | How the parts fit together. Read it first. |
| `docs/research/` | Measurements, findings and decisions recorded while Groundstop was designed and built. |
| `site/` | The public documentation site: an Astro Starlight project whose pages are written from this README and `docs/` when it is built. [site/README.md](../site/README.md) says how to build and preview it. |
| `scripts/runtime.sh` | Installs the `gondolin` driver's engine and guest kernel into the data directory. It is embedded in the binary (`scripts/scripts.go`), which `groundstop start` runs; `make runtime` runs it alone. |
| `scripts/dist.sh`, `scripts/install.sh` | Build a release, and install one ([INSTALL.md](INSTALL.md)). |
| `macos/` | The Mac app: a native window onto the daemon, with what takes what memory and disk, and dictation on the Mac. `make app` builds it, `make app-package` packs the disk image, `macos/scripts/release.sh` adds it to a release; [macos/README.md](../macos/README.md) says how it is made and checked. |
| `assets` | The mark, wordmark, icons and social card. `python3 assets/build.py` regenerates them; `assets/index.html` shows them. |

The state directory is `$GROUNDSTOP_STATE_DIR`, else `$XDG_STATE_HOME/groundstop`, else
`~/.local/state/groundstop`. The data directory is `$GROUNDSTOP_DATA_DIR`, else
`$XDG_DATA_HOME/groundstop`, else `~/.local/share/groundstop`.

## Making a release

Write `docs/releases/<tag>.md`, which becomes the release's notes (without it, GitHub lists the
changes). Then push a tag. A tag with a pre-release part (`v0.2.0-rc1`) makes a pre-release.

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

## Rules the code keeps

- The standard library, plus one TOML parser.
- No cgo, so that Groundstop ships as one static binary.
- Linux and macOS are equals: nothing platform-specific outside build-tagged files, and
  `GOOS=linux go build ./...` keeps working.
- Everything from a guest is hostile. Code that reads guest bytes bounds every read, checks
  every message, never puts a guest value into a path, a URL path or a command, and stores
  guest values only under the `guest` key of an event.
- A change to the sandbox file, the command line's `--json` output or the API is first a change
  to [SPEC.md](SPEC.md).
