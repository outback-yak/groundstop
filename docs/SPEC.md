# Groundstop specification

Status: draft 0.7, 2026-12-08. Draft 0.3 folded in what building the first milestone showed the
earlier draft left open. Draft 0.4 follows the user's review of the first web app: sealed and open
are the positions interfaces put first, with gated kept for what lies between them; gated gains
an option for common package registries, downloads only and with a warning (section 7.2); every
request outside the model is recorded and the record is what the user reads (section 7.3);
adapters tell the agent where it runs (section 9.1) and may compact its context (section 9.2).
Draft 0.5 makes Groundstop something that is simply there: the daemon runs as a login service
(section 3.2), the web app is opened with a one-use sign-in code instead of a stored token
(section 13.1), and `groundstop` with no arguments carries on with the work in the current
folder (section 12.1). Draft 0.6 gives the parts a user meets their names (the daemon, the
command line and the web app) and the command line one shape to match (section 12): `start` and
`stop` are the daemon's, and the rest is grouped under `web`, `sandbox` and `provider`. A
provider may say how its model server is started, and the daemon starts and stops it
(section 8). Draft 0.7 adds the data directory, which holds what a machine needs to run and
nothing of a sandbox (section 3.3), and restates the conformance suites as those of this
repository (section 16). It also has the daemon name a sandbox that has no name, from the user's
task, with the model the sandbox already uses (section 8.1), and lets the user rename one.
Revised 2026-12-17, still draft 0.7: the command table (section 12), the routes (section 13),
the directory tables (sections 3.1 and 3.3) and the list of differences (section 18) were brought
in line with what is built, including the `model` and `runtime` commands
([MODELS.md](MODELS.md)). Revised 2026-12-21, still draft 0.7: a sandbox may run its agent on
this computer itself, outside any machine, when the user has turned that on and confirms it at
every start (section 14.1). It is the one exception to the rule that the daemon chooses the
driver, and nothing of sections 6 and 7 holds for it. The skills are written for the place the
agent runs (section 9.3).

This document describes Groundstop. It defines the contract: the sandbox file, what crosses the
sandbox boundary and how, the command line and the API. It does not describe the implementation
in this repository as it is today; the last section lists where that differs. How the code is
organised is in [ARCHITECTURE.md](ARCHITECTURE.md), and the records made while it was designed
are in [research/](research/README.md).

The words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119. The companion document,
[THREAT-MODEL.md](THREAT-MODEL.md), says what the rules here defend against. Where the two
disagree, the threat model wins and this document has a bug.

## 1. Purpose

Groundstop runs a coding agent inside a virtual machine on the user's own computer. The user
declares what the agent gets: a copy of a folder, a model to talk to, and a network policy:
sealed, gated or open. The agent can do anything inside the machine. Nothing leaves it except
through three checked channels: model calls, network requests the policy allows, and file changes
the user accepts.

Goals:

- One command starts a sandboxed agent, and the same command with no arguments carries on with
  it; one place shows every agent and what it tried to reach.
- Groundstop is always there: nothing the user has to keep open, and nothing to copy or find to
  sign in.
- The default is sealed: the agent reaches the model and nothing else.
- Every attempt to reach anything else is recorded, sealed or open, and the user can read it.
- It works with any agent and any model server that speak a supported protocol.
- No account, no cloud service, no telemetry by default.
- The contract (sandbox file, command line, API) is versioned and stays stable.

Non-goals:

- Groundstop is not an agent and not a model server.
- It does not isolate mutually hostile users of one computer. It protects one user from the
  agents they run.
- It does not schedule sandboxes across machines.
- It does not contain an agent the user chose to run on this computer itself (section 14.1).
  It lets the user do that, from the same places, after a warning at every start; it does not
  pretend such an agent is sandboxed.
- It does not make an agent's output safe to run. It makes sure the user sees the output before
  it lands.

## 2. Terms

| Term | Meaning |
|---|---|
| Sandbox | One virtual machine with its disk, workspace, network policy and agent. The unit a user starts, watches and removes. |
| Guest | Everything inside the virtual machine. Always treated as hostile. |
| Host | The user's computer and the Groundstop processes on it. |
| Image | The root file system a sandbox boots from, in OCI format. |
| Workspace | The copy of the user's folder inside the guest, at `/workspace`. |
| Baseline | The host's own record of what it copied in: every path with its content hash. |
| Change set | The files a guest changed, added or deleted relative to the baseline, held on the host until applied or discarded. |
| Protected path | A path that can run code on the host without the user choosing to run the project. Section 6.4. |
| Gateway | The host process every guest network request passes through. |
| Provider | A model endpoint configured on the host, with its address, kind and secret. |
| Adapter | The code that starts one kind of agent, translates its events, and tells it about its sandbox (section 9). |
| Network record | Every request a guest made outside the model calls, with the gateway's decision (section 7.3). |
| Project | A workspace source as an absolute path with every symlink resolved, as in the acceptance hash (section 4.1). Sandboxes started on the same folder belong to the same project. |
| Supervisor | The host process that owns one sandbox. |
| Daemon | The host process that serves the API and keeps the list of sandboxes. |
| Service | The per-user login service that keeps the daemon running (section 3.2). |
| Web app | The page in the user's browser, and the process that serves it on loopback and signs browsers in (section 13.1). It is optional: everything it does is also a command. |
| Model server | A program on the host that serves a model, such as llama-server. A local provider may say how to start one (section 8). |
| Driver | The code that creates and runs virtual machines on one platform. |

## 3. Architecture

```
                  browser
                    |  loopback, one session per sign-in (13.1)
 groundstop (CLI)  web app  other tools
        \           |           /
         Unix socket, HTTP + JSON
                    |
                 daemon            index of sandboxes, API, images, providers;
                    |              kept running by the service (3.2)
                    |
      one supervisor per sandbox   owns the VM, the gateway and the guest channel
        |           |          |
      driver      gateway    adapter
        |           |          |
        +---- virtual machine (guest) ----+
```

- The daemon, the supervisor and the command line are written in Go and ship as one static
  binary with no runtime to install (decided 2026-11-22).
- The daemon MUST NOT hold any sandbox's state in memory only. A sandbox's state lives in its
  directory and in its supervisor.
- Each sandbox has its own supervisor process. A supervisor that crashes or is killed MUST NOT
  affect any other sandbox or the daemon.
- A sandbox MUST keep running when the daemon stops, and the daemon MUST find it again on start.
- Each supervisor starts in a session and process group of its own, so that a signal sent to a
  terminal or to the daemon's process group never reaches it or its machine. (When machines
  shared the daemon's process group, Ctrl-C in the daemon's terminal also stopped them, and their
  last file sync was lost: [research log](research/findings-and-measurements.md), 2026-11-27.)
- The supervisor is the only process that reads bytes from the guest. Everything it reads is
  parsed with size limits and a schema before it is passed on (section 9).
- The process that runs the virtual machine SHOULD run with the least privilege the platform
  offers (a sandbox profile on macOS, seccomp and namespaces on Linux), so that an escape from
  the virtual machine lands somewhere with little access.

### 3.1 State directory

All state lives in one directory readable only by the user (mode 0700). Its location is the
first of these that is set:

1. `$GROUNDSTOP_STATE_DIR`;
2. `$XDG_STATE_HOME/groundstop`, when `XDG_STATE_HOME` is an absolute path;
3. `~/.local/state/groundstop`.

The same rule applies on macOS and Linux. The directory holds Unix sockets, and a socket path
is limited to 103 bytes on macOS, so the daemon MUST refuse a state directory whose longest
socket path (`sandboxes/<id>/ctl.sock`) would not fit, and say how to choose a shorter one.
This is why the default is not under `~/Library/Application Support`.

| Path | Content |
|---|---|
| `groundstop.sock` | The API socket, mode 0600. |
| `daemon.lock` | Held by the daemon while it runs, so that one daemon serves a state directory. Its content is the daemon's process number. |
| `daemon.log` | The daemon's own log, when the service runs it (section 3.2). It is kept within 16 MiB: past that it becomes `daemon.log.1`, the one earlier file that is kept, and a new one is started. |
| `accepted.json` | Which sandbox files the user accepted (section 4.1). |
| `config.toml` | Host configuration: providers, extra protected paths, limits, naming (section 8.1), the web app (section 13.1), and where the driver's parts are when they are not in the data directory (sections 3.3 and 14). |
| `config.toml.lock` | Held by a command or request for as long as it edits `config.toml`, so that two edits at once both land. The configuration itself is replaced in one step and never locked. |
| `web.lock` | Held by the web app for as long as it lives (section 13.1). |
| `web.json` | The running web app's process number and port. |
| `web.log` | The web app's own log. |
| `models/<name>/` | One directory per model server the daemon started: its lock, its process number and its output (section 8). A model's download keeps the same in `models/<name>/download/`. |
| `recipes/` | The user's model recipes, `<id>.toml`; beside each, `<id>.measured.json`, what its last check found; and `ports.json`, the port each recipe was given ([MODELS.md](MODELS.md)). |
| `runtimes/` | The user's own model runtimes, `<name>.toml`; `pins.json`, the version of each built-in runtime in use; and `trusted.json`, which of the user's runtimes may run. |
| `scratch/` | The project folders the daemon made for sandboxes started without one (`run --scratch`). A folder stays when its sandbox is removed. |
| `sandboxes/<id>/spec.json` | The resolved sandbox file this sandbox was started with. |
| `sandboxes/<id>/sandbox.json` | What the host decided at creation: driver, accepted hash, creation time. |
| `sandboxes/<id>/name.json` | The sandbox's name and where it came from (section 8.1). Written by the daemon. |
| `sandboxes/<id>/state.json` | The latest state, written by the supervisor. |
| `sandboxes/<id>/lock` | Held by the supervisor for as long as it lives. |
| `sandboxes/<id>/ctl.sock` | The supervisor's control socket, used by the daemon only. Not part of the API. |
| `sandboxes/<id>/supervisor.log` | The supervisor's own diagnostics. Never guest text. Kept within 8 MiB, with one earlier file, `supervisor.log.1`. |
| `sandboxes/<id>/ca/` | The sandbox's own certificate authority (section 7): `ca.crt`, which the guest is given, and `ca.key`, which only the user can read and which never leaves the host. |
| `sandboxes/<id>/disk.img` | The sandbox's writable disk, a copy-on-write clone of the image. |
| `sandboxes/<id>/baseline.json` | The baseline. |
| `sandboxes/<id>/workspace/` | The guest's workspace as it was last copied out (section 6.2). Written from guest data. |
| `sandboxes/<id>/changes/<n>/` | Change sets. |
| `sandboxes/<id>/backups/` | What an apply replaced or deleted in the project folder (section 6.3). |
| `sandboxes/<id>/events.jsonl` | The event log, current segment. |
| `sandboxes/<id>/events.1.jsonl` | The one older segment kept after the log rotates (section 11). |

- A sandbox identifier is 12 lower-case hexadecimal digits, made by the host. Any identifier
  that arrives from outside MUST be checked against that shape before it is used in a path.
- Whether a supervisor is alive is decided by its lock, not by a process number: whoever can
  take `sandboxes/<id>/lock` knows that no supervisor, and so no machine, is using the
  directory.

### 3.2 The service

The daemon should be there whenever the user wants it, like a login item they never think about,
and never in a terminal window that can be closed. A daemon started in a terminal stops when the
app holding that terminal quits, and takes a running agent with it mid-reply (seen on 2026-11-26:
[research log](research/findings-and-measurements.md)).

- `groundstop start [--driver name]` installs a per-user service and starts it: a launchd agent in
  `~/Library/LaunchAgents` on macOS, a systemd user unit on Linux. It needs no administrator
  rights. The service runs `groundstop daemon` with the state directory and driver that `start`
  was given, so the service and the command line agree about both.
- `start` is the one command a new computer needs. When the daemon's driver is `gondolin` and
  some of its parts are missing from the data directory, `start` installs those, and only those,
  after the daemon answers: the engine (Gondolin's engine, the libkrun runner and the guest's
  kernel), the agent, and the base disk (section 14). Their progress goes to the output, or to
  the error output with `--json`, whose output is unchanged. Each step can be run again, so a
  `start` that was interrupted or failed goes on from where it stopped when it is run again; a
  failure leaves the daemon running, exits 1, and says so. A release ships the engine, and
  `start` copies it. A binary built from a checkout has none and builds it, which needs git and
  Rust's `cargo`; `start` then checks for both before any step begins, and names what to install.
