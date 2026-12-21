# Groundstop architecture

Read this first. It says which processes there are, what runs on the host and what in the guest,
where state is kept, how a request of the guest is decided, how files come back, and which Go
package does what. The contract (the sandbox file, the command line, the API) is
[SPEC.md](SPEC.md) and [API.md](API.md); what it defends against is
[THREAT-MODEL.md](THREAT-MODEL.md). Where this document and the code disagree, the code is right
and this document has a bug.

## The parts

| Part | Process | What it does |
|---|---|---|
| **cli** | `groundstop <command>`, short-lived | Every command. Talks to the daemon over its Unix socket; never to a supervisor or a guest. |
| **daemon** | `groundstop daemon`, kept running by the login service (launchd or systemd) | Serves the API under `/v1` on `groundstop.sock`. Starts supervisors, model servers and the web app, and lets go of them. Keeps no sandbox state in memory: the list of sandboxes is the `sandboxes/` folder. |
| **supervisor** | `groundstop` re-executed by the daemon, one per sandbox, in a session of its own | Owns one sandbox: holds its lock, runs the machine through a driver, is the only reader of bytes from the guest and the only writer of the sandbox's event log. Survives the daemon. |
| **web app** | `groundstop web serve`, started by the daemon on request | Optional. Serves the page on `127.0.0.1`, signs browsers in with one-use codes, and passes a signed-in page's calls to the daemon's socket under `/api`. Stops when idle. |
| **driver** | Code inside the supervisor | Creates, starts and stops one machine. `gondolin` runs a libkrun virtual machine; `fake` runs a plain process and isolates nothing (tests only); `host` runs pi itself on this computer, in the project folder, for a sandbox the user confirmed (SPEC 14.1, below). |
| **gondolind** | Gondolin's native host engine, a child of the supervisor | Runs the machine (through the libkrun runner) and everything on its host side: the guest's network stack, the file server, and processes in the guest. Driven over CBOR frames on its standard input and output; exits when that input closes, so the machine dies with its supervisor. |
| **gateway** | Code inside the supervisor (`internal/gateway`) | Decides every request the guest makes: the model call, a host the policy allows, or a refusal. Decides only; `gondolind` carries the request. |
| **guest** | The virtual machine | Alpine Linux on a copy-on-write clone of the base disk. pi runs as root in RPC mode in `/workspace`, with the agent from the data directory at `/opt` and Groundstop's extensions at `/usr/local/lib/groundstop`, both read-only. Everything in it is hostile. |
| **model server** | Optional, started by the daemon for a local provider (`internal/modelrunner`) | Such as llama-server. A process in a session of its own that outlives the daemon. Its command comes from the provider's table in `config.toml`, or from a model recipe and its runtime (`internal/recipe`, [MODELS.md](MODELS.md)). |

```mermaid
flowchart LR
  subgraph host["Host (your user)"]
    cli["cli<br/>groundstop"]
    browser["browser"]
    web["web app<br/>groundstop web serve"]
    daemon["daemon<br/>groundstop daemon"]
    model["model server<br/>(local provider)"]
    subgraph sup["supervisor (one per sandbox)"]
      drv["driver: gondolin"]
      gw["gateway"]
      bridge["pi adapter (Bridge)"]
      reader["bounded guest reader"]
      log[("event log")]
    end
    gd["gondolind<br/>+ libkrun runner"]
  end
  subgraph guest["Guest (virtual machine, hostile)"]
    pi["pi --mode rpc<br/>+ gate.ts, environment.ts, kit.ts"]
    ws[("/workspace<br/>on the cloned disk")]
  end

  browser -- "loopback HTTP, session cookie" --> web
  web -- "Unix socket /v1" --> daemon
  cli -- "Unix socket /v1" --> daemon
  daemon -- "ctl.sock (private)" --> sup
  daemon -. "starts, lets go" .-> model
  drv -- "CBOR frames on stdin/stdout" --> gd
  gd -- "hook call per request" --> drv
  drv --> gw
  gd -- "runs" --> guest
  pi -- "RPC lines (via gondolind)" --> bridge
  bridge --> reader --> log
  gd -- "model call, rewritten" --> relay["model relay<br/>(supervisor, loopback)"]
  relay -- "checked body, whole" --> model
  pi --- ws
```