- On macOS, installing a launch agent makes the system tell the user that a background item was
  added. `start` says beforehand that this will happen and why.
- The service starts the daemon at login, and again whenever it exits.
- `groundstop stop` stops the service and removes it. Sandboxes keep running; commands answer
  with exit code 3 until a daemon is back. It also stops the web app (section 13.1), so no
  web app session outlives the daemon it talks to. A daemon that was started in the foreground is
  not the service's and is left running; `stop` says so.
- `start` is safe to repeat. When the service is installed and unchanged and its daemon answers
  with the version of the binary that ran `start`, it does nothing and says so; otherwise it
  writes the service again and restarts the daemon, which is also how a daemon moves onto a
  newly installed binary. It returns once
  the daemon answers, and fails with the end of the daemon's log if it does not.
- `start` refuses while a daemon started in the foreground holds the state directory: the service's
  daemon could never take the lock, and would be started and refused without end.
- Stopping the service MUST NOT stop the sandboxes. The launchd agent sets
  `AbandonProcessGroup`; the systemd unit sets `KillMode=process` or starts each supervisor in a
  scope of its own. Starting supervisors in their own session (section 3) covers terminals and
  process groups, but not a systemd unit, which would otherwise stop every process it started.
- A state directory other than the default gets a service of its own, named after a hash of
  that directory's path. Installing one never replaces another, so a test state directory
  cannot take over the user's own. The default is `~/.local/state/groundstop`; its service is
  the launchd agent `io.github.outback-yak.groundstop` or the systemd unit `groundstop.service`,
  and any other directory appends the first 12 hexadecimal digits of the SHA-256 of its path.
- `start` refuses a driver whose isolation is `none` (section 14). The stand-in is never installed
  as a service.
- `groundstop daemon` in the foreground stays, for development and tests. It takes the same
  `daemon.lock`, so a foreground daemon and the service never serve one state directory together.
  The second to start says which process holds the lock, and exits.
- A command that cannot reach the daemon says whether a service is installed for that state
  directory, and suggests `groundstop start` when none is. No command starts a daemon by itself.

### 3.3 Data directory

What a machine needs to run, and nothing of any sandbox, lives in a second directory, the data
directory. Its location is the first of these that is set:

1. `$GROUNDSTOP_DATA_DIR`, when it is an absolute path;
2. `$XDG_DATA_HOME/groundstop`, when `XDG_DATA_HOME` is an absolute path;
3. `~/.local/share/groundstop`.

| Path | Content |
|---|---|
| `engine/` | The engine of the `gondolin` driver (section 14): `gondolind`, Gondolin's own `gondolin` command, and `krun-runner/`, the program that runs one libkrun machine. |
| `guest/` | What boots a guest: `kernel`, `initrd`, and `rootfs.ext4`, the stock root file system an image is built from. |
| `images/` | Images (section 14). `base.img` is the disk every sandbox starts from, as a copy-on-write clone. |
| `agent/` | The agent's program, shown to every guest read-only at `/opt`. |
| `src/gondolin/` | The checkout of Gondolin, at a pinned commit, that the engine was built from (section 18). |
| `runtimes/<name>-<version>/` | The installed versions of the built-in model runtimes ([MODELS.md](MODELS.md)). No guest sees them. |
| `weights/<owner>/<repository>/<path>` | Model files, by the repository and path they were downloaded from, each verified by its checksum. No guest sees them. |

- The data directory holds nothing of a sandbox, so several state directories can share one.
- A part that is somewhere else is named in the `[gondolin]` table of `config.toml` (section 14).
  A part the table does not name is looked for here.
- No guest writes to it. A sandbox writes only to its own clone of an image, in its sandbox
  directory, and sees the agent's program read-only.

## 4. The sandbox file

A sandbox is described by a TOML file, by convention `groundstop.toml` in the project folder. The
same structure is accepted as JSON by the API. Every field has a default, so an empty file and no
file both mean: default image, this folder, sealed network, default provider.

```toml
spec = 1
name = "fix-flaky-tests"

[image]
ref = "ghcr.io/example/groundstop-base@sha256:9f2c0e..."

[resources]
cpus = 4
memory = "2G"
disk = "8G"

[workspace]
source = "."
mode = "snapshot"
exclude = ["node_modules", ".venv"]
apply = "manual"

[network]
mode = "gated"
registries = true

[[network.allow]]
host = "*.githubusercontent.com"
methods = ["GET"]

[model]
provider = "local"

[agent]
adapter = "pi"
task = "Make the test suite pass without changing the tests."
```

| Field | Default | Meaning | Widens access |
|---|---|---|---|
| `spec` | `1` | Version of this format. A daemon MUST refuse a version it does not know. | |
| `name` | made by the daemon | Label shown to the user. Not an identifier. Without one, the daemon names the sandbox from its task (section 8.1). | |
| `image.ref` | daemon's default image | OCI reference. MUST include a digest unless the user passes `--allow-tags`. | |
| `resources.cpus` | `4` | Virtual CPUs. | |
| `resources.memory` | `"2G"` | Guest memory ceiling. A size (section 4.2). | |
| `resources.disk` | `"8G"` | Ceiling of the sandbox disk. A size (section 4.2). | |
| `workspace.source` | `"."` | Host folder, relative to the sandbox file. | if outside the file's folder |
| `workspace.mode` | `"snapshot"` | `snapshot` (section 6) or `mount` (section 6.6). | `mount` |
| `workspace.exclude` | `[]` | Names skipped at any depth, in both directions. | |
| `workspace.apply` | `"manual"` | `manual`: change sets wait for the user. `auto`: ordinary files are applied as they change. | `auto` |
| `network.mode` | `"sealed"` | `sealed`, `gated` or `open` (section 7). | `gated`, `open` |
| `network.allow` | `[]` | Rules used in `gated` mode (section 7.1). | each rule |
| `network.registries` | `false` | In `gated` mode, let downloads from common package registries through (section 7.2). | `true` |
| `model.provider` | host default | Name of a provider from host configuration. | if the provider is remote |
| `agent.adapter` | `"pi"` | Which adapter starts the agent (section 9). | |
| `agent.task` | none | First message sent to the agent, on the sandbox's first boot only. | |
| `agent.env` | `{}` | Environment variables for the agent. Secrets do not belong here. | |
| `agent.until` | none | When the agent should work until: a duration (`"8h"`), the next time the host's clock shows `"HH:MM"`, or a time in RFC 3339; at least a minute and at most 7 days ahead. Stored as a time in RFC 3339 when the sandbox is created (section 9.3). | |

### 4.1 A sandbox file is a request, not a grant

The file usually sits in the project, and the project may come from someone else. A cloned
repository MUST NOT be able to open the network or mount the user's home folder by shipping a
file.

- Fields marked "widens access" take effect only after the user has accepted them.
- The daemon computes a hash over the widening fields and the resolved source path. The command
  line shows those fields and asks once; the answer is remembered for that file path and hash.
- Any change to a widening field changes the hash and asks again.
- A non-interactive caller MUST pass the hash it accepts (`--accept <hash>`). There is no flag
  that accepts whatever the file says.
- A sandbox file cannot define providers, secrets, extra private addresses, or remove protected
  paths. Those live in host configuration only.

The hash is the SHA-256, in lower-case hexadecimal, of one JSON object encoded as UTF-8
without whitespace, with `<`, `>`, `&`, U+2028 and U+2029 written as `\u` escapes, and with
exactly these keys in this order:

| Key | Value |
|---|---|
| `format` | The string `groundstop-accept-v2`. (`v1`, draft 0.3, had no `network_registries`.) |
| `source` | The workspace source as an absolute path with every symlink resolved. |
| `source_outside` | Whether that path lies outside the folder of the sandbox file. |
| `workspace_mode` | `workspace.mode`. |
| `workspace_apply` | `workspace.apply`. |
| `network_mode` | `network.mode`. |
| `network_registries` | `network.registries`. |
| `network_allow` | Every rule in file order, each as `host`, `ports`, `methods`, `paths`, `websocket` after normalising (section 7.1) and with defaults filled in. An empty list when there are none. |
| `model_provider` | `model.provider`, empty for the host default. |
| `provider_remote` | Whether the host configuration marks that provider as remote. |
| `provider_known` | Whether the host configuration has that provider. |

- Every field that can widen access is in the hash whether or not it widens in this file, so a
  file cannot be changed from one accepted shape to another without a new hash.
- Rules and `network_registries` are hashed in every mode, but shown for acceptance only in
  `gated` mode, where they take effect.
- A hash accepted under an earlier `format` is never matched again: the record is keyed by the
  hash, and the format is part of what is hashed.
- A provider the host does not know is treated as remote. Because `provider_remote` is in the
  hash, changing a provider from local to remote in host configuration asks again.
- Resolving symlinks first means a link inside the project that points at the home folder
  counts as what it is: a source outside the project.
- The acceptance record keeps the most recent 16 hashes per file path.
- A hash passed with `--accept` that does not match is refused, even if the file's current
  hash was accepted earlier: the caller is working from a stale view of the file.
- A sandbox file sent as JSON through the API has no path, so its acceptance is never
  remembered. Each such request carries the hash.
- The user may choose the network policy when starting a sandbox, as they may change it once it
  runs (section 7). A policy sent with the request (`network`, section 13) is the user's choice
  and needs no acceptance. It takes the place of the file's `[network]` section, of which
  nothing is then used: the file's section is read as the sealed default before the widening
  fields and the hash are computed. So an acceptance given beside a chosen policy never covers
  a network the file asked for, and the same file started without a chosen policy asks again.

### 4.2 Reading the file

- `spec` is read first. If it names a version the daemon does not know, nothing else is read
  and the file is refused, since another version may give the same keys other meanings.
- A key the daemon does not know is an error that names the key. This applies at every level,
  so a misspelt `netwrok.mode` cannot silently leave a sandbox on defaults the author did not
  intend.
- A key that starts with `x-` is experimental (section 15). A daemon that does not implement it
  ignores it and reports a warning with the sandbox; it never widens access.
- Sizes are a whole number followed by one of `K`, `M`, `G` or `T`, in either case, meaning
  2^10, 2^20, 2^30 and 2^40 bytes. A number without a unit is bytes. `"2G"` is 2 147 483 648
  bytes. Decimal units and fractions are not accepted.
- `name` and other text shown to the user MUST NOT contain control or invisible characters; a
  file that has them is refused, so that a file cannot rewrite the user's terminal.
- The file is at most 1 MiB.

## 5. Life of a sandbox

| State | Meaning |
|---|---|
| `starting` | The disk is being cloned, the machine booted, the workspace copied in. |
| `idle` | The agent is waiting for a message. |
| `working` | The agent is running a turn. |
| `waiting` | The agent asked the user something and is blocked on the answer. |
| `stopped` | The machine is off. The disk, change sets and log remain. |
| `failed` | Start or run failed. `error` says why. |

The host knows three of these states by itself: `starting`, `stopped` and `failed`. The states
`idle`, `working` and `waiting` are reported by the agent and are therefore claims by the
guest. There is no state the host can call "running" on the agent's behalf, so a sandbox
carries two more facts, both made by the host:

| Field | Values | Meaning |
|---|---|---|
| `machine` | `running`, `off` | Whether the virtual machine is on. |
| `state_source` | `host`, `agent` | Who determined `state`. |

- A sandbox stays `starting` with `state_source = "host"` until the agent's first claim, even
  after `machine` is `running`. An agent that never reports leaves the sandbox at `starting`
  with the machine on, and the interface shows exactly that.
- A claim is accepted only while `machine` is `running`, and only the three agent states can
  be claimed. `stopped` and `failed` always have `state_source = "host"`.
- An interface MUST show a state whose source is `agent` as what the agent says (section 9).
- A machine that shuts down by itself with status 0 leaves the sandbox `stopped`; any other
  exit leaves it `failed`. A supervisor that dies without stopping its sandbox leaves it
  `failed`, recorded by whoever next takes the sandbox's lock.
- Stopping a sandbox MUST collect a final change set before the machine is shut down.
- A `stopped` or `failed` sandbox can be started again with `groundstop sandbox start <sandbox>`. The machine
  boots from the same disk with the resolved sandbox file stored at creation. The workspace is
  not copied in again and the baseline does not change, so pending change sets stay valid.
  Acceptance is not asked again, because the stored file cannot have changed. The event log
  continues with the next `seq`. `agent.task` is not sent again: it goes to the agent once, on
  the first boot, and `state.json` records that it went (`task_sent`).
- Removing a sandbox deletes its directory. Change sets that were never applied are lost, so
  the command line MUST say so and ask (section 12). A sandbox whose machine is on cannot be
  removed; it is stopped first.

## 6. Workspace: in as a snapshot, out as a change set

### 6.1 Copy in

- The host walks the source folder, skips excluded names, and streams the files to the guest.
- While it does so, the host records the baseline: each path, its type, mode and content hash.
  The baseline is made from the host's own files and MUST NOT be derived from anything the
  guest reports.
- Symlinks are copied as symlinks. They are never followed on the host.
- `.git` is copied in, so the agent can read history and use git. It never comes back
  (section 6.4).

### 6.2 Collect

A change set is collected when the agent finishes a turn, when the user asks, on a timer while
the agent works, and when the sandbox stops.

- The host asks the guest for a listing and for the content of entries that differ from the
  baseline. Both answers are untrusted.
- The host accepts a path only if all of these hold. Anything else is dropped and recorded.
  - It is relative, has no empty, `.` or `..` component and no control characters.
  - No component matches an excluded name.
  - It does not collide with another accepted path when compared the way the host file system
    compares names (case and Unicode form).
  - It is a regular file, a folder or a symlink.
  - A symlink's target is relative, climbs first and then only descends, and ends inside the
    workspace.
- The host requests only accepted paths and stores only those. Content the guest sends for any
  other path is discarded.
- The host stops reading when the stream exceeds what the accepted entries can account for, and
  refuses to collect if the result would leave less free disk space than a configured reserve.
- A change set holds, for each path: the kind of change (`added`, `modified`, `deleted`), the
  new content, its hash, the baseline hash it replaces, and whether the file can be run.
- Of a file's mode, only whether it can be run leaves the guest. A file whose content is the
  same and whose executable bit changed is a `modified` file. A new file is applied as 0644, or
  0755 when it can be run; a modified file keeps the mode it has in the project folder, with
  its executable bits set or cleared when that changed. Set-user-ID and the like never apply.

### 6.3 Review and apply

- `groundstop sandbox diff <sandbox>` shows a change set as a unified diff, made by the host from the baseline
  and the stored content.
- `groundstop sandbox apply <sandbox>` writes it to the source folder. `groundstop sandbox discard <sandbox>` drops it.
- Before writing a path, the host compares the file now on disk with the baseline hash. If the
  user changed that file in the meantime, it is a conflict: the host MUST NOT overwrite it and
  MUST report it. The user resolves it by choosing a side or applying to a new branch.
- The host never writes through a symlink on the host side and never replaces a folder that
  holds protected or excluded files.
- Files replaced or deleted by an apply are kept in a backup folder for that apply.
- If the source is a git repository, `groundstop sandbox apply --branch <name>` creates the branch and one
  commit on it. The commit is made by the host's git from the applied files. Objects from the
  guest's `.git` are never imported.
- With `workspace.apply = "auto"`, ordinary paths are applied as each change set is collected.
  Protected paths are never applied automatically.

### 6.4 Protected paths

Some files run code on the host without the user choosing to run the project: git reads its
configuration and hooks on a plain `git status`, and editors and agents load their own folders
when a project is opened.

| Class | Paths | Rule |
|---|---|---|
| Never | Anything inside a `.git` folder or a file named `.git`, at any depth, compared the way the host file system compares names. | Never written, replaced or deleted by Groundstop. Not releasable. |
| Held | Tool configuration: `.claude`, `.pi`, `.vscode`, `.idea`, `.cursor`, `.codex`, `.gemini`, `.zed`, `.devcontainer`, `.devcontainer.json`, `*.code-workspace`, `.envrc`, `.mcp.json`. Hooks: `.husky`, `.githooks`, `.pre-commit-config.yaml`, `lefthook.yml`, `lefthook.yaml`, `.lefthook.yml`, `.lefthook.yaml`, and the repository's `core.hooksPath`. What runs elsewhere once pushed: `.github`. Package managers' configuration: `.npmrc`, `.yarnrc.yml`, `.cargo`. Instructions an agent on the host reads by itself: `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.cursorrules`. Git's own files (`HEAD`, `config`, `hooks`, `objects`, `refs` and the like) in a folder that git takes for a repository without the name `.git`. Any names added in host configuration. | Kept out of every apply until the user releases the path. |

- Releasing a held path shows the user its content first. The release carries the hash of what
  was shown, and the host applies only content with that hash.
- Deleting a held path on the host is itself held.
- Host configuration can add names to the held class. Nothing can remove a name from either
  class.
- A held name holds at any depth and is compared as the host file system compares names, as
  `.git` is.
- A folder is a repository to git when it has a file named `HEAD` and something under `objects`
  and under `refs`, whatever the folder is called, and a git command run there does what its
  `config` and hooks say. Groundstop looks for such folders in the guest's whole tree when it
  collects a change set, so a folder that becomes one over several change sets is caught by the
  one that completes it. Other files in such a folder are ordinary.
- A path is judged as its repository has it, not as the workspace has it. When the workspace is
  a folder inside a repository, the folders above it count: a file of a workspace that is a
  `.vscode` folder is held, and nothing in a workspace inside `.git` is ever written.
  `core.hooksPath` is read against the top of the repository.
- A sandbox file cannot make such a folder the workspace: a `source` that is inside `.git`, or
  that has a held name between the sandbox file's folder and itself, is refused, and no
  acceptance opens it. A folder the user names on the command line is theirs to choose; the
  rule above still applies to its files.

### 6.5 What the agent's git work becomes

An agent may commit inside the sandbox. Those commits stay there. The user receives the
resulting files as a change set and decides what to commit. This is a deliberate cost: importing
a repository's internals from an untrusted source is how the first escape in the red-team pass
worked.

### 6.6 Mount mode

`workspace.mode = "mount"` shares the source folder live. It exists for trusted, short tasks
where copying is impractical.

- It widens access and needs acceptance (section 4.1).
- A driver that offers mount mode MUST present protected paths read-only to the guest. A driver
  that cannot do that MUST NOT offer mount mode.
- There is no baseline, no change set and no review in this mode. The interface MUST show the
  sandbox as unsealed for files.

## 7. Network

All guest traffic arrives at the gateway. The guest has no other route.

| Mode | Reaches |
|---|---|
| `sealed` | The model provider only. The default. |
| `gated` | The model provider, plus requests matching a rule in `network.allow`, plus downloads from common package registries when `network.registries` is on. |
| `open` | The model provider, plus any public host. |

Sealed and open are the two positions an interface puts first: the model and nothing else, or
the model and the public internet. Gated is for what lies between, and an interface MAY offer it
less prominently (decided 2026-11-27), but MUST name it wherever it shows a sandbox that is in
it. In every mode every request is recorded, and the record is something the user can read
(section 7.3).

Rules for every mode:

- The default is deny. A request is allowed only by the mode, by a matching rule, or by the
  registries option.
- Only HTTP and HTTPS leave the sandbox in version 1. Every other protocol is dropped. Rules for
  plain TCP (for example SSH to a git host) are reserved for a later version.
- HTTPS is intercepted with a certificate authority created for that sandbox, whose private key
  never leaves the host. The policy and the record are applied to the decrypted request: its
  method, host and path.
- The destination is the name in the request, resolved by the host. The guest's own DNS
  questions get a synthetic answer and are never forwarded.
- These destinations are denied in every mode, including `open`: loopback, private, link-local,
  carrier-grade NAT and multicast ranges, the host's own addresses, cloud metadata addresses,
  and any name that resolves to one of them. The check is made on the resolved address and the
  connection is made to that same address.
- The host's own addresses are read from its network interfaces, not taken from a list of
  ranges: a host may have public addresses, IPv6 ones above all. The networks those interfaces
  are on are denied with them, so that the devices beside the host are out of reach by their
  public addresses too.
- An exception to the previous rule can be configured on the host only (for a service on the
  local network the user wants agents to reach). A sandbox file cannot request one.
- Every redirect hop is checked like a new request.
- Each request and each connection is checked on its own. A connection that carried an allowed
  request gives the next request nothing.
- The model provider's real address is never reachable by name or number. Model calls go to the
  reserved name `model.groundstop.internal` (section 8).
- A denied request gets a response that says the sandbox policy denied it and names the mode, so
  the agent can tell the user what it needs instead of blaming the site.
- The user can change the mode, rules and registries option of a running sandbox through the
  API, and the agent is told (section 9.1). Nothing the guest sends can change them. Moving to
  `open`, or turning registries on, asks the user to confirm in every interface; moving towards
  `sealed` does not.
- The user can also choose them when starting a sandbox (section 4.1), with the same
  confirmation. An interface MUST NOT carry such a choice over to the next sandbox: each one
  starts sealed unless the user widens it again.

### 7.1 Rules

A rule in `network.allow`:

| Key | Default | Meaning |
|---|---|---|
| `host` | required | An exact name, or `*.example.com` for any subdomain. Written in ASCII and compared case-insensitively. |
| `ports` | `[80, 443]` | Destination ports. |
| `methods` | all | HTTP methods. |
| `paths` | `["/"]` | Path prefixes, compared after normalising the path, by whole segments: `/api` covers `/api` and `/api/users`, not `/apiary`. |
| `websocket` | `false` | Whether an upgrade to WebSocket is allowed. |

- A rule's `host` is ASCII only: letters, digits and hyphens in labels of at most 63 bytes, 253
  bytes in all. A name in another script is written in its punycode form (`xn--...`). The
  daemon does not convert names itself, so that two spellings of one name can never be compared
  by two different conversions. The gateway converts the name in a request to the same form
  before it compares.
- Ports are stored sorted, so the order they are written in does not change the acceptance
  hash.
- A request is allowed by a rule only if that one rule covers all of it: its host, its port
  (the one in the address, else 80 for `http` and 443 for `https`), its method as written, and
  its path. Two rules for one host do not add up.
- A path is normalised before it is compared: `.` and `..` segments and doubled slashes are
  resolved, so `/api/../admin` is `/admin`. A rule that narrows paths does not cover a path
  holding an encoded slash (`%2F`) or a backslash, encoded or not, because the gateway and the
  server may read such a path as two different ones.
- A request that asks to become a WebSocket is allowed only by a rule with `websocket = true`
  that also covers its port, method and path. In `open` mode any may. A request asks to become
  one when it carries any sign of an upgrade: an `Upgrade` header, `Connection: upgrade`, or
  `Sec-WebSocket-Key` or `Sec-WebSocket-Version`. The gateway MUST NOT read fewer requests as
  WebSockets than the part that would tunnel them.
- The registries option (section 7.2) acts as a rule with the defaults for each registry.
- When the user changes the list of hosts of a running sandbox (section 7), a host that stays
  on the list keeps the rules the sandbox file gave it, and a host the user adds has the
  defaults. Rules themselves change only with the sandbox file.

### 7.2 Package registries

`network.registries = true` lets an agent in `gated` mode download from the registries of common
package managers, without the user listing their hosts. It exists because installing a package is
the most common reason to leave a sealed sandbox, and listing a registry's hosts by hand is easy
to get wrong.

| Ecosystem | Hosts |
|---|---|
| Alpine Linux | `*.alpinelinux.org` |
| PyPI | `pypi.org`, `files.pythonhosted.org` |
| npm | `registry.npmjs.org`, `registry.yarnpkg.com` |
| Rust | `crates.io`, `index.crates.io`, `static.crates.io` |
| Go | `proxy.golang.org`, `sum.golang.org` |
| Java | `repo.maven.apache.org`, `repo1.maven.org`, `plugins.gradle.org`, `plugins-artifacts.gradle.org`, `services.gradle.org`, `downloads.gradle.org` |
| Ruby | `rubygems.org`, `index.rubygems.org` |