What crosses between host and guest is only what `gondolind` carries: the guest's network
traffic (every HTTP request put to the supervisor as a hook call), processes the supervisor runs
in the guest (pi, and `tar` to copy the workspace in and out), files it writes into the guest
(pi's configuration), and the read-only folders it serves (the agent, the extensions, the
certificate of the per-sandbox authority that inspects HTTPS). There is no shared folder of the
project and no socket forwarding.

## Where state lives

Two directories, both only the user's:

| | State directory | Data directory |
|---|---|---|
| Where | `$GROUNDSTOP_STATE_DIR`, else `$XDG_STATE_HOME/groundstop`, else `~/.local/state/groundstop` | `$GROUNDSTOP_DATA_DIR`, else `$XDG_DATA_HOME/groundstop`, else `~/.local/share/groundstop` |
| Holds | Everything about sandboxes and the host's settings: the socket, locks, logs, `config.toml`, `accepted.json`, model servers' folders (`models/`), the user's model recipes and runtimes (`recipes/`, `runtimes/`), the folders made for sandboxes started without one (`scratch/`), and `sandboxes/<id>/` | What a machine needs to run and nothing of a sandbox: `engine/` (`gondolind`, `gondolin`, `krun-runner/`), `guest/` (kernel, initrd, stock root file system), `images/base.img`, `agent/` (pi), `src/gondolin/` (the source the engine was built from); and what serves a model: `runtimes/<name>-<version>/` and `weights/` |
| Written by | The daemon, the supervisors, the web app; recipes and runtime settings by the `model` and `runtime` commands | `groundstop start` (package `setup`), or by hand `make runtime` and `groundstop image agent\|build`; `groundstop model pull` and `groundstop runtime install` |
| Code | `internal/statedir`, `internal/store`, `internal/recipe` | `internal/hostconfig` (`DataDir`, `Runtime`), `internal/recipe` (`Store`) |

One sandbox directory, `sandboxes/<id>/`, holds: `spec.json` (the resolved sandbox file),
`sandbox.json` (driver, accepted hash, creation time), `name.json` (the sandbox's name and where
it came from, written by the daemon), `state.json` (the supervisor's latest
state and counts), `lock`, `ctl.sock`, `supervisor.log`, `events.jsonl` and one older segment,
`disk.img` (the clone of the base disk), `baseline.json`, `workspace/` (the guest's workspace as
last copied out, written by the guest), `changes/<n>/` (the pending change set), `backups/`
(what an apply replaced), `ca/` (the sandbox's own certificate authority, whose key never
leaves the host), and the driver's `gondolind.log` and `agent-stderr.log`.

Whether a supervisor, the daemon, a model server or the web app is alive is decided by a lock on
an open file (`internal/flock`), never by a process number: the kernel releases it however the
holder dies. This is what lets every process be found again by the next daemon, and nothing be
rebuilt.

The daemon's, each supervisor's and the web app's own logs are kept within a size by the process
that writes them (`internal/logfile`): past it the file becomes the one earlier file, with `.1`
at its name, and the process points its output at a new one. The engine's log, which another
program writes, is turned the same way before each start of a machine. Edits of `config.toml`
hold `config.toml.lock` from reading the file to replacing it.

## Starting a sandbox

1. The cli reads the sandbox file and asks the daemon to start a sandbox
   (`POST /v1/sandboxes`). The daemon checks the file (`internal/sandboxfile`); a field that
   widens access needs an accepted hash (`internal/accept`), else the answer is
   `acceptance_required` and the cli asks the user.
2. The daemon makes `sandboxes/<id>/`, takes the sandbox lock, and re-executes the binary as the
   supervisor, handing it the lock.
3. The supervisor asks the driver to create the machine (the `gondolin` driver clones
   `images/base.img` to `disk.img`), makes the baseline from the project folder on the host, and
   starts the machine. The driver starts `gondolind`, gives it the machine's configuration
   (CPUs, memory, the disk, the read-only folders, the network policy, synthetic DNS, and a hook
   for every request), boots it, copies the project in with `tar`, writes pi's model list and
   settings (from the model catalog and what the model server says about itself), and starts pi
   in RPC mode.
4. From then on, pi's output reaches the supervisor through the pi adapter's Bridge, which
   translates pi's RPC into the supervisor's guest protocol, and the bounded reader of
   `internal/guest`, which checks every line again. What the agent says is recorded under the
   `guest` key of events; what the host decided is recorded outside it.

## How a request of the guest is decided

Every HTTP request the guest makes, HTTPS included (inspected with a certificate authority made
for that machine), is put to the supervisor before it leaves. The guest's DNS questions get
synthetic answers and are never forwarded. Traffic that is not HTTP is not let out, and is not
recorded (SPEC section 18).

```mermaid
sequenceDiagram
  autonumber
  participant P as pi (guest)
  participant G as gondolind
  participant D as driver (supervisor)
  participant W as gateway (supervisor)
  participant L as event log
  participant R as model relay (supervisor)
  participant M as model server
  participant X as public host
  P->>G: HTTP request (any host)
  G->>D: hook_call on_request (method, URL, headers)
  D->>W: Policy.Decide(method, URL, websocket?)
  alt refused (sealed, not on the list, private address, provider by its real address)
    W-->>D: deny + reason (host's words)
    D->>L: net.decision deny
    D-->>G: block 403, text naming the mode
    G-->>P: 403 "Blocked by the sandbox's network policy"
  else model call (POST /v1/chat/completions or GET /v1/models to the model's name)
    W-->>D: allow, model
    D-->>G: send it to the relay, with the relay's token, without Host, Authorization, Cookie
    G->>R: request, body as the guest wrote it
    R->>W: CheckModelBody(body)
    Note over R,W: at most 96 MiB, media inline, slot fields removed, body re-serialised
    R->>L: net.decision allow (or deny, with the reason), model
    R->>M: the checked body, whole, with its length
    M-->>R: streamed reply, unchanged
    R-->>G: reply, token by token
    G-->>P: reply
  else allowed by mode or rule
    W-->>D: allow
    D->>D: resolve the name; a private address is refused (recorded as deny)
    D->>L: net.decision allow
    D-->>G: continue
    G->>X: request (gondolind's own allow-list is a second fence)
    X-->>G: reply
    G-->>P: reply
  end
```

- The policy is the sandbox's network mode (`sealed`, `gated`, `open`), the hosts and rules of a
  gated sandbox, and the registries option. The user changes it through the API; the supervisor
  hands the new policy to the driver at once and tells the agent (`agent.told`). Nothing the
  guest sends can change it.
- Every decision is a `net.decision` event; the supervisor also counts model calls, reached and
  blocked requests in `state.json`. The daemon pages the record from the event log
  (`GET requests`).
- The guest calls the model by a fixed name and never learns the provider's address. A request
  to the provider's own address under any name is refused, so the model body check cannot be
  skipped.
- A model call is made by the supervisor's model relay (`internal/driver/gondolin/relay.go`), a
  small HTTP server on the host's loopback with one per machine. `gondolind` sends it the call
  as the guest wrote it; the relay checks the body and makes the call with the checked body whole
  and its length set. `gondolind` cannot do that for a large body: a body handed back in a hook
  decision is limited to a few MiB, and one handed back as a stream reaches the server in chunks,
  which some model servers (Splash) refuse. The relay answers only calls that carry its own
  token, which only the driver puts on, and takes its headers off before the call goes on.

## How files come back: change sets

The project folder is copied in once, as files, and is never shared live. What comes back is a
change set that waits on the host until the user applies or discards it.

1. **Baseline.** Before the first start, the supervisor walks the project folder on the host
   (`workspace.MakeBaseline`) and records every path, its type, mode and content hash in
   `baseline.json`. Nothing of it comes from the guest.
2. **Collect.** When the agent finishes a turn, when the user asks (`POST collect`), and when the
   sandbox stops, the driver runs `tar` in the guest and unpacks its output into
   `sandboxes/<id>/workspace/`, as hostile input: regular files and folders only, no links, names
   that stay inside, within limits on files and bytes, and 2 GiB of disk kept free.
   `workspace.Collect` compares that tree with the baseline and keeps what differs as the pending
   change set in `changes/<n>/`, with the new content and the project's old content. A new
   collection replaces the one before.