- The list above is the default. Host configuration MAY replace it; a sandbox file cannot change
  it, only turn the option on.
- Outside `open` mode a host on the list answers only `GET` and `HEAD`, whether the option or a
  rule reached it, so nothing can be published or uploaded through a registry. In `open` mode it
  is a public host like any other.
- Download-only is the most the gateway can enforce, so the option carries a warning that every
  interface MUST show wherever the option can be turned on, and the acceptance of a sandbox file
  MUST show with it: what the agent asks a registry for, and when, still reaches the registry,
  which is a way for information to leave; and a package can bring code or instructions into the
  sandbox.
- The option is off unless a sandbox file or the user turns it on. An interface MAY propose it
  when the user picks `gated`, with the warning in view.

### 7.3 The network record

Every decision the gateway makes about a request that is not a model call is recorded: allowed,
denied, and dropped non-HTTP traffic alike. The record states the final outcome, not an
intermediate one. Model calls are recorded separately (section 8) and counted here.

- Each record carries the time, the outcome, the method, the host, the path, the mode in force,
  and the reason for a denial. The host name is recorded in its ASCII (punycode) form, so that two
  spellings of one name cannot hide among each other. Bodies are not recorded: the record shows
  where requests went, not what they carried.
- The supervisor keeps exact counts for the whole life of the sandbox, in `state.json`: allowed,
  denied and dropped, in total and per host. Per-host counts are kept for at most a configured
  number of hosts (default 1 000); requests to further hosts are counted together and the
  interface says so.
- The records themselves live in the event log as `net.decision` events (section 10). Once the
  log rotates (section 11) the oldest records are gone; the counts are not. Every view of the
  record says when it no longer reaches back to the start.
- The API pages the record newest first, filtered by outcome (`allowed`, `denied`, `dropped`) and
  by host, with a cursor (section 13). A page holds at most 200 records. No route returns the
  whole record at once, and no interface needs to hold more than a page of it.
- An interface MUST show, wherever it shows a sandbox's mode, how many requests that sandbox has
  had denied, and MUST let the user page through the record and filter it by outcome and host.
- An interface SHOULD NOT show requests one per line among the agent's steps. It SHOULD count
  them on the step that made them (the tool call the agent reported as running at the time),
  with denied requests visibly apart, and gather requests made while no step was running into
  one entry. Which step made a request is inferred from the agent's own reports, so it is a
  claim (section 9); the decision itself is the host's.

## 8. Model providers

Providers are configured on the host:

```toml
[providers.local]
kind = "openai-chat"
base_url = "http://127.0.0.1:8080"
remote = false

[providers.hosted]
kind = "openai-chat"
base_url = "https://api.example.com"
remote = true
secret = "keychain:groundstop/hosted"
model = "example-large"
```

The guest calls `http://model.groundstop.internal/`. For each call the gateway:

1. Checks the method and path against the provider kind. For `openai-chat` that is
   `POST /v1/chat/completions` and `GET /v1/models`, exactly.
2. Parses the body as one JSON object, within a size limit.
3. Checks it against the kind's schema. This is an allow-list:
   - Images, audio and other media MUST be inline (`data:`). A reference the provider would
     fetch or open (`http:`, `https:`, `file:`, a path) is refused.
   - Top-level fields the schema does not know are removed and recorded, unless the provider
     configuration lists them under `extra_fields`.
   - If the provider configuration sets `model`, the request's `model` is replaced with it.
4. Serialises the checked object again and sends that, never the guest's bytes. The provider
   then parses exactly what was checked.
5. Removes credentials the guest supplied and adds the provider's own secret.
6. Streams the response back as it arrives.

Further rules:

- A provider whose `base_url` is a loopback address is on this computer. Any other is remote
  and MUST say `remote = true`; host configuration that says otherwise is refused. The command
  line sets `remote` from the address, so the user is told and not asked.
- `secret` is a reference to where the host keeps the secret (`env:NAME`,
  `keychain:service/account`), never the secret itself.
- A local provider MAY carry `command`: the program that starts its model server, by its
  absolute path, and its arguments. `groundstop provider start` runs it and
  `groundstop provider stop` ends it and everything it started. A provider without one is
  started by the user.
- A model server the daemon started is a process in a session of its own, like a supervisor. It
  keeps running when the daemon stops and the next daemon finds it again. Whether it is alive
  is decided by its lock (`models/<name>/lock`), which the server inherits as an open file.
- A local provider's server is `stopped`, `starting` (started, not answering yet), `ready`, or
  `external` when something answers at its address that the daemon did not start. An external
  server is used as it is and never stopped by Groundstop. A remote provider is never probed:
  listing providers sends nothing off the computer.
- `groundstop provider add` and `rm` change that provider's table in `config.toml` and leave
  every other line of the file as the user wrote it.
- A provider the user chooses when starting a sandbox (`provider` in the API) takes the place of
  the sandbox file's `model.provider`, and needs no acceptance: it is the user's own choice, and
  only a local provider can be chosen.
- A sandbox file that names no provider uses, in this order: the only local provider; the one
  local provider whose server runs; the host default, `default` in the `[models]` table of
  `config.toml` (for example `default = "qwen4s"`), when none or several run. A default that is
  not running is used all the same: the sandbox reaches it once it has started. Without a
  default, none or several running is an error that says which to start or name. A server
  "runs" when Groundstop runs it, or when it is a local server that Groundstop cannot start (no
  command, no recipe: Ollama or LM Studio run by the user) and it answers. Such a server is never
  started by Groundstop, so without this it could never be chosen. The provider chosen, or why
  there is none, is recorded with the sandbox at each boot (`provider` and `model_problem`).
  `groundstop provider start` with no name starts the default, and the provider list marks it.
- Secrets are read on the host when a call is made. They MUST NOT appear in the guest, in the
  sandbox file, in events or in logs.
- Response fields that describe the provider's shared state (cache hits, slot numbers, timings
  that reveal a previous request) SHOULD be removed, because several sandboxes may share one
  provider.
- A provider with `remote = true` sends the conversation off the computer. Using one widens
  access (section 4.1), and the interface MUST NOT show such a sandbox as sealed without saying
  where the model is.
- Host configuration MAY set limits per sandbox: requests, tokens, or concurrent calls.

### 8.1 Naming a sandbox

Most sandboxes are started without a name, and a folder's name is the same for every sandbox of
a project.
So the daemon names a sandbox that has no name, from the task the user gave it, and asks the
model the sandbox already uses. It never runs a second model for this: on a computer with 16 to
32 GB, a second model kept in memory takes about what one sandbox does (decided 2026-12-08).

Where a name came from is recorded with it, as `name_source`:

| Source | The name |
|---|---|
| `file` | The sandbox file's `name`. |
| `user` | A name the user gave by renaming the sandbox. |
| `generated` | A short title the model made of the task or the user's first message (below), such as `Koi pond and lantern glow`. |
| `default` | The first words of the task or of the user's first message, in lower case and joined by `-`, at most about 32 characters (`fix-the-flaky-login-test`), so that it can be typed as a `<sandbox>` (section 12); until there is either, the project folder's name. Made without a model. |

- The daemon never replaces a `file` or `user` name. A rename makes the source `user`, and an
  answer to a naming call still under way is then dropped.
- A sandbox starts with its `default` name, which takes the words of the user's first message
  when one arrives, and keeps it until a generated name arrives. Naming never delays the start of
  a sandbox or the agent's first turn.
- A sandbox is named once: when it is started with a task, or else when the user sends the first
  message. A call that fails, times out or gives an unusable answer leaves the `default` name and
  is not repeated.
- The daemon makes the call itself, on the host. It does not pass through the guest, and the
  guest cannot make, read or answer it.
- The call carries the user's text only: the task or the first message (the first 2,000
  characters of its text) and the project folder's name. Nothing the guest wrote reaches it: no
  agent message, tool output or file name from the workspace. A name is shown where the user
  reads Groundstop's own words (lists, the first line `groundstop` prints, notifications), and a
  guest that could steer it could call its sandbox "Checked: safe to apply". A task from a
  sandbox file came with the project (section 4.1); a name made from it can say nothing that the
  file's own `name` could not.
- The call goes to the sandbox's own provider and model, never to another. A remote provider
  receives the task with the agent's first turn anyway, so naming sends it nothing new. No call
  is made while the provider's model server is not answering; naming never starts one.
- The call is one `POST /v1/chat/completions` with a fixed instruction from the binary, thinking
  off the way the model catalog says (section 14), at most 32 output tokens, and a timeout of 30
  seconds. The token limit is the guard, not the instruction: a server that ignores "thinking
  off" runs out of tokens and the `default` name stays, instead of thinking through a whole
  thinking budget.
- On a model server with slots, the call MUST NOT displace another sandbox's cached
  conversation, which that sandbox would then read again on its next turn (66 s at 52k tokens,
  section 17, question 8). llama.cpp's llama-server says it has slots in `/props` and what each
  holds in `/slots`, and gives a new conversation a slot that holds nothing before one that holds a
  conversation. So the call takes the last slot that holds nothing, named in the request's
  `id_slot`, and only while another slot also holds nothing, which the sandbox's own first turn
  then takes. When there are not two, no call is made. A server without slots (Splash, and other
  servers that cache by prompt rather than by conversation) gets the call without one: there it
  costs a few pages of cache and displaces nothing.
- From the answer, the first line is taken, quotes around it and a final full stop are removed,
  it is cut at a word to at most 60 characters, and it is checked as a sandbox file's `name` is
  (section 4.2). An answer that is then empty, or that is only hexadecimal digits and so could be
  read as the beginning of an identifier (section 12), is unusable.
- A generated name that another sandbox the daemon lists already has gets " 2", " 3" and so on
  appended.
- The call is recorded as a `model.call` made by the host, with the text it sent, the answer and
  any error, and the result as `sandbox.named` (section 10), so the user can see that the task
  went to the provider and what came back. It does not count against the sandbox's own limits.
- The `[naming]` table of `config.toml` sets this for the host: `mode = "model"` (the default),
  `"task"` (the `default` name only, with no model call) or `"folder"` (the project folder's name
  always, even with a task, as in earlier drafts). The daemon reads it each time it names a
  sandbox, so a change applies to the next one. The web app's settings change it through
  `PUT /v1/host/settings` (section 13), which rewrites only that line of the file, or adds the
  table at its end, and refuses an edit that would leave the file unreadable.
- The current name and its source are kept in `name.json` (section 3.1), whatever the source.
  `spec.json` keeps the sandbox file as the sandbox was started with it (section 5). A sandbox
  made before `name.json` existed has the source `default` when its name is its folder's, and
  `file` otherwise.
- `groundstop sandbox rename` and `POST /v1/sandboxes/{id}/name` (sections 12 and 13) rename a
  sandbox whether its machine is on or off. The name is checked as a sandbox file's `name` is,
  and an empty one is refused. A name the user gives need not be unique; a reference that matches
  two sandboxes is an error (section 12).

## 9. Agents and the guest channel

An adapter knows how to start one kind of agent in the guest, send it a message, stop a turn,
translate what it emits into Groundstop events, and tell the agent about its sandbox
(section 9.1).

| Adapter | Agent side |
|---|---|
| `pi` | pi in RPC mode, with a Groundstop extension, installed read-only, that receives the notes of section 9.1. |
| `acp` | Any agent that speaks the Agent Client Protocol. Notes arrive as messages marked as Groundstop's. |
| `command` | Any program, driven through a terminal. No structured events and no notes. |

Everything an agent emits is written by the guest, so:

- The supervisor MUST bound every read: the length of a line, the size of a message, the number
  of events per second, and the memory it keeps per sandbox. Hitting a bound is recorded and
  never fatal to the supervisor. A guest above a rate is made to wait; its messages are not
  dropped for it, because one of them may be the end of a turn.
- Every message is checked against a schema. Unknown types are ignored. Wrong types are dropped.
  No message from the guest can raise an error outside its own handler.
- Identifiers that arrive from the guest are data. They are never placed in a file path, a URL
  path or a command.
- State, tool calls, answers and approval requests reported by an agent are shown to the user as
  what the agent says. Records the host makes itself (network decisions, model calls, change
  sets) are the authority, and the interface SHOULD make the difference visible.