3. **Classify.** Every path is checked (`internal/workspace`, `paths.go`): nothing inside `.git`
   is ever written; git hooks, `.envrc` and editor and agent configuration are held until the
   user releases them; excluded names never come back.
4. **Apply.** `POST changes/{n}/apply` writes the change set into the project folder. A file the
   user changed since the baseline is a conflict and is left alone, including names that differ
   only in case on a file system that ignores case. Nothing is written through a link or outside
   the folder. What an apply replaces is copied to `backups/` first. The baseline is updated for
   what was written. With `workspace.apply = "auto"` each change set is applied as it is
   collected; held files and conflicts still wait.

## The agent

The `pi` adapter is the only one built. `internal/piadapter` runs pi's RPC protocol on one side
and the supervisor's guest protocol (`internal/guest`, version 0) on the other. Three extensions,
embedded in the binary (`internal/piext`), are loaded into pi and no others:

- `environment.ts` tells the model where it runs and what it may reach. The supervisor sends it
  the sandbox's settings through a command whose prefix (`/groundstop-`) no user message may
  start with, at start and whenever a setting changes.
- `gate.ts` asks before commands that delete, install or reach the network. The pi adapter
  answers yes at once when the sandbox's approval mode is `auto` (the default), or waits for the
  user when it is `ask`. It is a courtesy, not a control.
- `kit.ts` repairs and guards tool calls of models weaker than the ones pi was tuned on.

The skills (`internal/piext/skills`) are Go templates, written out for the place pi runs
(`piext.FilesFor(piext.Guest|piext.Host, dir)`): a guest gets the Linux advice, an agent on
this computer gets the macOS advice, `bin/checkpoint`, `bin/pagecheck` and the `macos-tools`
skill. `environment.ts`, `gate.ts` and `kit.ts` read `GROUNDSTOP_PLACE` and change their words
and their approval patterns to match; `TestPlaces` keeps each place free of the other's advice.

### Agents on this computer

A sandbox created with `"driver": "host"` (SPEC 14.1) records `host` in `sandbox.json`, and its
supervisor opens that driver instead of the daemon's (`internal/driver/host`). The driver runs
`node <agent>/bin/pi --mode rpc` as a child of the supervisor in a process group of its own, with
the project folder as its working directory, and the same pi adapter on its standard input and
output. Its parts live in the sandbox's folder under `host/`: the extensions and skills rendered
for this place (`lib/`), pi's own configuration (`pi/`, so the user's `~/.pi` is never read),
the kit's log, the jobs it started, and the bare repository of `checkpoint`
(`checkpoints.git`, whose work tree is the project). Its environment is the login shell's,
read once with `$SHELL -l -i -c env`, without names that look like secrets. The supervisor knows
such a sandbox has no machine to snapshot, no gateway and no change sets: it skips the baseline,
reports the network as `unrestricted` and refuses network changes. The daemon decides the
setting and the confirmation (`internal/daemon/host_agents.go`): readiness is cached for 30 s,
and the token is a hash of the folder, asked for at every create and start.

What pi is told about its model comes from `internal/modelcatalog` (context window, longest
reply, images, thinking budgets, how to ask for thinking), in which a recipe's `[agent]` table
is asked before the entries built into the binary, combined with what `modelrunner.Describe`
learns from the model server; the smaller context wins.

## Packages

Every package under `internal/` has a doc comment; these lines are short forms of them.

**Entry point**

- `cmd/groundstop`: the binary. Its tests are end to end: real daemon and supervisor processes
  with the fake driver.
- `cmd/groundstop-eval`: a developer tool that measures agents in sandboxes through a running
  daemon's API (package `eval`).
- `scripts`: the shell script the binary runs itself, `runtime.sh`, embedded so that an
  installed binary needs no checkout.

**Command line and API**

- `cli`: the commands of SPEC section 12; the human output and the `--json` output.
- `client`: calls the API over the daemon's Unix socket.
- `api`: the JSON shapes of the API, shared by the daemon, the cli and `--json`.

**The daemon and the host**

- `daemon`: serves the API, starts supervisors and the web app, answers from the sandbox
  directories; holds no sandbox state.