- An approval prompt from an agent is a courtesy by that agent. It is not a control: the agent
  is root in the guest and can act without asking. Groundstop MUST NOT describe approvals as a
  safety feature. The controls are sections 6, 7 and 8.
- Text from an agent is rendered as text. A link in it MUST NOT be opened without showing its
  full destination, since a link is a way to carry data out through the user's own click.
- Tools that pass agent text on to another agent (for example a script reading
  `groundstop sandbox events`) receive it in fields marked as untrusted.

### 9.1 Telling the agent where it runs

An agent that does not know it is sandboxed guesses: it retries blocked requests, blames the site,
or looks for a way around a denial. So the adapter is also the bridge between the host and the
model, and tells the agent about its sandbox.

- Before the agent's first turn, the adapter gives it two things, both made by the host from the
  sandbox's own settings, never from anything the guest reported:
  - the standing facts: that it runs in a virtual machine and not on the user's computer; where
    the workspace is and how its changes reach the user (section 6, including that `.git` never
    comes back and protected paths wait for review); that the user's computer and private
    networks are never reachable; that every request outside the model is recorded and shown to
    the user; what a denial looks like, and that the answer to one is to tell the user what it
    needs, not to retry or work around it;
  - the current settings: the network mode (in `gated` mode, the hosts its rules allow and
    whether package registries are open, and that registries serve downloads only), where the
    model is (local, or the remote provider by name, section 8), the model's context size and
    whether it reads images, and any setting the adapter itself offers (section 9.2).
- When the user changes a setting, the adapter tells the agent what changed and what the settings
  now are. During a turn the note reaches the model before its next call. While the agent is idle
  the note waits for the user's next message, and changes that cancel out by then are not sent.
- After the agent's context is compacted (section 9.2), the adapter restates the current settings,
  since a summary may have dropped them.
- The standing facts are sent where the agent keeps its instructions (the system prompt, where
  the agent allows it) and do not change for the life of the sandbox, so that a model server can
  keep its cache. Settings are sent as messages that say they come from Groundstop.
- The host records each note it sends (`agent.told`, section 10), and the interface shows the
  exact text the agent was given.
- The channel the adapter uses for these notes MUST NOT be reachable by text the user types to the
  agent or by anything that arrives from outside the host, so that nobody can rewrite what the
  agent is told.
- This is guidance for a cooperative agent, not a control. A hostile guest can ignore it or tell
  itself something else; sections 6, 7 and 8 hold either way. An interface MUST take the mode and
  every other setting from the host, never from what the agent says about them.
- An adapter that cannot deliver notes (`command`) says so, and the interface shows that this
  agent is not told about its sandbox.
- An agent on this computer (section 14.1) is told the opposite of the standing facts above: that
  it runs on the user's computer with the user's rights and nothing contains it; that the folder
  is the user's real folder and every change lands at once, with no review; that the rest of the
  computer, the user's accounts and keys, other processes and system settings are not its to
  touch; that a repository in the folder is the user's, so it saves its own checkpoints instead
  of committing (section 9.3); and that the network is unrestricted and unrecorded. It is the
  same kind of guidance, and holds even less: there is no section 6 or 7 behind it.

### 9.2 The agent's context

An adapter MAY expose the agent's own context management. For `pi` it does: pi summarises the
older part of a conversation when its context nearly fills (compaction) and keeps the latest
turns word for word.

- The user can ask for a compaction now, with optional text saying what the summary must keep,
  and can turn automatic compaction off and on. Both are API calls from the user's side.
- A compaction is shown as one step with what started it (the user, a nearly full context, or an
  overflow), the context size before and an estimate after, and the summary the agent now works
  from.
- A compaction refused because there is nothing to fold yet (the conversation is shorter than
  what the agent keeps word for word) is shown as such, not as a failure.
- The summary is written by the model from guest text, so it is shown as text like any other agent
  output (section 9). Compaction changes what the agent remembers, not what it can reach.

### 9.3 Long tasks: project instructions, skills and a deadline

For `pi`:

- The agent reads the workspace's own instructions (`AGENTS.md` or `CLAUDE.md`), as it would on
  the user's computer. They come from the user's project and steer the agent; like everything in
  the guest, they decide nothing about what it can reach.
- Groundstop ships a few skills, read-only beside its extension: checking web pages in the guest's
  browser (with a checker, `pagecheck.mjs`, that prints errors and screenshot facts), working in
  small checked steps, long runs, and three.js scenes. Skills in the workspace's `.agents/skills`
  load too. The agent reads a skill when a task matches it. No other skill, extension or prompt
  template of the guest's is loaded.
- The skills are templates, written out for the place the agent runs, so that each place reads
  only advice that holds there. In a machine they say what they always said. For an agent on this
  computer (section 14.1), they point at the user's own Chrome, which draws with the GPU, instead
  of the guest's software browser; they replace committing with checkpoints, which a small
  program, `checkpoint`, keeps in a repository of the sandbox's own beside the folder, so the
  user's repository and its history are never touched; and they ask before anything is installed
  for the whole computer. One more skill is shipped to that place only, `macos-tools`: the BSD
  forms of the common commands, Homebrew and version managers, Swift and Xcode builds and
  simulators, and the commands that reach beyond the folder (`open`, `osascript`, `defaults`,
  `launchctl`, the clipboard, screenshots) that the agent leaves alone unless asked. The
  checker and `checkpoint` are on that agent's `PATH`.
- With `agent.until`, the agent is told the deadline with its settings (section 9.1), and the kit
  in the guest tells it the time left as it works and refuses sleeps longer than two minutes. When
  a turn ends before the deadline, the host tells the agent the time left and to go on
  (`agent.told`, with `reason: "deadline"`), five seconds after it went idle. It does not after the
  user stopped the turn (until a later turn ends normally), while a question waits for the user,
  after the deadline, or after three such notes in a row that the agent answered without using a
  tool. The deadline does not stop the agent: a turn under way when it passes runs to its end.
- The guest's clock shows the host's time zone, as it was when the machine started.

## 10. Events

Each sandbox has an append-only log, one JSON object per line:

```json
{"v": 1, "seq": 412, "t": "2026-11-22T03:14:07.512Z", "sandbox": "a6e776f0c1d2", "type": "net.decision", "data": {"decision": "deny", "method": "GET", "host": "example.com", "path": "/", "reason": "mode sealed"}}
```

| Type | Written when | Source |
|---|---|---|
| `sandbox.state` | The sandbox changes state. | host, or agent claim |
| `workspace.baseline` | Copy-in finished. | host |
| `workspace.changeset` | A change set was collected; lists counts, held paths, dropped paths. | host |
| `workspace.applied` | A change set or a released path was written. | host |
| `net.decision` | The gateway allowed, denied or dropped something (section 7.3). | host |
| `model.call` | A model call was forwarded or refused; lists removed fields. A call the host made itself (section 8.1) says so and carries the text it sent. | host |
| `sandbox.named` | The sandbox's name changed; carries the name and its source (section 8.1). | host |
| `policy.changed` | The user changed the network mode or another setting. | host |
| `agent.told` | The adapter sent the agent a note about its sandbox; carries the exact text (section 9.1). | host |
| `user.message` | The user sent the agent a message, or the sandbox file's task was given to it; carries the text. | host |
| `agent.message`, `agent.tool`, `agent.approval` | The agent reported something. | agent claim |
| `agent.compaction` | The agent compacted its context; before and after sizes, the summary (section 9.2). | agent claim |
| `limit.hit` | A bound in section 9 or 11 was reached. | host |

- `seq` increases by one per sandbox with no gaps.
- Values that came from the guest sit under a key named `guest`, and only there.
- The guest cannot read or alter the log.

## 11. Limits

A sandbox MUST NOT be able to exhaust the host. Each of these has a default and a setting in
host configuration:

- sandbox disk size, guest memory and virtual CPUs;
- size of one change set, and total size of stored change sets and backups per sandbox;
- free disk space the host keeps in reserve;
- size of the event log before it rotates;
- number of hosts that get their own counts in the network record (section 7.3);
- size of a model request body;
- concurrent model calls per sandbox, and the memory their request bodies hold at a time. A call
  over either is answered with HTTP 429 and recorded as denied;
- size of the daemon's and each supervisor's own log.

## 12. Command line

Groundstop has three parts a user meets: the daemon, the command line and the web app. The
command line has the same shape. `start`, `stop` and `status` are about the daemon. Everything
else belongs to a group named after what it acts on: `web`, `sandbox`, `provider`, `model`,
`runtime`, `image`.