- `service`: installs and removes the login service (launchd agent, systemd user unit).
- `webapp`: the web app process, its sign-in and sessions, and its page (`web/`).
- `accept`: the record of accepted sandbox files.
- `provider`: the model providers in the `[providers]` table of `config.toml`.
- `modelrunner`: starts and stops a local provider's model server and the download of its
  files, and asks a server what it serves.
- `hostinfo`: processors, memory and disk space, from the standard library.
- `hostconfig`: the `[web]`, `[naming]`, `[models]`, `[host_agents]` and `[gondolin]` tables of `config.toml`,
  and where the data directory is.
- `statedir`: finds and prepares the state directory.

**Models** ([MODELS.md](MODELS.md))

- `recipe`: model recipes and runtimes. A recipe says which files a model is, with their
  checksums, and which runtime serves it and how; the package loads the built-in recipes and the
  user's, installs runtimes, pulls files, makes a recipe from a repository of the Hub, and turns
  every recipe into a provider.
- `hf`: the Hugging Face Hub: a repository's files with their checksums, the start of a file
  without downloading it, and a download in parallel ranges that resumes and verifies.
- `gguf`: reads the header of a GGUF model file: its architecture, its shape and its chat
  template.
- `modelcheck`: tries a served model the way an agent uses it; what `groundstop model check`
  runs.

**One sandbox**

- `supervisor`: the per-sandbox process: the machine, the guest channel, the network policy of a
  running sandbox, the workspace, the control socket.
- `store`: the files of a sandbox directory.
- `event`: the append-only event log, with rotation.
- `guest`: the bounded reader and writer of the guest protocol; every guest byte is hostile.
- `sandboxfile`: parses and checks the sandbox file; the widening fields and their hash.
- `workspace`: the baseline, change sets, protected paths, and apply.

**The machine**

- `driver`: the `Driver` interface and what a driver must guarantee.
- `drivers`: the drivers built into this binary, and the default of each platform.
- `setup`: installs the gondolin driver's missing parts for `groundstop start`: the engine
  (`scripts/runtime.sh`, embedded by the `scripts` package), the agent and the base disk.
- `onboard`: where a computer stands before its first sandbox, as five steps, and which model
  suits its memory and free disk. It reads figures and returns advice, and changes nothing. The
  daemon fills it from the doctor's checks (`GET /v1/onboarding`); `groundstop setup` prints it
  and runs the steps, and the web app's Welcome page shows it ([ONBOARDING.md](ONBOARDING.md)).
- `image`: makes the base disk and installs the agent, each inside a virtual machine of its own
  (`groundstop image build` and `image agent`). It is not the image store of SPEC section 14.
- `driver/gondolin`: the virtual machine driver on Gondolin's native engine.
- `driver/fake`: a driver that runs a plain process; no isolation, for tests.
- `driver/host`: runs pi on this computer itself, in the project folder, for a sandbox the user
  confirmed (SPEC 14.1); no isolation, and never a daemon's default.
- `piconfig`: pi's `models.json` and `settings.json` for a sandbox, shared by the drivers that
  run pi.
- `gondolind`: the controller end of `gondolind`'s protocol: frames, requests, processes and
  files in the guest, hook calls.
- `cbor`: the part of CBOR that protocol uses.
- `gateway`: what a guest may reach, and the check of a model request.
- `piadapter`: pi as a sandbox's agent, translated into the guest protocol.
- `piext`: the pi extensions and skills embedded in the binary, written out for the guest or for
  this computer.
- `modelcatalog`: what Groundstop knows about each model it serves to agents.

**Measuring**

- `eval`: the evaluation suite behind `groundstop-eval`: small tasks given to an agent in a
  sealed sandbox, each graded by a check the agent never sees.

**Plumbing**

- `flock`: one owner per file lock, released by the kernel when the owner dies.
- `logfile`: a process's log file, kept to a size.
- `proc`: the process operations that differ by platform.
- `version`: the versions Groundstop reports.

Platform-specific code lives only in build-tagged files (`flock`, `logfile`, `proc`, `service`,
`hostinfo`, `drivers`),
and `GOOS=linux go build ./...` keeps working.