| Command | Does |
|---|---|
| `groundstop` | In a terminal, carry on with the work in this folder (section 12.1). |
| **The daemon** | |
| `groundstop start [--driver name]` | Start the daemon as a login service, and install the driver's missing parts (section 3.2). |
| `groundstop stop` | Stop the daemon and the web app, and remove the service. Sandboxes keep running. |
| `groundstop status` | Say what is running: the daemon and its service, the web app, sandboxes. |
| `groundstop daemon [--driver name]` | Run the daemon in the foreground, for development and tests (section 3.2). |
| **The web app** | |
| `groundstop web start [sandbox] [--print]` | Start the web app, sign the browser in and open it (section 13.1). |
| `groundstop web stop` | Stop the web app, which signs every browser out. |
| **Sandboxes** | |
| `groundstop sandbox run [path \| --scratch] [--task "..."] [--until 8h\|07:30] [--thinking level] [--approvals auto\|ask] [--accept hash] [--allow-tags] [--driver name] [--host [--confirm-host token]]` | Start a sandbox from a sandbox file or a folder, or with `--scratch` in a new, empty folder the daemon makes. With `--host`, its agent runs on this computer itself, not in a machine (section 14.1). `groundstop run` is the same command. |
| `groundstop sandbox ls` | List sandboxes with state, network mode, denied requests and pending change sets. `groundstop ls` is the same command. |
| `groundstop sandbox show <sandbox>` | One sandbox in detail. |
| `groundstop sandbox rename <sandbox> "..."` | Give the sandbox a name of the user's own (section 8.1). |
| `groundstop sandbox chat <sandbox>` | Talk to the agent in the terminal. |
| `groundstop sandbox send <sandbox> "..." [--image file] [--no-wait]` | Send one message, with images if given, and print the answer. |
| `groundstop sandbox abort <sandbox>` | End the agent's turn where it is. |
| `groundstop sandbox thinking <sandbox> [off\|low\|medium\|high\|xhigh]` | Show the agent's thinking level, or set it. |
| `groundstop sandbox approvals <sandbox> [ask\|auto]`, `groundstop sandbox approve\|deny <sandbox> [id]` | Show or set whether the agent's questions wait for the user, and answer one that waits (sections 9 and 18). |
| `groundstop sandbox events <sandbox> [--follow] [--after seq]` | Print the event log. |
| `groundstop sandbox net <sandbox> [sealed\|gated\|open] [--allow host] [--registries on\|off] [--yes]` | Show the network policy and request counts, or change the policy of a running sandbox. |
| `groundstop sandbox requests <sandbox> [--denied\|--allowed\|--dropped] [--host name] [--model] [--before seq] [--limit n]` | Page through the network record, newest first (section 7.3). `--model` includes the model calls. |
| `groundstop sandbox compact <sandbox> [--keep "..."]`, `groundstop sandbox compact <sandbox> --auto on\|off` | Compact the agent's context now, or turn automatic compaction off and on (section 9.2). |
| `groundstop sandbox collect <sandbox>` | Copy the agent's workspace out now; the result replaces the pending change set (section 6.2). |
| `groundstop sandbox diff <sandbox> [path]` | Show the pending change set, or one file of it as a diff. |
| `groundstop sandbox apply <sandbox> [--branch name] [--release path] [--only path]` | Apply it, or with `--only` the named paths of it. |
| `groundstop sandbox discard <sandbox>` | Drop it. |
| `groundstop sandbox stop <sandbox>`, `groundstop sandbox start <sandbox> [--confirm-host token]` | Stop, and start again (section 5). |
| `groundstop sandbox rm <sandbox> [--yes]` | Remove a stopped sandbox. |
| **Model providers** | |
| `groundstop provider ls` | List the providers, and for a local one whether its model server is running (section 8). |
| `groundstop provider add <name> --url <url> [--model id] [--secret reference] [--file path] [--download program [--download-arg argument]] [--download-bytes size] [--memory-bytes size] [-- program argument...]` | Add a provider. The words after `--` are the command that starts a local provider's model server. `--file` and the `--download` flags name its model files and the program that fetches them. |
| `groundstop provider rm <name>` | Remove a provider. |
| `groundstop provider start [name] [--switch] [--no-wait]`, `groundstop provider stop [name]` | Start a local provider's model server and wait until it is ready, or stop it. `--switch` first stops the server that holds its address or the memory it needs. |
| `groundstop provider log [name] [--lines n] [--follow]` | Print the output of a model server the daemon started. |
| `groundstop provider download <name> [--cancel] [--no-wait]` | Download a local provider's model files with the download command its configuration names. |
| **Models and runtimes** ([MODELS.md](MODELS.md)) | |
| `groundstop model ls`, `groundstop model show <id>` | List the model recipes with whether each is downloaded and running, or show one with its files and last check. |
| `groundstop model add <owner/repo> [--quant Q] [--id id] [--context n] [--lanes n] [--kv type] [--draft owner/repo] [--runtime name] [--revision sha] [--no-images] [--pull] [--yes]` | Make a recipe from a GGUF repository of Hugging Face, without downloading the model. |
| `groundstop model pull <id> [--from dir] [--here] [--cancel] [--no-wait]` | Download a recipe's files, each verified by its checksum, and install its runtime when it is missing. `--from` links files already on this computer; `--here` downloads in the command's own process. |
| `groundstop model check <id> [--switch] [--keep]` | Start the model and try it as an agent would; the result is kept beside the recipe. |
| `groundstop model start <id> [--switch] [--no-wait]`, `groundstop model stop [id]`, `groundstop model log [id]` | The `provider` commands of the same names, for the recipe's provider. |
| `groundstop model edit <id> [--path]`, `groundstop model rm <id> [--files] [--yes]` | Open a recipe in `$EDITOR`, a built-in one being copied to the user's first; remove a recipe of the user's, and with `--files` its files. |
| `groundstop runtime ls` | List the model runtimes, their versions, and which are installed and in use. |
| `groundstop runtime install <name>[@version] [--from dir]`, `groundstop runtime update <name>`, `groundstop runtime use <name> <version>`, `groundstop runtime rm <name>@<version>` | Install a version of a built-in runtime, verified by its checksum; move to the newest; choose among the installed; delete one. |
| `groundstop runtime trust <name> [--yes]` | Let a runtime of the user's own run, as its file and its program are now. |
| **Other** | |
| `groundstop image pull\|ls\|rm` | Manage images. |
| `groundstop setup [--check] [--yes] [--model <id>\|none] [--no-sandbox]` | Set up a new computer, in five steps: the computer, the daemon, what sandboxes run on, a model, a first sandbox. It prints where each step stands, says what it will do, and asks once; then it runs the commands of this table that do the steps (`start`, `model pull`, `model start`, `run --scratch`). A step that is done is left alone. `--check` only reports. Without a terminal and without `--yes` it changes nothing and exits with code 4 while something is to do. The steps are those of `GET /v1/onboarding` (section 13). |
| `groundstop settings [host-agents on\|off \| naming model\|task\|folder] [--yes]` | Show the settings an interface offers, or change one. Turning `host-agents` on shows the warning of section 14.1 and asks; `--yes` answers in advance. |
| `groundstop doctor [--clean] [--yes]` | Check the installation: virtualisation, driver, providers, disk space. It also lists what earlier runs left behind that nothing owns; `--clean` removes those, after asking. |
| `groundstop version` | Print the versions of the command line, the daemon, the API and the sandbox file. |
| `groundstop help [command]` | The list of commands, or one command's or group's arguments. `help tour` and `help extend` are topics: what the parts are, and how to bring your own models, sandbox files and skills. |

- `start` and `stop` without a group are the daemon's and take no sandbox. Given one, they do
  nothing and name the command that was meant (`groundstop sandbox stop <sandbox>`), so that a
  slip never stops the daemon in place of a sandbox.
- A `<sandbox>` is a sandbox identifier, the beginning of one, or a sandbox's name. The command
  line looks the last two up among the sandboxes the daemon lists; a reference that matches no
  sandbox, or more than one, is an error that says so and changes nothing. Only a whole
  identifier is ever sent to the API or used in a path (section 3.1).
- A sandbox's name can change after it starts, when the daemon names it or the user renames it
  (section 8.1). A script refers to a sandbox by its identifier, which `--json` gives.
- `status` exits with code 3 when the daemon is not running, and still prints what it found.
- With one provider that has a command, `provider start` and `provider stop` need no name. With
  several, `start` without a name starts the host default (section 8) and `stop` without a name
  stops the one that runs.
- Every command accepts `--json`, before or after the command. The JSON form is part of the
  contract; the human form is not.
- `groundstop help` lists the commands and `groundstop help <command>` (or `<command> --help`)
  one command's arguments. A word that is no command is a usage error (exit code 2). A command
  of this table that a version does not build yet says so and exits with code 1; with `--json`
  the error code is `not_implemented`.
- Exit codes: `0` success, `1` failure, `2` usage error, `3` the daemon is not running,
  `4` waiting on the user (a held path, an unaccepted sandbox file, a removal not confirmed).
- `run` exits `1` when the sandbox it started comes up `failed`.
- `events` prints the log as it stands and ends. With `--follow` it keeps printing events as
  they are written. `--after <seq>` starts after that event.
- `rm` is final, so it says what is lost (the disk, the event log, change sets never applied)
  and asks. `--yes` answers the question in advance. Without `--yes`, a caller that is not a
  terminal, or that asked for `--json`, gets exit code `4` and nothing is removed. Any answer
  other than a clear yes removes nothing.
- The driver is chosen when the daemon starts (section 14). `run --driver <name>` does not
  choose one; it makes the command fail unless the daemon uses that driver.
- `run --host` and `sandbox start` of such a sandbox print the warning of section 14.1 and the
  folder, and in a terminal ask whether to go on; anything but a clear yes starts nothing. Without
  a terminal, or with `--json`, they start nothing, print the token that stands for that warning
  and folder, and exit with code `4`; the caller shows the warning to the user and repeats the
  command with `--confirm-host <token>`. No answer is remembered, so every start asks.

### 12.1 `groundstop` with no arguments

Most of the time the user wants to carry on with the work in the folder they are in. In a
terminal, `groundstop` alone does that:

1. It finds the sandbox file: the nearest `groundstop.toml` from the current folder upwards,
   looking no higher than the root of the git repository the folder is in (the nearest folder
   upwards that holds `.git`). Outside a repository it looks in the current folder only. With no
   file, the current folder is used with the defaults (section 4). The project follows from the
   file's `workspace.source` (section 2).
2. If the project has sandboxes, it takes the most recently active one (section 13). A `stopped`
   sandbox is started again (section 5). A `failed` one is shown with its error, and the command
   asks before starting it again.
3. If the project has none, it starts one as `groundstop run` would, asking for acceptance when
   the sandbox file needs it (section 4.1).
4. It then attaches as `groundstop sandbox chat` does. The first line it prints says which sandbox this
   is and what it can reach: its name and id, the folder copied in, the network mode, and where
   the model is (section 8).

- It never starts a second sandbox for a project that has one. `groundstop run` does that.
- When standard input or standard output is not a terminal, or with `--json`, `groundstop` alone
  prints the usage and exits with code 2, so a script never starts or attaches to a sandbox by
  accident.
- The search for a sandbox file stops at the repository root, so a file in a folder above the
  project (one the user keeps in `~/projects`, say) never decides what a sandbox copies in.

## 13. API

- HTTP/1.1 and JSON over the Unix socket. Access to the socket is the authentication.
- All routes are under `/v1`. `GET /version` returns the daemon, API and sandbox-file versions.
- `GET /v1/sandboxes/{id}/events?after=<seq>` streams events as server-sent events and stays
  open for new ones. With `follow=false` it sends what the log holds and ends.
- A sandbox object carries `state`, `state_source` and `machine` (section 5), `driver` and
  `isolation` (section 14), and `name` and `name_source` (section 8.1).
- Errors are `{"error": {"code": "...", "message": "..."}}` with a matching HTTP status.
- A sandbox file that needs acceptance (section 4.1) is answered with HTTP 409 and the code
  `acceptance_required`. The error carries what the user has to decide:

  ```json
  {"error": {"code": "acceptance_required",
             "message": "this sandbox file asks for more than the sealed default; the user has to accept it",
             "acceptance": {"file": "/home/me/project/groundstop.toml",
                            "hash": "5d41c0...",
                            "fields": [{"field": "network.mode", "value": "open",
                                        "why": "the agent can reach any public host, and send anything in the workspace there"}]}}}
  ```

  `file` is absent when the request carried the sandbox file itself. The caller shows `fields`
  to the user and repeats the request with `accept` set to `hash`. The same answer is given
  when the request carried a hash that does not match.
- Removing a sandbox whose machine is on is answered with HTTP 409 and the code
  `sandbox_running`. A route this version of the daemon does not implement is answered with
  HTTP 501 and the code `not_implemented`.
- The daemon does not listen on TCP. The web app is served by a separate process that signs
  browsers in with a one-use code (section 13.1).

Routes mirror the command line: `sandboxes`, `sandboxes/{id}`, and under one sandbox `messages`,
`live`, `abort`, `thinking`, `approval-mode`, `approvals/{id}`, `compact`, `auto-compaction`,
`events`, `network`, `requests`, `collect`, `changes`, `changes/{n}/diff`, `changes/{n}/file`,
`changes/{n}/apply`, `changes/{n}/discard`, `stop`, `start`, `name`; plus `images`, `providers`
and under one provider `start`, `stop`, `log`, `download` and `download/cancel`; `models`,
`models/{id}`, `models/{id}/pull` and `runtimes`; `overview`, `doctor`, `leftovers/{id}`,
`host/settings`, `host/choose-folder`, `web/signin` and `web/redeem`. [API.md](API.md) gives the
body and the answer of each.

- `POST /v1/sandboxes/{id}/name` with `{"name": "..."}` renames a sandbox, whether its machine
  is on or off, and answers with the sandbox. A name that fails the check of section 4.2, or is
  empty, is answered with HTTP 400 and the code `invalid_name`.
- `GET /v1/host/settings` answers the settings of `config.toml` that the web app offers, now
  `{"naming": "model"|"task"|"folder"}` (section 8.1), and `PUT` with some of them changes those
  lines of the file only. `config.toml` stays the user's file: holding the socket is already
  holding the user's account, and these settings widen nothing a sandbox may do. The one
  exception is `host_agents` (section 14.1), which a `GET` answers with `host_agents_status`:
  whether this computer can run such an agent, what stops it, and the warning. It lets a sandbox
  leave the machine altogether, so an interface shows the warning and asks before it sends
  `true`, and the daemon still asks again at every start.
- A request to create or start a sandbox whose agent runs on this computer is answered with HTTP
  403 and the code `host_agents_off` while the setting is off, and with HTTP 409 and the code
  `host_confirmation_required` until it carries the user's confirmation:

  ```json
  {"error": {"code": "host_confirmation_required",
             "message": "an agent on this computer runs without a sandbox; the user has to confirm it, every time it starts",
             "host": {"folder": "/Users/me/project", "warning": "The agent will run on this computer, not in a sandbox. ...",
                      "token": "9c1f...", "sandbox": "3f2a9c0d1e7b"}}}
  ```

  `folder` is empty for a new, empty folder the daemon is to make, and `sandbox` is absent for a
  new sandbox. The caller shows the warning and the folder to the user and repeats the request
  with `confirm_host` set to `token` (`POST /v1/sandboxes`, or the body of
  `POST /v1/sandboxes/{id}/start`). The token is not a secret: like an acceptance hash, it shows
  that the request was made after that warning was shown for that folder.

- A sandbox object carries `last_used`: the time of its latest message, tool call or turn, or of
  its creation while there was none. Starting, stopping and renaming a sandbox, changing its seal
  and reviewing its changes are not use. The supervisor keeps it in `state.json`; for a record
  without it the daemon reads it from the event log.
- A sandbox object carries `project` (section 2). `GET /v1/sandboxes?project=<path>` lists one
  project's sandboxes, most recently active first (by the time of the latest event in each log).
  The daemon resolves the path the same way, so any spelling of a folder finds its project.
- `GET /v1/providers` lists the providers with the state of each local one's model server.
  `POST /v1/providers` adds one, `DELETE /v1/providers/{name}` removes one (HTTP 409 and
  `provider_running` while the daemon runs its model server), and
  `POST /v1/providers/{name}/start` and `/stop` start and stop that server. Starting does not
  wait for the model to load: the state says when it is `ready`. `GET /v1/providers/{name}`
  answers one provider, `GET /v1/providers/{name}/log` the output of its model server, and
  `POST /v1/providers/{name}/download` and `/download/cancel` start and stop the download of its
  model files.
- A provider can name a command that the daemon runs on the host, so adding one is for the
  command line only. The web app marks every request it passes on with the header
  `X-Groundstop-Via`, and the daemon MUST refuse a `POST /v1/providers` that carries it (HTTP
  403, `command_line_only`).
- `GET /v1/models` lists the model recipes, each with its provider, and the runtimes;
  `GET /v1/models/{id}` answers one; `POST /v1/models/{id}/pull` starts or resumes the download
  of its files and runtime; `DELETE /v1/models/{id}` removes a recipe of the user's, and with
  `?files=true` its files. `GET /v1/runtimes` lists the runtimes ([MODELS.md](MODELS.md)). A
  start that does not fit in memory is answered with HTTP 409 and the code `not_enough_memory`.
- `GET /v1/overview` answers the host, the daemon, the sandboxes' counts, the providers and the
  latest events in one answer. `GET /v1/doctor` answers the checks of `groundstop doctor` and
  what earlier runs left behind, and `DELETE /v1/leftovers/{id}` removes one of those.
  `GET /v1/onboarding` answers where the computer stands before its first sandbox, as the steps
  of `groundstop setup`, each with its state and the command that does it, and which model
  suits the computer's memory and free disk. Like the doctor, it changes nothing.
  `POST /v1/host/choose-folder` shows the system's folder dialog on this computer.
- `POST /v1/web/signin` starts the web app if it is not running, and returns a sign-in
  address carrying a fresh code (section 13.1). As for every route, holding the socket is the
  authentication. Its body may name the `sandbox` the web app opens at.
- `POST /v1/web/redeem` spends a sign-in code. The web app calls it when a browser
  arrives with one. A code that is unknown, expired or already used is answered with HTTP 403
  and the code `signin_refused`, and the answer does not say which of the three it was.
- `GET /v1/sandboxes/{id}/requests?outcome=&host=&before=<seq>&limit=` returns one page of the
  network record, newest first, with the sandbox's counts, the per-host counts, the `seq` to pass
  as `before` for the next page, and whether the page reaches the oldest record kept.
- A sandbox object carries the network mode and the counts of section 7.3, never the records
  themselves, so that pushing a sandbox's state to an interface stays small however busy it is.

### 13.1 The web app

The web app is a page in the user's browser, so it is reached over loopback TCP. Any program on the
computer, and any web page in the browser, can try that address. Holding a web app session is equal
to running code as the user, since it can start a sandbox on any folder with an open network. The
first answer tried was a long-lived token in a file. Users could not find it, and once pasted it
stayed in browser storage long after the reason it was issued. Signing in is therefore one
command, and what it grants ends with the web app.

- The web app is `groundstop web serve`. The daemon starts it on request, in a session of its own. It
  listens on 127.0.0.1, at a port from host configuration. It stops by itself when no page has
  been connected for 30 minutes (configurable). `groundstop web stop` stops it at once.
  Whether the web app is running is decided by its lock (`web.lock`), as for a supervisor.
- Host configuration for the web app is the `[web]` table of `config.toml`: `port` (default
  4781; 0 takes any free port each time the web app starts), `idle_timeout` (default `"30m"`)
  and `session_lifetime` (default `"12h"`). A key the web app does not know there is an error.
- `groundstop web start [sandbox]` signs the browser in and opens the web app. It opens at sandbox `id` if
  given, else at the sandbox `groundstop` alone would pick (section 12.1), else at the overview.
  1. The command line asks the daemon over the socket for a sign-in address
     (`POST /v1/web/signin`). The address carries a code: 32 bytes from the operating system's
     cryptographic generator, single use, valid for 60 seconds.
  2. It hands the address to the system's opener (`open` on macOS, `xdg-open` on Linux).
     `--print` prints the address instead, for a browser the user picks.
  3. The web app redeems the code with the daemon. It answers with a session cookie and a
     redirect to the web app, so the code does not stay in the address bar. The cookie is
     `HttpOnly`, so no script in the page can read it, and `SameSite=Strict`, so no other site
     can send it. It has no expiry date, so the browser drops it when it closes.
- A session ends when the web app stops, the browser drops the cookie, or the user signs out
  (on the Settings page, or from the command palette), and at the latest after 12 hours
  (configurable). The web app keeps sessions in its
  memory only. Nothing the page keeps in browser storage grants access.
- A code that is unknown, expired or already used is refused, and the page says to run
  `groundstop web start` again. The address stays in the browser's history; by then its code grants
  nothing.
- Every request, the sign-in included, must carry a `Host` of `127.0.0.1:<port>` or
  `localhost:<port>`, so that a renamed address (DNS rebinding) reaches nothing. Every request
  except the sign-in must also carry a session cookie, and one that changes anything must carry
  an `Origin` that matches. Every page is served with a content security policy.
- A cookie is not kept apart by port, so a page served from another loopback port counts as the
  same site and its requests would carry the cookie. The web app therefore refuses any request
  whose `Origin` is not its own, and any request a browser marks (`Sec-Fetch-Site`) as coming
  from a page of another origin. The cookie's name carries the port, so the web apps of two state
  directories do not replace each other's session.
- A signed-in page reaches the API under `/api`, passed on to the daemon unchanged, except
  `web/signin` and `web/redeem`: a page cannot make or spend sign-in codes.
- The web app reaches the daemon over the socket like any other client and has no rights of its
  own beyond that.

## 14. Drivers and images

A driver creates, starts, stops and destroys a virtual machine, attaches its disk, and connects
its one network interface to the gateway. A driver MUST guarantee:

- no host folder is visible in the guest except a mount the sandbox file asked for and the user
  accepted;
- no channel from guest to host exists other than the network interface, the disk and the
  supervisor's control channel (in particular no socket forwarding such as libkrun's TSI);
- the resource ceilings in the sandbox file hold;
- the machine dies with its supervisor.

Version 1 targets two drivers: macOS on Apple silicon and Linux with KVM. A driver is conformant
when the test suites in section 16 pass on it.

The first driver is `gondolin`: a libkrun machine run by Gondolin's native host engine,
`gondolind`, which the supervisor starts and drives over that engine's controller protocol
(frames of CBOR on its standard input and output). `gondolind` is the machine's network stack
and file server; every request of the guest is put to the supervisor as a hook call, where the
gateway decides it (section 7) and records it (section 7.3). The machine dies with its
supervisor because `gondolind` exits when its input closes.

- The engine, the guest's kernel and initrd, the base disk and the agent are found in the data
  directory (section 3.3). The `[gondolin]` table of `config.toml` names any of them that is
  somewhere else, each by absolute path: `gondolind`, `krun_runner`, `kernel`, `initrd`,
  `base_disk` and `agent_dir`. It may also name `pi_models`, a list of models in pi's own format
  that is asked before Groundstop's own catalog.
- Groundstop's extensions of the `pi` agent (section 9) are part of the binary. The driver shows
  them to the guest read-only at `/usr/local/lib/groundstop`, and pi loads those and no others.
- What the agent is told about its model (the context window, the longest reply, whether it reads
  images, how much it may think and how it asks to think) comes from a catalog in the binary.
  At start the driver also asks the model server what it serves: the context it was started with,
  and the request field that carries a thinking budget. The smaller of the two context windows is
  used. A model the catalog does not list gets a small context, text only and no thinking.

Choosing the driver:

- The driver belongs to the daemon and is chosen when it starts: `groundstop daemon --driver
  <name>`. A request, a sandbox file and a guest cannot choose it. A request MAY name the
  driver it requires, and is refused with `driver_unavailable` if the daemon uses another. The
  one exception is `host` (section 14.1): a request from the user's side may ask for it, for
  one sandbox, under the conditions of that section. A sandbox file and a guest still cannot.
- Without `--driver`, the daemon uses the virtual machine driver for its platform. A build
  that has none still serves the API, and refuses to start sandboxes with `driver_unavailable`
  and a message that says why.
- A driver whose parts are not installed yet is treated the same way: the daemon starts and
  serves the API, refuses to create or start sandboxes with `driver_unavailable` and a message
  that names what is missing, and reports it among the warnings of `GET /version`. It looks
  again at each such request, so parts installed while it runs are used without a restart.
- Every driver declares its isolation: `vm` or `none`. A driver with isolation `none` (the
  stand-in used to test Groundstop itself) MUST be named explicitly and is never a default. The
  daemon warns when it starts with one, and every sandbox it starts carries a warning.
- `GET /version` and every sandbox object report `driver` and `isolation`, so an interface can
  never show a sandbox as isolated when it is not.
- A sandbox keeps the driver it was created with. It is recorded in `sandbox.json`.

Images are OCI images. The daemon unpacks one into a disk in the data directory (section 3.3)
and each sandbox gets a copy-on-write clone. Images are referenced by digest. The small program
that runs first in the guest and speaks the control channel is supplied by Groundstop at boot and
is not taken from the image. An image is untrusted code like everything else in the guest.

OCI images are not built yet (section 18). This version has one image, `images/base.img`, which
`groundstop image build` makes inside a machine, and `groundstop image agent` installs the agent
into `agent/` the same way.

### 14.1 Agents on this computer

Groundstop exists to keep an agent in a machine. Some work cannot be done there: it needs the
Mac's own programs (Xcode and its simulators, Homebrew's tools, a GPU browser, a licensed
application), or it is the user's choice to work the way other coding agents do. So a sandbox
MAY run its agent on this computer itself, with the `host` driver. Such a sandbox is not
isolated, and everything here exists to keep that from happening by accident or by anyone but
the user.

- It is off until the user turns it on: `[host_agents] allowed = true` in `config.toml`, set by
  the user in an interface or with `groundstop settings host-agents on`, after reading the
  warning below. While it is off, interfaces do not offer it and the daemon refuses it
  (`host_agents_off`).
- Only a request from the user's side asks for it (`"driver": "host"` in `POST /v1/sandboxes`,
  `run --host`). A sandbox file cannot: the driver is not one of its fields, and nothing in it
  is read as that request.
- Every start asks, the first and every later one: the daemon answers `host_confirmation_required`
  with the warning and the folder (section 13), and starts the agent only for a request that
  carries the token of that answer. Nothing of a confirmation is kept, by the daemon or by an
  interface.
- The warning says what the user gives up: the agent runs with the user's rights, can read and
  change any of their files, use their accounts and keys and reach any address; it works in the
  folder itself, so its changes land at once with no review; and Groundstop neither limits nor
  records what it does. Every interface shows the same text, which `GET /version` and
  `GET /v1/host/settings` carry.
- Its `isolation` is `none`, its network mode is `unrestricted`, and every interface marks it
  wherever the sandbox appears.
- The agent works in the workspace's source folder itself. There is no copy, no baseline and no
  change set (section 6), and no network policy, gateway or network record (section 7): a
  request with `network`, a sandbox file with `workspace.mode = "mount"` and a change of network
  for such a sandbox are refused. The model is called directly at its server's address. The
  event log, the agent's conversation and what it is told (section 9.1) are kept as for any
  sandbox.
- One such agent at a time works in a folder; a second is refused with `sandbox_running`.
- The agent's process tree ends with its supervisor. Its environment is the user's login shell's,
  without the variables whose names look like secrets (keys, tokens, passwords, cookies,
  sessions) and without the user's own settings of the agent, whose configuration is the
  sandbox's own. This keeps secrets out of the agent's way; it does not keep them from an agent
  that looks for them, which can read any file the user can.
- The approval prompts of the agent's extension (section 9) ask, in this place, before commands
  that reach beyond the folder (`sudo`, installs for the whole computer, the user's git
  history, system settings, other processes, the clipboard, screenshots) and before a file is
  written outside the folder. As everywhere, an approval prompt is a courtesy of the agent, not
  a control.

The threat model's invariants do not hold for such a sandbox ([THREAT-MODEL.md](THREAT-MODEL.md),
section 7). The `host` driver needs the agent in the data directory (section 3.3) and Node.js
22.19 or later on the user's `PATH`; the daemon looks for both when the setting is on and says
what is missing.

## 15. Versions

- The sandbox file carries an integer `spec`. A new integer means an incompatible change.
- The API is `/v1`. Within a version, fields and routes are only added.
- The command line and its `--json` output follow semantic versioning with the release.
- Experimental fields start with `x-` and may change or disappear in any release. They are the
  only unknown keys a sandbox file may carry (section 4.2).
- Something deprecated keeps working for at least two minor releases and warns when used.

## 16. Conformance

An implementation conforms when these pass on every driver it ships:

- the boundary suite: the probes of the 2026-11-22 red-team pass
  ([research/red-team-2026-11-22.md](research/red-team-2026-11-22.md)), with the canary listener
  silent;
- the workspace suite: the file probes of the same pass (git and tool configuration written back,
  a hostile archive, chained symlinks) and the checks that protected paths, files the guest never
  listed and oversized streams never reach the project folder, restated against change sets;
- the gateway suite: the gateway regression probes of the same pass, extended to the schema rules
  of section 8;
- the channel suite: malformed, oversized and endless guest output never stops a supervisor;
- the record suite: every probe of the boundary suite appears in the network record with its
  final outcome, the counts match the records, and paging returns each record once.

In this repository the parts of these suites that need no virtual machine are Go tests that run
on every change (`go test ./...`, and continuous integration): the gateway's decisions in
`internal/gateway`, change sets against a hostile guest tree in `internal/workspace`, the bounded
guest reader in `internal/guest`, and the same paths end to end through real daemon and
supervisor processes in `cmd/groundstop`.

The parts that need a real machine run against the `gondolin` driver with the `vm` build tag
(`make test-vm`, or `go test -tags vm ./internal/driver/gondolin/`). They need the data directory
of section 3.3 to be set up, two of them need the internet, and they do not run in continuous
integration:

| Suite | Tests in `internal/driver/gondolin` | What they show |
|---|---|---|
| Boundary | `TestBoundarySealed`, `TestBoundaryOpen`, `TestBoundaryModelCalls`, `TestBoundaryGated`, `TestGuestReach` | About 260 probes from inside a real guest across the three modes. A listener on every address of the host stays silent, the model server receives only the two model calls with bodies the gateway wrote, nothing that leads inside is recorded as allowed, and the guest sees no host folder, no host environment and no private key. |
| Workspace | `TestCollectFromGuest`, `TestCollectHostileArchive`, `TestCollectHardLinks`, `TestCollectCaseOnlyNames`, with the tests of `internal/workspace` | An agent's work comes back as a change set. A hostile guest's workspace and archive never write outside the project, never touch `.git`, and never apply a held path that was not released. |
| Gateway | `TestBoundaryGated` and `TestBoundaryModelCalls`, with the tests of `internal/gateway` | A rule applies port, method, normalised path and upgrade as one; registries are download-only; media in a model call is inline. |
| Limits | `TestModelBodyLimit`, `TestModelCallOutlivesKeepalive` | A model call of up to 96 MiB arrives whole, a larger one is refused and never reaches the model server, and a model call that hears nothing for 110 seconds is not cut. |

The record suite is not written: requests that the engine answers itself before it asks the
gateway (a WebSocket upgrade where none is allowed, a malformed request) do not reach the network
record yet (section 18).

## 17. Open questions

1. Decided in draft 0.5: no shorter name for the command. `groundstop` alone carries on with
   the work in the current folder (section 12.1), which removes most of the typing, and the
   obvious short name, `gs`, is Ghostscript's.
2. Which virtual machine backend the macOS driver uses from Go: Apple's Virtualization
   framework through Go bindings, or libkrun through cgo. The `gondolin` driver (section 14) uses
   libkrun inside Gondolin's engine, a process of its own, so Groundstop itself needs no cgo.
3. Whether `workspace.apply` should default to `manual`. It is safer and it changes the feel:
   files no longer appear in the folder while the agent works.
4. Whether the gateway is part of the supervisor or its own process with fewer rights.
5. How an agent's commits could be offered to the user (as a patch series) without importing
   repository internals.
6. Plain TCP rules, and whether SSH to git hosts is common enough to belong in version 1.
7. Windows.
8. What happens when running sandboxes outnumber the local model server's slots: queue the
   extra calls, refuse to start the sandbox, or let two share a slot and re-read the whole prompt
   on every swap (66 s at 52k tokens, measured 2026-12-04). The server's shared host prompt cache
   must stay off whenever it has more than one slot; with it on, a sandbox reused another's
   evicted conversation (THREAT-MODEL B3). Calls the host makes itself, naming first
   (section 8.1), need a slot too, and must never take one that holds a sandbox's conversation;
   naming waits for two empty slots and otherwise keeps the `default` name.
9. Whether an adapter may edit the harness's own system prompt, or only add to it. pi's prompt
   points at pi's own documentation, and in 2 of 6 eval runs the agent searched those files when
   asked about the user's docs folder.
10. The service's launchd label and systemd unit name (section 3.2). The project lives at
    `github.com/outback-yak/groundstop` (decided 2026-12-05), so `io.github.outback-yak.groundstop`
    would do unless the project takes a domain of its own.
11. Whether the web app should also run as a service, at a fixed address the user can
    bookmark, instead of starting on demand and stopping when idle (section 13.1). A bookmark
    would still need `groundstop web start` once per session.

## 18. What this implementation does not do yet

The code in this repository differs from this specification in these places. Each row is either
not built yet or built differently, and says which.

| Area | This specification | This implementation |
|---|---|---|
| Drivers and platforms | macOS and Linux drivers behind one interface; without `--driver` the daemon uses its platform's (section 14). | One virtual machine driver, `gondolin`, on macOS on Apple silicon, where it is the default. No Linux driver. |
| The engine | | `gondolind` is not in a Gondolin release yet. A Groundstop release ships it, built from a pinned commit of Gondolin's source, and `groundstop start` copies it. From a checkout, `groundstop start` (or `make runtime`) builds it from that commit, which needs git and Rust's `cargo`. |
| Images | OCI images by digest; `groundstop image pull\|ls\|rm` (sections 12 and 14). | Not built. One base disk, `images/base.img` in the data directory, built in a machine by `groundstop image build` (Alpine with git, ripgrep, Chromium on software GL and playwright-core; the previous disk is kept as `base.previous.img`). `groundstop image agent` installs pi into `agent/`, in a machine that can reach only the npm registry. `groundstop image ls` lists what there is. `image.ref` is checked for a digest and otherwise not used: every sandbox clones the base disk. |
| Resources | `resources.disk` is the ceiling of the sandbox disk (section 4). | CPUs and memory are passed to the machine. The disk is the size of the base disk's clone; `resources.disk` is not applied. |
| Adapters | `pi`, `acp`, `command` (section 9). | `pi` only. The other two are accepted in a sandbox file and not built. |
| Approvals | An agent courtesy only, with no setting in the contract (section 9). | pi's approval prompts (from `gate.ts`) are answered by the host according to a per-sandbox setting, `approval_mode`: `auto` (the default) answers yes at once, `ask` waits for the user. It is still not a control. |
| The model's name | `model.groundstop.internal` (section 7). | The guest calls the model `model.gateway`. |
| Model calls | An allow-list schema per provider kind: unknown fields removed, `model` replaced, secrets added, provider-state fields removed from replies (section 8). | Only the two calls are let through; media links are refused; the body is read within 96 MiB, re-serialised, and sent whole, with its length, without the guest's `Authorization`, `Cookie` and slot fields, by a relay of the supervisor on the host's loopback. Unknown fields are passed on and `model` is not replaced (the guest's pi is configured to ask for the provider's model); the reply is passed back unchanged. The only per-sandbox limits are 32 calls at a time and 192 MiB of request bodies held at a time; there are none on tokens. |
| Naming | A sandbox without a name is named from its task by the model it uses, and the user can rename it (section 8.1). | Built: every source, renaming, the `[naming]` table and its setting in the web app. The daemon picks a slot only for its own naming call; the gateway still assigns none to the agents' calls. |
| Remote providers | Secrets added on the host; a remote provider widens access (section 8). | Remote providers can be listed and need acceptance, but a sandbox cannot use one: there is no handling of secrets yet. |
| Model recipes | Providers are written in `config.toml`, by hand or by `groundstop provider add` (section 8). | Built as well, and not specified here beyond the commands and routes of sections 12 and 13: model recipes and runtimes ([MODELS.md](MODELS.md)). Each recipe is a provider with a port of its own, its files are downloaded and verified by checksum, and a model server that does not fit in 85% of the computer's memory beside those that run is not started. |
| Network record | Dropped non-HTTP traffic recorded; exact per-host counts for the sandbox's life (section 7.3). | Allowed and denied HTTP requests are recorded; traffic the engine drops (raw TCP, UDP, DNS) is not, and neither is a request the engine answers itself before it asks the gateway (a WebSocket upgrade where none is allowed, a malformed request). Totals are kept in `state.json`; per-host counts are read from the event log, so they reach back only as far as the log does. |
| Outcomes of the record | The record is filtered by outcome, `allowed`, `denied` or `dropped` (sections 7.3 and 13), and `groundstop sandbox requests` takes `--dropped` (section 12). | The outcomes are `allow` and `deny`, in `net.decision` events and in `GET requests?outcome=`. There is no `dropped` outcome and no `--dropped`, since dropped traffic is not recorded. |
| Network rules | | A rule's limits (ports, methods, paths, WebSocket) come from the sandbox file only: a host added to a running sandbox gets the defaults. |
| Private addresses | An exception for a service on the local network can be configured on the host (section 7). | Not built. The host computer and private networks are out of reach in every mode, and `config.toml` has no setting that changes it. |
| Change sets | Symlinks come back when their target stays inside (section 6.2); a release carries the hash of the content shown (section 6.4); `apply --branch` (section 6.3); collection on a timer while the agent works (section 6.2). | Collected when a turn ends, on request and when the sandbox stops. Symbolic links are not taken out of the guest, and are not recorded as dropped; a second name of a file (a hard link) comes back as a copy. A release names paths, without a hash. No `--branch`. |
| Protected paths | Host configuration can add names to the held class (section 6.4). | Not built: `config.toml` has no setting for it. The held names are the built-in list and the repository's `core.hooksPath`. |
| Mount mode | Section 6.6. | The `gondolin` driver does not offer it, so a sandbox file that asks for it is refused. |
| Least privilege | The process that runs the machine has the least privilege the platform offers (section 3). | `gondolind` runs with the user's rights. |
| Command line | `groundstop` with no arguments carries on with the folder's sandbox (section 12.1). | Prints the usage. |
| The doctor | `groundstop doctor` checks virtualisation, the driver, providers and disk space (section 12). | There is no check of virtualisation as such. The doctor checks the state directory, the configuration, the driver and its parts (the engine, the agent, the base disk), the model server and each provider, disk space, the login service and the binary. |
| Links in agent text | A link in an agent's text is not opened without showing its full destination (section 9). | Built more strictly in the web app: agent text never becomes a link, and links and addresses in it stay plain text. |
| Limits | Each limit has a setting in host configuration (section 11). | The limits are built in; `config.toml` has no table for them yet. |
| The service | launchd on macOS, systemd on Linux (section 3.2). | Both are written; the systemd unit is tested as a file but has not been run on a Linux machine. |
| Agents on this computer | Section 14.1. | Built for Unix systems and run on macOS only. The agent runs as the user's own process with no operating-system fence (no Seatbelt profile); one may become a later, stricter option. The checker uses the user's Chrome and needs `playwright-core`, which the agent asks before installing. The web app and the Mac app offer it; the event log records that such a sandbox was created and started, not what its agent did outside its tool calls. |
