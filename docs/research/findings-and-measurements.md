# Findings and measurements, 2026-11-20 to 2026-12-07

Dates: 2026-11-20 to 2026-12-07. Sections without a date are from 2026-11-20; the others carry
their own. Measured on Groundstop's first
implementation: a host daemon written in Node.js on Gondolin 0.14.0's JavaScript host engine with
libkrun, which held every sandbox in one process and served the page over loopback with a token.
The Go code in this repository replaced it; the specification's table of what this implementation
does differently (SPEC section 18) is about the Go code. The names of that implementation's files
were removed from this record: "the sandbox library" was its VM, mount and gateway code, "the
model-server manager" started and adopted the local model server, and "the launch script" is the
script on the test machine that starts llama-server (and, for a time, mlx-serve and Splash) for a
named model target. The extensions it mentions (`gate.ts`, `environment.ts`, `kit.ts`) are the
ancestors of those in `internal/piext`. The red-team pass of 2026-11-22 is recorded on its own, in
[red-team-2026-11-22.md](red-team-2026-11-22.md).

## Conditions

Run on 2026-11-20, M2 Max 96 GB, macOS 26.7.2, High Power mode. Gondolin 0.14.0 (libkrun backend),
pi 1.5.2 inside the guest, Qwen3.6-35B-A3B on the host `llama-server` at 127.0.0.1:8080, thinking off.

## What was proven

The whole pi process runs inside a microVM, driven from the host over `pi --mode rpc`, and the
only thing the VM can reach is two model endpoints on the host.

- pi wrote and ran a file in the sandbox; the file appeared in the host workspace folder.
- A gated command (`curl`) put the agent into `waiting_permission`. It stayed there for 60 s, resumed
  when the supervisor approved, and the request to example.com was then denied and logged.
- In an earlier buggy run the approval was never answered. pi was still waiting about 6.5 minutes
  later when I killed it, so a held approval does not time out by itself in that window.
- Sandbox states were derived from pi's own events with no terminal scraping: `starting`, `working`
  (with the current tool), `waiting_permission`, `idle`, `exited`.

## Numbers

| Measure | Result |
|---|---|
| VM boot (`vm.start()`, 5 warm runs) | 451–506 ms |
| VM close | 2–4 ms |
| pi ready inside the VM (first RPC answer) | 547–644 ms |
| Idle VM, host memory (2 GB / 4 CPU configured) | 146–187 MB RSS, 52–74 MB footprint |
| VM with pi loaded and idle | 331–344 MB RSS, about 110 MB footprint |
| VM after an agent run | 396–406 MB RSS, about 127 MB footprint |
| Six sandboxes with pi, started together | all ready in 1.6 s, 333 MB RSS each, 2.0 GB total |
| Supervisor process with six sandboxes | 131 MB RSS |
| Installing pi inside a VM limited to the npm registry | 26.7 s, 251 requests, all to registry.npmjs.org |
| Small coding task (write + run a file) end to end | 2.6–3.8 s |

Next to a 35B model the sandbox overhead is small: under a second to start and a third of a
gigabyte per agent.

### File I/O through the workspace mount (milliseconds)

| Operation | Host APFS | Guest, workspace mount | Guest, tmpfs |
|---|---|---|---|
| Write 256 MB | 149 | 1594 | 37 |
| Read 256 MB | 24 | 1779 | 13 |
| Create 3000 small files | 225 | 2578 | 34 |
| List and stat 3000 files | 10 | 647 | 3 |
| Read 3000 files | 75 | 1896 | 7 |
| `rm -rf` the lot | 220 | failed | 13 |

Walking the 15,530 files of the read-only pi mount took 4.1 s in the guest (no faster on a second
pass) against 138 ms on the host.

### Reaching the host model server

| Design | Time to first token | Total | Streams? | Inspectable? |
|---|---|---|---|---|
| Host direct, no VM | 78 ms | 1020 ms | yes | n/a |
| A: hook answers with its own `Response` | 1074 ms | 1074 ms | no | yes |
| B: hook rewrites the request, Gondolin sends it | 84 ms | 1038 ms | yes | request only |
| C: raw mapped TCP tunnel | 79 ms | 1054 ms | yes | no |

`GET /v1/models` from the guest averaged about 2.8 ms per call through every design. The first build
used design B.

### Escape probes from inside a model-only sandbox

| Attempt | Result |
|---|---|
| `GET /v1/models` through the gateway | 200 |
| `/health`, `/slots`, web UI, `/v1/../health` on the model server | 403, logged |
| Public site over HTTPS or by IP, cloud metadata address, VM gateway IP | 403, logged |
| Raw TCP to 1.1.1.1:443 or to the host model port | connection reset |
| DNS lookup | synthetic answer, nothing forwarded |
| Write to the pi/extension mount or the root filesystem | read-only file system |
| Host environment variables, host home directory | not present |

## Surprises

1. **The Gondolin on npm is older than its online docs.** 0.14.0 defaults to QEMU, which is not
   installed here; libkrun has to be selected with `sandbox: { vmm: "krun" }`. The default
   copy-on-write root disk needs `qemu-img`, so the first build used a read-only root. That means no
   `apk add` inside the sandbox, and mounts must sit on paths that already exist (`/opt`) or under
   `/tmp`, which is why the workspace is at `/tmp/workspace`.
2. **A hook that answers the guest bypasses the allowlist.** My first benchmark gateway forgot a
   hostname check and happily served `https://example.com` from the model server's web UI, even
   with `allowedHosts` set. In 0.14.0 `onRequest` runs first and a returned `Response` skips every
   later check. The policy has to live in the hooks; the sandbox library then made `isRequestAllowed` the one
   decision point.
3. **Response hooks kill streaming.** Returning a `Response` from `onRequest`, or registering any
   `onResponse` hook, makes the guest receive the whole model reply in one block at the end. pi
   saw 230 text deltas within 5 ms after a 2.1 s wait. Without `onResponse` the first delta arrived
   at 135 ms. The cost is that the gateway no longer sees response status or token counts.
4. **The workspace mount is slow and `rm -rf` is broken on it.** Deleting a 3000-file directory
   failed with "Directory not empty" and needed 8 passes. Large reads and writes run at roughly
   150 MB/s, and metadata-heavy work is 10–60 times slower than the host.
5. **The default image has no git, ripgrep, make or compiler.** It has node, npm, python3, uv,
   curl and bash, with 89 MB free on the root disk. A coding agent needs a custom image.
6. **Blocked non-HTTP traffic is invisible to the hooks.** Raw TCP and DNS attempts were stopped
   but do not appear in the egress log, so the page cannot yet claim to show every attempt.

## Not tested

- Copy-on-write root disk, custom images, and anything needing `qemu-img` or a container runtime.
- A real repository workload (git status, test suites, dependency installs) in the workspace.
- Long sessions, context compaction, and several agents generating at once (the model server has
  one slot).
- Cloud providers with host-held keys, and TLS interception of allowed public hosts.
- Gondolin's own security: the probes show the policy works as configured, not that the VM
  boundary is sound.
- Other runtimes (microsandbox, Docker `sbx`, Apple `container`) for comparison.

## Verdict against the stop criteria

Overhead is not a reason to stop: boot, memory and gateway latency are all small next to the
model. The core loop works with about 250 lines of supervisor code. The weak point is the workspace
mount, and it decides the next step.

## The first daemon and page (added the same day)

A first working version of the product: a local daemon, a one-table page and a JSON
command-line client, all on top of the sandbox library.

What it does, each checked against real agents on Qwen3.6:

- **Start a sandbox** from the page or the CLI with a task, an optional folder to share, and a
  network mode. With no folder it gets a scratch folder.
- **One row per agent**: state (starting, working, needs approval, needs input, finished, failed,
  stopped), what it is doing, network mode, model calls / web requests / denied attempts, context
  use, tokens and VM memory. Rows that need you sort to the top and the tab title counts them.
- **Approve or deny** a gated command from the page or the CLI. A script approved two commands in
  a row through the CLI, so another agent can operate the daemon.
- **Switch the network live** between model only, allowlist and open. The same `curl` was denied
  under model only and returned 200 after switching to open, with both attempts in the log.
  Allowlist mode let example.com through and denied wikipedia.org.
- **Detail view**: latest agent text (streamed), tool calls with timings, non-model network
  attempts, follow-up messages, interrupt, stop and remove.
- **Access control**: every API call needs a bearer token kept in a file; the daemon
  listens on 127.0.0.1 only and refuses other Host or Origin headers. Sandboxes cannot reach it.
- Every state change, tool call, approval and network decision is appended to
  one shared `events.jsonl`.

Known limits of this version:

- Agents live in the daemon's memory: restarting the daemon stops them and clears the table.
- The approval gate is a short pattern list (`rm`, `curl`, `wget`, `ssh`, installs, `git push`);
  everything else runs without asking.
- A denied request returns a plain 403, and the agent blamed the website rather than the sandbox.
  The response should say it was blocked by policy.
- Tool-call timings include time spent waiting for approval.
- The slow workspace mount and the missing git were fixed on 2026-11-22; see the next section.

## The workspace fix (2026-11-22)

The slow shared mount is no longer the default. Each sandbox now gets its own writable disk, the
project is copied onto it at start, and the agent's changes are copied back to the Mac folder.

- **Per-sandbox disk without qemu-img.** The base image is a raw ext4 file, so `cp -c` makes an
  APFS copy-on-write clone in 9 ms; a sparse `truncate` grows it to 8 GB and `resize2fs /dev/vda`
  fills it. The base-disk build makes `base.img` once (282 MB on disk) with git and ripgrep
  installed from a VM that could reach only the Alpine package server.
- **Copy in** is one tar stream over the exec channel; **sync back** sends only changed files,
  found by comparing a file listing against the one from the previous sync.
- **When it syncs:** when the agent settles, every 20 s while it works, on "Sync now", and before
  the sandbox stops.
- The read-only root is gone, so the workspace is at `/workspace` and `apk add` works when the
  network mode allows the package server.

| Operation | Shared mount (before) | Sandbox disk (now) | Host APFS |
|---|---|---|---|
| Copy 15,530 files (150 MB) in | 12.1 s | 1.0 s | n/a |
| Copy the same tree back out | n/a | 2.0 s | n/a |
| Write 256 MB | 1594 ms | 324 ms | 149 ms |
| Read 256 MB | 1779 ms | 20 ms | 24 ms |
| Create 3000 small files | 2578 ms | 136 ms | 225 ms |
| List and stat 3000 files | 647 ms | 4 ms | 10 ms |
| Read 3000 files | 1896 ms | 6 ms | 75 ms |
| `rm -rf` the lot | failed | 18 ms | 220 ms |
| Walk 15,530 files | 4141 ms | 30 ms | 138 ms |
| `git status` on 15,530 committed files | not possible (no git) | 26 ms | n/a |

Checked end to end through the page: on a clone of this repo the agent ran git and ripgrep,
edited `README.md` and added a file in 7 s; the host repo then showed exactly `M README.md` and
`?? notes/`. Stopping an agent in the middle of a task still brought its files back.

**Everything coming back from the guest is treated as hostile** (the workspace code). Paths are
validated, the archive is unpacked into a staging folder, and only regular files, folders and
symlinks that stay inside the workspace are applied. Files a sync overwrites or deletes on the Mac
are kept in a backups folder of the sandbox. The sync test passes 23 checks, including:

- a symlink to `/etc/passwd` and one climbing out with `../..` are refused and reported;
- a symlink planted on the Mac side does not redirect a write;
- a guest that replaces `tar` and sends an archive with `../` paths, an absolute path, and a
  symlink followed by a write through it gets nothing outside the project folder.

Limits of the copy mode:

- It is one-way after the first copy. Edits you make on the Mac while the agent runs are not sent
  to the sandbox, and if the agent changes the same file its version wins (yours goes to backups).
- `.git` is copied both ways, so running git on the Mac while an agent uses git in the sandbox can
  conflict.
- The disk is 8 GB; a larger folder is refused with a message asking for excludes or mount mode.
- The stream pacing reads a private counter of Gondolin 0.14.0 (it has no stdin backpressure and
  fails once 8 MiB is queued). It will need revisiting on the next Gondolin release.
- Changes made after the last sync are lost if the daemon is killed without a clean stop.
- The old live mount is still available as "Live share"; it is as slow as before and `rm -rf`
  of a large folder still fails there.
- The approval gate runs inside the guest, where the agent is root on a writable disk. Treat it
  as a prompt for honest agents; the boundary that holds against a hostile one is the VM and the
  host-side network policy.

## Mission control and the model server (2026-11-22)

The page was rebuilt as a dark, dense control room (light theme on a toggle) and the daemon now
runs the model itself.

**Model server, from the page or the CLI** (the model-server manager, local targets via
the model launch script):

- Start and stop Qwen3.6, Qwen3.8 or Ornith; targets whose file is not downloaded are disabled.
  An optional context size is passed as `CTX`.
- States: stopped, starting, loading, ready, stopping, failed, and "port is taken" when another
  program holds 8080. The tile shows elapsed time and the server's latest log line while loading.
- The server is launched detached with its output in a log file, so it
  survives a daemon restart. On start-up the daemon adopts whatever llama-server is on the port,
  including one started by hand in a terminal.
- Checks before starting: model file present, port free, launcher present. Warnings, not errors:
  Low Power Mode, another llama-server holding memory, less free memory than the model needs.
- When a start fails the page shows the cause in plain words, what to do, and the error lines from
  the log. Recognised: out of GPU memory, port in use, missing or unloadable model file, unknown
  target, llama-server not installed, vision settings that do not fit.
- Stop sends SIGTERM, waits 10 s, then SIGKILL, and confirms the port is free. Stopping while
  agents are mid-task asks first.
- A task given while the model is down is queued and sent the moment the model is ready.
- The model-server test covers this with fake servers (13 checks): out of memory at load,
  missing file, unknown target, healthy start, double start, adoption after a daemon restart, a
  server that ignores SIGTERM, a crash after it was ready, and a foreign program on the port.
- Checked on the real server: stopped Qwen3.6 from the page, started it again (ready in 3.4 s
  with the file cache warm), and a task queued while it was down ran by itself.

**Usage tracking** (on by default; the switch is in Model server → Details, and off means
nothing is sampled or kept):

- Tokens and speed come from llama-server's own `/metrics` counters, sampled every 2 s, so they
  are the server's numbers and include anything else that calls it. Generation speed is the
  tokens generated over the time spent generating in that interval.
- Calls are counted at the gateway, per sandbox and in total.
- Each agent row shows its own last speed and time to first token, measured from pi's events.
- Tiles keep 15 minutes of history at 15 s per mark; hover a chart to read a mark.

**Live feed**: one line per event across all agents and the model server (tool calls, approvals,
blocked requests, syncs, model start and failures).

Remote endpoints are not implemented. The model server is one "local" provider behind the
gateway; a remote one would be a second kind of entry with a base URL and a key held on the host.

Limits: one model server at a time on port 8080; token totals reset when the server restarts;
usage history lives in memory and is lost when the daemon restarts.

## Thinking in the conversation (2026-11-23)

Agents used to run with pi's `--thinking off`, so no reasoning ever reached the page. Each agent now
has a thinking level (off, low, medium, high; medium by default) chosen in the composer, sent to
pi at start and changeable on a running agent with pi's `set_thinking_level`.

- **What you see.** While the model reasons, one line in the step timeline: "Thinking", the last
  finished line of thought, seconds and tokens so far. Unfolded, the reasoning streams in a short
  window that stays pinned to its end. When it ends the line becomes "Thought for 10s · 162 tokens"
  and unfolds to the whole text. The usage tab totals the time and tokens spent thinking.
- **pi closes blocks late.** With the OpenAI-compatible provider, `thinking_end` arrives only when
  the whole reply has streamed, so the daemon ends a thinking block when the first answer or
  tool-call delta arrives. Otherwise the timer keeps running through the answer.
- **Tokens are counted as stream chunks**, one per token from the model server. Usage does not
  split reasoning from the answer, so this is a count of what was streamed, not a billed figure.
  On one Inkling 2 Mini turn, 7 thinking chunks plus the answer came to about the 41 output
  tokens usage reported.
- Checked live with Inkling 2 Mini at medium and high. Not checked with the Qwen models.

## Inkling with vision (2026-11-23)

Inkling 2 Mini showed as text only because the launch script's `inkling` target starts mlx-serve with `--no-vision`,
and the daemon passes pi whatever the running server reports. The MLX pack does carry a vision
tower, so there is now a second target, `inklingv` ("Inkling 2 Mini Vision"), that starts the
same pack without that flag. Checked once: the server then lists `image` among its inputs, the
page shows "reads images", and an agent given two unnamed PNGs read their text word for word
and described the shapes and colours correctly. Memory in use was the same 18.1 GB. Speed with
the tower loaded was not measured.

## Open: GPU aborts on mlx-serve in long image runs (2026-11-23)

One agent run on Inkling 2 Mini Vision (five 12 MP photos, many crops, thinking high) failed again and again
with "The model call failed: generation failed". The model server log shows why:
`[METAL] Command buffer execution failed: Impacting Interactivity`, macOS cancelling the server's
GPU job. They began at 30k tokens of context and 14 images. Memory
was not short (27 GB peak, no swap) and context was at 11 to 21%.

- The request straight after an abort fails instantly with `prefill failed: MlxFailure`; the one
  after that works. A throwaway request absorbs it.
- `--prefill-chunk` is not the cure: 512 failed 161 s into a cold 50k prefill; 128 got through
  that prefill but aborted three calls later.
- Sending "continue" resumes the agent every time. The daemon should do that itself (retry a
  failed call, after one throwaway request) and should show the server's error line; neither is
  built. For this run a script outside the daemon did the nudging.
- It gets worse with depth. Past 50k tokens almost every call that added an image failed once and
  passed on the retry; at 66k retries started failing; at 70k, with about 2,950 new tokens to
  read, five attempts in a row failed and the run was stuck (15 aborts in all: 3 on the default chunk, 1 on 512, 11 on 128).
- The display is not the trigger: with the page off screen (WindowServer down from 44% to
  9% CPU) the same call failed again.
- What got the run moving: the same model on llama.cpp (the launch script's `inkling-gguf` target with vision on),
  started by hand while the agent waited. The agent survived the switch. It is much slower: the
  cold re-read was about 82k tokens in 18 minutes (around 95 tok/s, images included) and it
  generates at about 14 tok/s, but there were no aborts.

## Product pass: "Airlock" (2026-11-22)

The page was reorganised around the thing people actually do with an agent: talk to it and
watch it. "Airlock" was the working name; the page has since been renamed Groundstop, with the mark
now in `assets/`.

**Layout**

- **Left: agents.** One entry per agent with a status light and a one-line summary of what it is
  doing. Agents that need you sort to the top and are tinted. "New agent" and "Overview" sit above.
- **Centre: the selected agent's conversation.** Your messages, the agent's replies (streamed,
  with headings, lists, tables, code and quotes rendered), each tool call as a row that expands to
  its input and output, each approval with what you decided, and notes when the sandbox blocked a
  request or synced files. A message box is fixed at the bottom; Enter sends, Shift+Enter adds a
  line. Messages sent while the agent is busy are queued and labelled as such.
- **A pending approval sits directly above the message box** with Approve and Deny, so it cannot
  be missed, and also appears on the Overview where it can be answered without opening the agent.
- **Right: sandbox details.** Network mode and attempts, file sync, context and token use, and
  stop or remove. It can be hidden; on narrow windows it slides in.
- **Overview** is the home view: onboarding when there are no agents, then the telemetry tiles,
  the fleet table and the live feed.
- The model server is always one click away in the top bar.

**Details that were product problems before**

- Signing in: a proper screen instead of a browser prompt, showing the exact command and the full
  path of the token file. The token is remembered across tabs and restarts of the browser.
- New agent: task first with example prompts, the folder optional, the network choice as three
  explained options, and everything else under "More options". An agent without a folder is named
  after its task.
- Errors appear as short notices instead of browser alerts; stopping, removing and opening the
  network ask for confirmation in the page's own dialog.
- A blocked request now tells the agent it was the sandbox's policy. Before, the agent blamed the
  website; in the test it answered "this is not an issue with example.com itself".
- The page keeps your place: the selected agent is in the address, the thread stays scrolled where
  you left it and offers "New activity" when something arrives below.
- Works at phone width: the agent list and details slide in from the sides and nothing scrolls
  sideways.

**Under the hood**: the daemon now records a conversation per agent (`GET
/api/sandboxes/<id>/transcript`, plus `item` events as things happen), capped at 800 items.

Limits: conversations live in the daemon's memory and are lost when it restarts; thinking text
is not shown (agents run with thinking off); nested lists are flattened.

## Design language (2026-11-22)

The interface was redesigned as a whole rather than restyled. Everything below lived in
the page's one HTML file; the header comment of its stylesheet stated the rules in brief.

**The Seal** is the product's one piece of iconography. A ring is a sandbox.

- Its *shape* is the boundary: a closed ring is **Sealed** (model only), a ring with one gate and
  a dot is **Gated** (allowlist), a broken ring is **Open**.
- Its *colour and motion* are the agent: an orbiting arc while it works, an amber pulse when it
  needs you, a green core when it is done, a red cross when it failed, dimmed when stopped.
- So one glyph answers "what can it reach" and "what is it doing" everywhere an agent appears:
  the sidebar, the title bar, the fleet list, the approval queue, the network choices.
- The brand mark is a hatch: a rounded door with a porthole and a handle.

**Words** follow the metaphor: Sealed, Gated and Open instead of model-only, allowlist and open;
"blocked at the seal"; "open the seal" asks for confirmation.

**Palette: Graphite & Bone, with Ion**

| Role | Dark | Light |
|---|---|---|
| Window | `#100F0E` | `#F2EFE8` |
| Surface | `#191816` | `#FBFAF6` |
| Raised | `#23211E` | `#EAE6DC` |
| Ink / secondary / muted | `#ECE8DF` / `#B3AD9F` / `#7D776B` | `#181613` / `#57524A` / `#8B8579` |
| Ion (the only accent) | `#7B87F0` | `#4753C9` |
| Done / needs you / failed | `#0ca30c` / `#fab219` / `#d03b3b` | same |

Neutrals are warm, never blue-black. Ion is used for focus, selection, motion and the newest
mark on a chart; primary buttons are ink-on-paper, not coloured. Other colour always means state.
Both Ion values pass the chart palette checks against their surfaces.

**Type**: New York (the system serif) for names and headlines, SF for the interface, SF Mono for
anything literal such as commands, paths and numbers. No fonts are downloaded.

**Shape**: hairlines instead of boxes; radii of 6, 10 and 18; only floating layers (composer,
menus, sheets) cast a shadow; the sidebar and inspector are translucent materials over a faint
ambient glow.

**Icons**: one inline set of 27, drawn on a 16 px grid with 1.5 px round strokes.

**What was consolidated**

- **One composer** for starting an agent, talking to it and answering it. "New agent" is no longer
  a form: it is an empty conversation, and the first message creates the agent. The seal choice
  and folder sit in the composer's toolbar; a pending approval takes over its top edge; the send
  button becomes a stop button while the agent works.
- **Three capsules replace the chip row and the permanent details column**: Seal, Files and Usage.
  Each shows the live summary and opens the same inspector on that tab. Closed by default, so
  the conversation has the width.
- **Tool calls, approvals, blocked requests and syncs are one timeline** between the agent's
  messages, described in words ("Ran", "Wrote", "Blocked at the seal") and expandable.
- **The top bar is gone.** The model server lives at the foot of the sidebar; the six telemetry
  boxes became one instrument band.
- **The sidebar groups agents by what they need from you**: Needs you, Working, Ready, Ended.

Checked in the browser: launchpad, starting an agent by typing, the step timeline, model-failure
notices, inspector tabs, the overview, both themes and phone width. The model server was stopped
from outside this session partway through, so the approval tray and the busy overview were
reviewed with state injected into the page, not with a live agent.

## Vision (2026-11-23)

An agent failed with `image input is not supported` three times in a row. The daemon was serving
Qwen3.8-27B without its vision tower, while pi's model entry for that model lists image input, so
pi attached an image the server could not take.

- **New target: Qwen3.8-27B Vision** (`qwenv` in the launch script, which loads
  `mmproj-Qwen3.8-27B-Q8_0.gguf`). A target can now name extra files it needs; if one is missing
  the target is listed as not downloaded and refuses to start.
- **The daemon asks the server what it can do.** When the model is ready it reads `/props`, and
  shows "reads images" or "text only" on the model card and in the Overview. A server started by
  hand is matched to the right target by whether its command line has `--mmproj`.
- **Agents follow the running server, not the model's label.** Each sandbox is told whether its
  model reads images when it is created, so pi sends images only when they will be accepted.
- If the error still happens (an agent made before a model switch), the conversation explains it
  and says to start a vision model.

Checked for real: on the vision target an agent read a generated half-red, half-blue PNG and
answered "red and blue, with red on the left half". On the text-only 27B the same task ended
with the agent saying it cannot see images, with no failed model call. The model-server test
now has 16 checks, three of them for vision.

Limits: an agent keeps the image setting it was created with, so switch models first and then
start a new agent. Qwen3.6-35B has no vision tower in this repo, so it stays text only.

## Inkling on mlx-serve (2026-11-23)

The daemon's `inkling` target now runs on mlx-serve from an MLX pack. It replaced the GGUF on
Unsloth's llama.cpp build, which is still reachable as the launch script's `inkling-gguf` target but is no
longer one of the daemon's targets.

Why: on this M2 Max mlx-serve decodes Inkling 2 Mini at 57.5 tok/s against 23, and prefills
1.5 to 3.3 times faster (394 against 269 tok/s at 620 tokens, 480 against 147 at 40k).

What changed:

- The launch script's `inkling` target starts mlx-serve (26.11.4-pre-release.1, sha256-pinned)
  with the MLX pack `Inkling-2-Mini-MLX-8bit` (18.76 GB), on the same port, bound to 127.0.0.1, text only, 262k context.
- The model-server manager treats mlx-serve as a model server: it adopts, counts and stops it
  like llama-server. A hand-started one is matched to its target by the model path, because
  mlx-serve has no `--alias`. A target's `file` may now be a directory, sized by its contents.
- `parseMetrics` moved there from the daemon and maps mlx-serve's `vllm:` and `mlx_serve:`
  counters onto the llama-server names the telemetry already reads.
- The pi entry `inkling-2-mini` kept its id and settings; only its display name changed.

What needed no change: mlx-serve answers `/health` with 503 while loading and 200 when ready,
serves `/props` and `/metrics`, takes the same OpenAI chat route with tools, and accepts any
model name. The gateway and the guest's pi configuration are untouched.

Checked:

- The model-server test: 21 of 21, five of them new (directory target, mlx-serve start,
  adoption by model path, stop, metric names).
- The real launcher through `ModelServer` on a spare port: ready in 2.1 s (files already in the
  page cache), adopted after a simulated daemon restart, stopped cleanly, telemetry read 56 tok/s.
- pi on the host against the new target: read a file, fixed a bug, wrote a test and ran it in
  5 calls and 11 seconds, with the prefix cache hitting on every follow-up call.

Not checked: a sandboxed agent in the daemon itself (the running daemon was left alone; restart
it to pick this up), vision, a long session, and the telemetry graph while a request streams.
mlx-serve adds to its time counters when a request ends, so the speed line should update per
finished request rather than continuously.

Things to know:

- No drafted decode on an M2: mlx-serve logs `spec=disabled (inkling2_loop serves serial-only)`.
- mlx-serve binds 0.0.0.0 unless given `--host`; the launch script always passes 127.0.0.1.
- It is a pre-release. Upstream issue 1291 reports cold re-prefill near 311k tokens, and 1292
  reports reasoning landing in `content` on streamed replies without tools (pi always sends tools).
- Both copies of the model are on disk (18.8 GB + 23.9 GB). The GGUF copy can go once
  the llama.cpp path is no longer wanted.

## Next steps

1. Keep agents across daemon restarts (SQLite for the table and log, reattach or mark as lost).
2. Review-before-apply: show the pending file changes and let the user accept them, instead of
   always syncing.
3. Surface blocked raw TCP and DNS attempts, and tell the agent when a request was blocked by policy.
4. Add rule-based flags (credential file read followed by a network attempt, first-seen hosts).
5. Move to the next Gondolin release when it ships (virtio-fs, real stdin backpressure).

## Red-team pass (2026-11-22)

Recorded on its own: [red-team-2026-11-22.md](red-team-2026-11-22.md).

## Inkling moved to Splash (2026-11-26)

The launch script's `inkling` and `inklingv` targets now start Splash 1.7.3-m1 (paperniuk's M1/M2 port) on Unsloth's
UD-Q8_K_XL with Inco's DFlash2 draft; mlx-serve is gone. Changes to the model-server manager:

- Splash's listener is `python -m server.server <prepared dir> ... --binary .../engine/splash`, so
  it is recognised by that, its alias and context come from `--served-model-name=` and
  `--max-context=` (K = 1024 tokens), and a stop also kills the engine child if the server leaves it.
- That command line carries no vision flag, so an adopted server's vision comes from `/v1/models`
  (Splash has no `/props`); the first live adoption picked `inklingv` for a text-only server before
  this fix.
- `parseMetrics` maps Splash's `splash_*` counters (milliseconds) to llama-server's names, draft
  acceptance included; the mlx-serve mapping is gone.
- Splash answers only its served names, so a sandbox agent must use `inkling-2-mini`.
- The model-server test: the mlx-serve fake became a Splash fake whose engine survives SIGTERM;
  21/21 pass.


## Seal modes: Gated with registries, Auto, folded installs (2026-11-26)

What prompted it: a passport-photos agent on Inkling needed 6 `apk add` approvals and 7 seal
changes (the user first typed `alpinelinux.org`, which does not cover `dl-cdn.alpinelinux.org`),
and its thread carried 223 "Reached dl-cdn.alpinelinux.org/…" lines.

- **Modes** are now `model-only` (Sealed), `gated`, `auto` and `open`; `allowlist` is still
  accepted and read as `gated`. Gated and Auto start with the registry hosts of the sandbox library
  (`*.alpinelinux.org`, `pypi.org`, `files.pythonhosted.org`, `registry.npmjs.org`) when no hosts
  are given; the list stays editable. Suggested by hand when a project needs them: crates.io +
  static/index.crates.io, proxy.golang.org + sum.golang.org, rubygems.org, repo.maven.apache.org.
- **Registries are download-only** outside Open: any non-GET/HEAD to a known registry is refused,
  whoever listed it, so `npm publish` or an upload cannot carry the workspace out. Measured:
  `curl -X POST https://registry.npmjs.org/-/v1/login` → 403 at the seal, `GET pypi.org/simple/jq/` → 200.
- **Auto** approves a confirm only when `packageCommand()` reads the command as pure: every step is
  a package manager fetching named packages (apk add/update, pip install, npm/pnpm/yarn add, cargo
  fetch/add, go get, gem install) or a harmless filter (`| tail`, `which`, `x --version`). Command
  substitution, `sh -c`, local paths, URLs or `--index-url`-style flags ask as before. All five
  `apk add` commands of the passport run read as pure. The rule runs in the daemon via PiAgent's
  new `autoApprove` hook, so the agent never shows as waiting and cannot reach it. Not a boundary:
  install scripts still run in the VM, and the seal still limits where they connect.
- **Folded installs**: a bash call that installs packages is one `packages` item (`Installed apk ·
  jq · 4 downloads · auto-approved · 376 ms`) holding the command, how it was approved, a per-host
  download count, the last 12 requests and the output. Its approval lives in the same line.
  Registry downloads outside an install fold into a `Package downloads` line. Denied requests
  outside an install still get a line of their own.
- **Resume after a Splash engine restart**: at ~106k context a prefill tripped macOS's GPU watchdog
  (`kIOGPUCommandBufferCallbackErrorImpactingInteractivity`); Splash restarted its engine in 8 s but
  failed the request with "the inference engine stopped unexpectedly and is restarting; retry the
  request", which matches none of pi 1.5.2's retry patterns (reproduced: one request, no retry). The
  daemon now spots that error, waits for `/health`, and tells the agent to carry on (at most 3
  times per user prompt). The launch script also starts Splash with `--prefill-bound-scope
  command`, the bound Splash only switches to after the first abort.
- Checked end to end on a dev daemon (`:4790`) against a scripted upstream with Splash's argv:
  resume, auto `apk add jq` (no prompt, jq 1.8.2 installed), gated `apk add jq` (prompt inside the
  folded line), registry POST refused and GET folded, mode switches with and without hosts.
- The daemon was killed at 18:07 by the desktop app stopping its preview server, which took
  the agent's VM with it (its work had synced at 18:06). Run the daemon in a terminal tab instead.

## Approvals beside the seal, registries box, leftovers, images, math (2026-11-26, later)

Revises the section above after the user's review.

- **Auto is an approval setting, not a seal.** The seal is back to Sealed, Gated and Open. Beside it
  each agent has **Approvals: Ask first / Auto** (`approvalMode`, composer chip, `POST
  sandboxes/:id/approval-mode`, and a command-line equivalent). Auto accepts what
  `packageCommand()` reads as a pure install; every other flagged command still asks. The two are
  independent: Auto with no registries approves the install and the seal still blocks its downloads
  (checked: `apk add jq` → 2 blocked, install fails), Ask with registries still prompts.
- **Gated has one checkbox, "Allow popular registries"** (`network.registries`, on by default):
  Alpine Linux, PyPI, npm, Rust, Go, Java (Maven Central, Gradle) and Ruby, from `REGISTRY_GROUPS`.
  The box carries the warning that registries are a side channel: even download-only, what the
  agent asks for and when reaches them, and a package can bring code or instructions in. GET/HEAD
  only is enforced for every registry host outside Open. User-named sites stay a separate list.
  `webDecision()` is the pure decision; the seal test covers it and the command reader (49 checks).
- **Left behind** (Overview, `GET /api/leftovers`, and the command line): VM disks in
  `state/<id>` of sandboxes no daemon owns, and `gondolin-krun-runner` processes whose parent died
  (ppid 1, matched to their disk with lsof). Cleanup stops the runner, deletes `disk.img` and
  `staging`, and keeps `backups/` (Mac files a sync replaced). A runner with a live parent, or a
  sandbox still in the daemon's list, is never touched. Checked with a stand-in orphan holding a disk.
- **Images the agent makes** show in the conversation: after each tool call the daemon finds image
  files in /workspace that are new or changed (files there at boot are the baseline), adds an
  `images` item, and the page fetches them through `GET sandboxes/:id/image?path=` with the API
  token (from the VM while it runs, else the Mac folder, realpath-checked). `![alt](plot.png)` in
  a reply renders the same way; a remote image URL is never fetched (it becomes a link). SVGs are
  shown as data: URLs and served with `CSP: sandbox`, so a script inside one never runs (checked
  with an SVG carrying `<script>`). Click opens a full-size viewer.
- **Math** renders with KaTeX 0.16.38 vendored with the page (MIT, from a local npm
  install, served at /vendor/): `\(…\)`, `\[…\]`, `$$…$$`, and `$…$` only when it looks like TeX,
  so "$5 and $10" stays money.
- **One sidebar**: Seal, Files and Usage are sections of one scrolling column; the header
  capsules and the jump links scroll to a section.

## Two-position seal, paged network log, compaction, the adapter (2026-11-27)

After the user's review: "it's just the one unified experience", Sealed and Open only, every attempt
outside the model logged, compaction in the usage section, an adapter between harness and model,
and a feed and log that stay readable however much traffic there is.

- **The seal is Sealed or Open** (revised the same day: Gated is back, see the next section). Gated (sites list + registries box) is gone from lib, daemon, page
  and CLI. `normalizeMode("sealed")` is model-only; `gated`, `allowlist` and `auto` are refused with
  a message that says why (`REMOVED_MODES`). `webDecision` is now just "open lets public hosts
  through"; the host machine and private ranges stay refused in both. Registry hosts are kept only to
  label folded downloads. The seal test was rewritten for two positions (all pass).
- **One sidebar, no tabs.** Header "Sandbox · Sealed · Done · id", then sections in one column:
  Seal (two tiles + Approvals pills), Network log, Usage (context + compaction), What the agent is
  told, Files, About. Header capsules and step buttons (`data-sec`) scroll to a section.
- **Network log, bounded.** Per sandbox the daemon keeps exact counts (also per host, up to 1,000
  hosts), the latest 5,000 requests, and all of them in events.jsonl. `GET
  sandboxes/:id/network-log?filter=all|blocked|reached&host=&before=<seq>&limit=` pages newest first,
  also from the command line. The page fetches 25 rows at a time, follows new requests on the newest page, and
  offers "Show latest" on an older one. `summary()` no longer ships the last 80 requests on every
  push, and lib's own egress array is capped at 2,000 (it grew forever, model calls included).
- **The conversation no longer lists requests one per line.** They are counted on the step that made
  them (the running tool call): a chip "🌐 20" / red "⊘ 3" on the line, and the expanded step shows
  per-host counts, the latest 10 requests and "Open in the network log". Requests made while no tool
  runs fold into one growing "N requests" step. The flight log hears only first contact per host.
- **Compaction.** `POST sandboxes/:id/compact {instructions}` (pi's RPC `compact`, focus text →
  `customInstructions`), `POST …/auto-compaction {enabled}` (`set_auto_compaction`), and the same from the
  command line. `compaction_start/end` events become a "Compacting…" step and then
  "Compacted the conversation · you asked · 66.8K → ~33.3K tokens", opening to the summary. The guest
  pi now gets the host's compaction settings (`hostCompaction()`: reserveTokens 32768 = maxTokens,
  instead of pi's default 16384). "Compact now" is greyed out while the context is under
  keepRecentTokens (20k): pi refuses with "Nothing to compact (session too small)", shown as one
  quiet step.
- **The adapter** (`environment.ts`, mounted read-only like `gate.ts`). The daemon
  sends facts (seal, approvals, folder kind, model, vision, context size) as the
  `/groundstop-environment` extension command over RPC stdin at boot and on every change; people
  cannot send it (the daemon refuses that prefix). The model gets a `<groundstop>` section in its
  system prompt (same text every run, so pi never patches the prompt) and `[Groundstop]` settings
  notes as custom messages: before the first run, after a change (steered into a running turn,
  or held for the next prompt while idle so toggles that cancel out are never mentioned), and again
  after each compaction. pi sends the prompt as a `developer` message. The page shows each note as a
  "Told the agent: the network is now open" step and the exact text under "What the agent is told".
- **Busy from the moment a prompt is sent.** The daemon learnt a run had started only from pi's first
  event, so a second message in that gap was refused ("Agent is already processing") and a compact
  sent then aborted the run. `sb.inFlight` now covers the gap (prompt, resume nudge, compact check).
- **Checked** end to end on a dev daemon (`:4790`) against a scripted llama-server stand-in (kept in
  the session scratchpad, not the repo): first request carries the section and the settings note;
  sealed FETCH → 20 blocked, counted on one bash step, no per-request lines; paging, host and decision
  filters; open → change note on the next prompt; seal changed during an 8 s step → the note reached
  the model before its next call; manual compaction with focus text; threshold compaction by itself
  (242k → ~33k); settings restated after it; auto-compaction toggle. Viewed in the browser pane.
- **An older daemon still works with the new page**: the page is read per request, so the live
  daemon (started before this) serves it. A Gated agent shows as Gated, with Sealed and Open as the
  ways out; the log falls back to that daemon's last 80 requests; compaction and the adapter say a
  restart is needed. Restarting stops every agent.
- **Seen, not fixed:** Ctrl-C on a daemon in a terminal also signals its VM runners, so the final
  sync at shutdown waits out its 60 s timeout against dead VMs and does not happen (periodic and
  settle syncs still ran). `kill -TERM <daemon pid>` avoids it. The page does not follow a changed
  `#agent=` hash; use the sidebar.

## Gated kept, low-key, with the registries box (2026-11-27, later)

The user changed course after the section above: keep the third mode in the spec and the code, make
it less visible in the UI, and offer common package managers with a warning.

- **Seal:** `NETWORK_MODES` is `model-only`, `gated`, `open` again; `sealed` is a name for model-only,
  `allowlist` and `auto` still read as gated. `webDecision` is back: listed hosts, plus
  `REGISTRY_GROUPS` when `network.registries` is on, and registry hosts answer GET/HEAD only outside
  Open. A download-only refusal carries the reason into the network log. The seal test covers
  the three modes again (all pass).
- **Registries are off unless asked for** (the daemon takes `registries: true` only), matching the
  spec. The new-agent screen proposes the box ticked when Gated is picked, with the warning in view;
  ticking it on a running agent asks first ("Let package registries through?").
- **Low-key in the page:** Sealed and Open stay the two tiles. Gated is one folded line beneath them
  ("In between: Gated, only what you allow"); it opens by itself, with an Ion border, when the agent
  is Gated, and holds the registries box (warning always shown) and the sites list. In the composer
  menu it is a smaller third entry under a divider.
- **The adapter** describes Gated: "Network: gated. The model, plus common package registries (…),
  for downloads only …; and these sites: …", and says "what the gated network lets through
  changed" when only the box or the list changes.
- **Checked** on the dev daemon with the scripted model: gated + registries + one site → pypi and
  Alpine reached, the listed site reached 6×, example.com blocked 12×; unticking the box while idle →
  change note on the next prompt; mode names. Viewed in the browser pane (Gated active, folded under
  Sealed, composer menu, new-agent fields).
- **Groundstop** (Go) keeps `gated` and `network.allow`, and adds `network.registries`
  (`internal/sandboxfile/registries.go`): it widens access only in gated mode, its acceptance text
  carries the warning, and the acceptance hash is now `groundstop-accept-v2` with
  `network_registries`. SPEC draft 0.4 section 7 has 7.1 Rules, 7.2 Package registries, 7.3 The
  network record. `make check` passes.

## Conversations survive a daemon restart (2026-11-27, later)

The restart that loaded the changes above dropped the user's six finished agents and their
conversations: the daemon kept them only in memory. Now each sandbox keeps, in `state/<id>/` beside
its disk:

- `sandbox.json`: what the page shows (settings, counts per host, usage, compaction history, what the
  agent was told, file-sync totals), rewritten atomically at most once a second and at stop/shutdown;
- `transcript.jsonl`: one line each time a conversation item is added or changes; the last line for
  an id wins, and the file is rewritten from memory once it holds 3× the 800 items kept;
- `network.jsonl`: one line per request; rewritten once it holds 2× the 5,000 kept.

On start, `restoreSandboxes()` lists every saved sandbox as stopped, before the API listens: the VM
does not survive, so it cannot be prompted, but its conversation, network log, images (served from
the Mac folder) and sidebar are all there. A sandbox that was running when the daemon died gets a
note saying so, its running steps are closed and pending approvals cancelled, and its disk and VM
show under Left behind with its name (that list used to skip any id in the daemon's list; it now skips only
sandboxes with a live VM). Removing a sandbox deletes the three files and keeps `backups/`.

Checked against the dev daemon and the scripted model (15 checks): a SIGTERM restart brings an agent
back identical (every item, counts, log pages, hosts, settings, adapter text, usage) plus its stop
note; a `kill -9` in the middle of an 8 s step brings it back with the step closed and the note, its
disk and orphaned VM listed and cleanable without removing the agent; removal forgets the files and
a further restart does not bring it back. The live daemon was restarted onto this with no agents in it.

## Vision towers always, Inkling 2 Mini the default (2026-11-27, later)

The user: Inkling 2 Mini with vision should be the default, and there is no reason not to load the
vision towers. The daemon's targets are now `inklingv` (listed first, `default: true`), `qwenv`,
`qwen36` and `ornith`; the text-only twins `inkling` and `qwen` are no longer offered, and a start
request naming them starts the vision target. Qwen3.6-35B-A3B stays text only because no vision
tower for it is on disk. The Start button proposes what ran last if it is still offered, else the
default. The launch script still knows the text-only targets for use outside the daemon.
The model-server test passes (21); the live daemon restarted onto this with no agents and
adopted the running Splash server as Inkling 2 Mini with vision.

## Auto approves every command (2026-11-27, later)

The user: "in auto mode, all commands are auto approved, including installations and complex bash
commands". Auto no longer depends on `packageCommand()` reading a command as a pure install: every
command the in-sandbox gate flags (installs, deletes, network tools, chained or complex commands)
runs at once, and switching an agent to Auto approves what is already waiting. Questions that need a
typed or chosen answer still wait. The approval shows on the step that ran the command ("auto-approved")
instead of a line of its own; an approval answered by the switch reads "Approved for you (auto)".
The adapter tells the model "Approvals: auto. Commands run without waiting for the user's
approval"; the page, the CLI help and SPEC's table of differences said the same. `packageCommand()` still folds
installs into one step. Approvals were never the control (SPEC 9): the seal decides what a command
can reach, in Auto as in Ask first. Checked on the dev daemon with the scripted model (11 checks):
a chained wget loop on Auto never waits and is marked on its step; a command waiting under Ask
first runs once the agent is switched to Auto; switching back asks again.

## Qwen4-35B-A3B the default, model downloads, Inkling and Splash removed (2026-12-04)

The user: Qwen4-35B-A3B "is our next default, even in groundstop", the web app "should offer options
for people to download if they don't already have it", then "lets go gguf route ... Delete 3.6 and
also inkling, and all other their associated resources and groundstop config."

- Targets are now `qwen4` (listed first, `default: true`, vision, 262k), `qwenv` and `ornith`. A
  start request naming `inkling`, `inklingv` or `qwen36` starts `qwen4`. The sandbox library's model id is
  `qwen4-35b-a3b`.
- The launch script's `qwen4` target runs vendored llama.cpp b12973, the first build that
  knows the `qwen4exp` architecture. Its engram table (shard 2) stays on the CPU with
  `--lazy-mode on -ot per_layer_token_embd=CPU`.
- The model-server manager lost every Splash path: its command-line recognition, `/v1/models` vision
  probe, engine-child kill and `splash_*` metric mapping. It knows llama-server only, and says
  "update llama.cpp" when a load fails with "unknown model architecture".
- Targets can carry `variants` (quants). Each lists its files with exact byte sizes. A variant
  counts as installed only when every file has its exact size, is not sparse (blocks ≥ 99 % of
  size) and has no `.aria2` control file next to it. aria2 gives a partial file its full apparent
  size early, so "the file exists" was not enough: the first version showed a half-downloaded quant
  as startable. `start` picks the requested variant, else the first one installed, and passes it to
  the launch script as `QWEN4_QUANT`. An adopted server's variant is read from its `-m` path.
- A new model downloader (`ModelDownloader`):
  - It runs the download script for `qwen4` detached, in its own process group, with
    `QWEN4_QUANT=<variant>`. The download script fetches the runtime if it is missing and checks every file
    against the Hub's sha256.
  - It refuses to start when the bytes still to fetch plus 2 GB exceed the free space.
  - Progress comes from allocated blocks, not apparent size, with MB/s and ETA over the last 20 s.
  - A daemon restart picks up a running download from a state file.
  - Stop sends SIGTERM to the process group and keeps the partial files, so the next run resumes them.
  - The result is read from the exit code, or for an adopted run from download-hf-parallel's
    `COMPLETE:` line.
- Daemon routes `model/download {target, variant}` and `model/download-cancel`. `model/start` takes
  `variant`. CLI: `model-download <target> [--variant Q]`, `model-download-cancel`,
  `model-start --variant`.
- Model sheet:
  - Each downloadable target has a quant list: open when nothing is installed or a download is
    running, otherwise behind "Other quants". Each quant shows its size, a note and a fit chip
    against this Mac's RAM: shard 1 + vision tower + 6 GB for KV and runtime, compared with 75 %
    and 67 % of RAM.
  - Buttons: Download/Resume with the size, a progress bar with GB, MB/s and ETA, and Stop download.
  - The header button reads "Get Qwen4-35B-A3B" while no model is installed.
- The model-server test: the Splash fakes became a fake download.sh and a multi-quant target.
  New checks: no quant on disk means not startable; refusal for disk space and for an unknown quant;
  a failed download's reason; cancel keeps the partial file; a finished download is startable; a
  half-downloaded quant is not taken as installed; the on-disk quant starts with its env var;
  adoption reads the variant from the path. All 26 checks pass.
- Checked 2026-12-04 with the real files: UD-Q4_K_XL plus the vision tower downloaded and matched
  the Hub checksums (37.1 GB). The `qwen4` target was ready in 8 s. Shard 1 was resident (23.0 GiB)
  and the engram shard mapped but only 528 KiB resident (lazy mode works). Process footprint was
  8.1 GiB at 262k context. Over the API, all of these worked: thinking off, low and high; the
  template's refusal of `enable_thinking: false` with `reasoning_effort: high`; a
  `thinking_budget_tokens: 200` cap at xhigh (it cut the reasoning short); a tool call; and vision
  (it read every label in a 3×3 screenshot grid). MTP + ngram-mod started without error. pi with
  the default model fixed and ran a one-line bug in 5 s at thinking off, low and high.
- The development daemon adopted the running server as Qwen4-35B-A3B with vision, showing `UD-Q4_K_XL` "on
  disk" and the other quants as "fits this Mac". Fixed one gap there: picking a quant that is not
  on disk while another quant of the same model runs now shows its Download button beside Stop.
  Pressing Download for UD-Q8_K_XL was refused: "62.3 GB still to download, 32.3 GB free". The
  live daemon (:4780) was not running and was not touched.
- Not done (the user put it off): any speed or quality benchmark of Qwen4.

## Trusting the model server, the kit, and an eval suite (2026-12-04)

The first three items of the harness survey's build list ([agent harness design patterns](agent-harness-design-patterns.md)). All measurements were taken on a separate 4-slot test server
(4 slots of 65,536 tokens, llama.cpp b12973, Qwen4-35B-A3B UD-Q4_K_XL), on the
charger in High Power mode. The user's :8080 server and :4790 daemon were not touched.

### 1. Tool-call replay

- **How it works.** pi is pointed at a recording server, so the replay uses pi's real request: 4
  tools, a 2481-character system prompt and pi's sampling parameters. It then plays 16 cases
  against llama-server and checks each reply. The checks cover:
  - tool name, and arguments against the tool's JSON schema;
  - `"None"`-style placeholders;
  - template markup leaking into content;
  - call IDs;
  - prompt tokens computed versus reused.
- **Two runs:** 29 of 32 passed, with 32 tool calls, **0 placeholders** and unique,
  well-formed IDs. Parallel reads came back as 3 calls in one reply. The failures:
  - **`</tool_call>` cannot be written into a file.** It is a special token in Qwen's template,
    so it disappears from the `write` content. Once the content also quoted `<function=`. An
    agent cannot write that literal string. That only matters for writing about Qwen's own
    format.
  - long-context run 2: the follow-up call did not mention the detail the check looked for. The
    check is strict, so this is not a format fault.
- **Thinking works, and effort changes how much the model thinks.** The `think-*` cases showed
  almost no `reasoning_content`, because those prompts are easy: 37–58 characters even at high.
  On a harder maths prompt, low gave 3.4k characters (2,383 completion tokens) and high gave 5.1k
  (4,277).

### Prompt cache, slots and the cross-sandbox leak

Measured with a 51.7k-token conversation, by the replay script's cache tests. Tokens reused from
cache, and prefill time:

| case | pool on (`--cache-ram` 8 GiB, the old default) | pool off (`--cache-ram 0`) |
|---|---:|---:|
| cold | 1,385 · 65.8 s | 1,384 · 66.0 s |
| same request again, same slot | 51,670 · 0.11 s | 51,668 · 0.12 s |
| thinking off → low, same conversation | 1,385 · 65.8 s | 0 · 67.4 s |
| pinned: A in slot 0, B in slot 1, A again in slot 0 | (not measured cleanly) | **51,669 · 0.11 s** |
| A's prefix sent to a slot that never held it | 1,385 · 66.0 s | 0 · 67.3 s |
| A again in slot 0 after C replaced it there | 51,670 · 0.11 s | 1,384 · 65.8 s |
| **A sent to slot 2 after D replaced it in slot 0** | **51,670 · 0.12 s** | **0 · 67.5 s** |

- **A thinking change costs a full re-read.** Qwen4's template writes the effort level into the
  first system line, so changing the level re-reads the whole conversation: 66 s at 52k tokens.
  The page now says so when the level changes on a conversation over 4k tokens.
- **Pinning works.** Each sandbox gets its own slot (`id_slot`). With the pool off, slot 0 kept its
  52k conversation while slot 1 served another one. The first run of this test followed the
  thinking change, so slot 0 held the conversation at "low", and the hit came from the pool, not
  from slot 0. The test now warms its own slot first (`--cache-parts pinned`).
- **Pinning is not enough for THREAT-MODEL I7.** The host prompt cache (`--cache-ram`, 8 GiB by
  default) is one pool for all slots. A conversation evicted from slot 0 was restored, whole,
  into slot 2. Another sandbox sending the same prefix gets a cache hit, which shows up as a fast
  first token. So the launch script now passes `--cache-ram 0` whenever `SLOTS>1`, and `CACHE_RAM=MiB`
  overrides it for any target. **Re-checked with the pool off: 0 tokens reused across slots.**
- **The cost of turning the pool off.** A sandbox whose slot was taken by another conversation
  re-reads everything (row 6: 66 s at 52k). With at most one running sandbox per slot that never
  happens. `slotFor` gives each new sandbox the least-used slot, so a 5th sandbox on a 4-slot
  server shares a slot with another, and the two keep evicting each other. A Groundstop server
  should run as many slots as it allows sandboxes at once.

### The daemon

- **The launch script:** `SLOTS=N` gives N slots of `$CTX` each (`-c` is multiplied, and
  `--no-kv-unified` is set). Multi-slot also means `--cache-ram 0`.
- **Gateway:** `checkModelBody` strips any `id_slot`/`slot_id` the guest sends and sets the
  sandbox's own slot.
- **Slot assignment:** `slotFor(sb)` assigns the least-used slot among running sandboxes when the
  server has more than one slot (`/props` `total_slots`, now in the model snapshot), and keeps it
  for the sandbox's life. With one slot nothing is pinned.
- **Cache stats:** each sandbox counts model calls, prompt tokens and reused tokens, from pi's
  `usage.input` + `usage.cacheRead`. They are reported in the summary as `cache`.
- **Exec route:** `POST /api/sandboxes/:id/exec {command, timeoutMs}` runs a shell command in the
  VM as root, in `/workspace`, under the sandbox's own network policy. It exists for the eval
  runner. The daemon's token already allows approving any command, so this grants nothing new.

### 3. The kit: `kit.ts`

A pi extension loaded into every guest pi (`-e <extensions>/kit.ts`). It is configured per
sandbox with `GROUNDSTOP_KIT` (JSON toggles, or `off`), and the setting is fixed when the sandbox
is made: from the request's `kit`, else the model target's `kit`, else defaults. It logs to
`/tmp/groundstop-kit.jsonl` in the guest.

- **Repair:** runs on `message_end`, before the tools run, so they run with the fixed call.
  - foreign tool names are mapped to pi's (`shell`/`run_command` → bash, `str_replace` → edit,
    `read_file` → read, and so on);
  - argument keys are aliased (`file_path` → path, `old_string` → oldText, including pi's
    `edits[]` shape);
  - `"None"`-style placeholders are dropped from optional arguments;
  - JSON given as a string is parsed for object or array parameters;
  - when pi could not parse the arguments at all, the raw text is parsed again, loosely: code
    fences and trailing commas are stripped.

  The first time each fix happens, the tool result gets a one-line note naming the right names.
- **Format guard:** after 3 consecutive tool-format errors (validation failed or unknown tool),
  the model gets a nudge listing the tools with their signatures. Two more errors stop the run.
- **Length guard:** a reply cut off by the output limit, with no tool call, gets "you hit the
  output limit, …". The third in a row stops the run.
- **Loop guard:** a Crush-style hash of tool + arguments + result over the last 10 steps. More
  than `loopRepeats` (5) identical steps escalates: hint, then replan, then stop.
- **What the page shows:** kit messages arrive as `entry_appended` custom messages. The page
  shows them as notices ("Kit: …"), as warnings when the kit stopped the run, and counts them as
  `kitNotes`.
- **Tests:** the kit test runs pi in JSON mode against a scripted fake model server. It covers
  repair (on and off), the format, loop and length guards, a loop whose output changes (no trip)
  and the kit turned off. **All checks pass.** Checked in a real VM: the guest pi had
  `GROUNDSTOP_KIT={"loopRepeats":4}` and the kit logged that config merged over its defaults.

### 2. The eval suite

- **Tasks:** 20 small, realistic tasks, needing only the base image (Python 3.12, Node 24, git 2.52,
  ripgrep 15; Python's sqlite3 module is there, the `sqlite3` CLI is not). They cover:
  - bug fixes in Python and JS;
  - CLI flags, a CSV report, JSON↔CSV, INI→JSON;
  - a multi-file rename and extracting a function;
  - log rotation in shell;
  - p95 from a log, debugging from a traceback;
  - writing tests, judged by mutants;
  - answering from docs;
  - an SVG chart, a content module;
  - a 10-line edit in a 1,000-line file;
  - finding the commit that broke a function with git;
  - a SQL query checked against a hidden DB;
  - making an O(n²) function fast.
- **Checks:** each task's check is Python, copied into the VM only after the agent settles, so the
  agent can never see or edit it. Hidden data and mutants travel with it.
- **`--selftest`:** proves on the Mac that every check fails the untouched folder and passes a
  reference solution. **20/20.** It caught three Node checks that only worked inside the VM, and a
  perf check that took a minute to fail; it now stops at 5 s.
- **One run:**
  1. a fresh copy of the task folder;
  2. a sealed sandbox, with approvals on auto and the config's thinking and kit;
  3. the setup over exec, then the prompt;
  4. wait for "finished" (900 s timeout, then abort);
  5. the check;
  6. read the kit log, the summary and the transcript;
  7. delete the sandbox.

  Results go to one `results.jsonl` per run, with a table: pass rate, median wall clock, tool
  calls and errors, repairs, kit notes, loop trips, kit stops, cache reuse.
- **Configs:** `kit`, `no-kit`, and `kit-think-off`/`low`/`high`. Runs are interleaved by config,
  so drift (heat, battery) does not land on one config.
- **Checked in the VMs:** the guest pi got the sandbox's kit config, and the kit logged it.
  Every sandbox was given slot 0, because they ran one at a time. Boot took about 2 s.

**First full run, 2026-12-04**: 20 tasks × {kit, no-kit} × 3 runs,
thinking medium, the 4-slot :8091 server with the pool off, on the charger with nothing else on
the GPU.
- 120 runs took 32 minutes, made 576 model calls and produced 90.6k output tokens. There were no
  compactions and no harness errors.

| config | pass | median wall | tool calls | tool errors | repairs | kit notes | loop trips | cache reuse |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| kit | 57/60 | 11 s | 236 | 6 | 0 | 0 | 0 | 92 % |
| no-kit | 60/60 | 11 s | 255 | 5 | 0 | 0 | 0 | 94 % |

- **The kit never acted.** There were 0 repairs, nudges or trips in 60 runs, so both configs sent
  the same requests, and the 3-run gap is model variance. All 11 tool errors were ordinary:
  - commands that exited non-zero, such as a failing test before the fix, or grep finding nothing;
  - one `edit` whose text occurred twice.

  None was a format error. Qwen4 on b12973 makes clean tool calls. The kit is insurance for weaker
  models and other servers, and this suite cannot show its value on Qwen4.
- **The suite is near its ceiling for this model:** 117/120. To separate configs it needs harder
  tasks (longer, multi-step, a real repo, compaction) or a weaker model.
- **docs-answer failed 2 of 6 runs, for a harness reason.** pi's system prompt lists its own
  documentation ("Additional docs: /opt/…/pi-coding-agent/docs"). Told to use "only the docs
  folder", the agent searched pi's docs instead of `/workspace/docs`. It then wrote, confidently,
  that no staging gateway was documented. Fix candidates: the kit or the environment adapter
  removes or rewords that section, or the adapter says plainly that the user's files are in
  `/workspace`.
- **shell-rotate-logs failed 1 of 6.** The model wrote `"./$dir"/*.log`, which breaks for an
  absolute path. This is a real bug, and the check caught it.

### Open questions (2026-12-04)

Decisions still to make from this work, with what each one rests on:

1. **pi's docs section.** pi's system prompt points at pi's own docs folder, and in 2 of 6
   docs-answer runs the agent read those instead of `/workspace/docs`. Should the kit (or the
   adapter) remove or reword that section, and say the user's files are in `/workspace`? Rerun
   the docs-answer task after any change.
2. **More sandboxes than slots.** `slotFor` gives the extra sandbox the least-used slot, so two
   sandboxes then share it and each swap re-reads the whole prompt (66 s at 52k tokens). Queue
   the extra sandbox's calls instead, refuse to start it, or accept the slowdown?
3. **Cache fields in the guest.** `usage.prompt_tokens_details.cached_tokens` and `timings` still
   reach pi in the guest; the daemon reads them for the page. When a slot is shared they tell one
   sandbox whether another sandbox's text is in the cache. Strip them at the gateway after the
   daemon has read them?
4. **Changing thinking mid-conversation.** It re-reads the whole prompt, because the effort level
   is written into the system prompt. Keep the warning, or fix the level once the first prompt is
   sent?
5. **Showing the kit's value.** At 117/120 the suite cannot separate kit from no-kit on Qwen4.
   Harder tasks (longer, multi-step, a real repo, a compaction), or a weaker model?
6. **The literal `</tool_call>` text.** Qwen cannot write it into a file, because it is a special
   token. Accept as a limit, or have the kit suggest a workaround (write it from a script)?

## A browser in the base image (2026-12-04, later)

Every sandbox can now look at the web pages it builds, Sealed ones included. The base-disk build bakes these into `base.img`:

- **Browser:** Alpine's Chromium 149, with Mesa's software GL and fonts.
- **Driver:** playwright-core 1.63.0, installed globally. `/node_modules` links to `/usr/local/lib/node_modules`, so any script can `import "playwright-core"`.
- **Default flags:** `/etc/chromium/groundstop.conf`, sourced by Alpine's launcher.
- **Policies:** `/etc/chromium/policies/managed/groundstop.json`.

The image is 0.9 GB on disk instead of 0.3 GB. A sandbox starts with 0.87 GB used of 7.6 GB. The old image was kept beside it. To roll back, copy it over `base.img`. Sandboxes clone the base image when they are created, so ones that already existed keep their disks and have no browser.

Why Alpine's Chromium, and why these flags (found 2026-11-27 for the voxel-pagoda agent):

- **Playwright's and Puppeteer's browsers can't run here.** They are built for glibc, and Alpine uses musl.
- **WebGL needs two flags.** Alpine's Chromium has no SwiftShader, so the default fallback fails. Chromium also blocks WebGL on Mesa unless told otherwise. `--use-angle=gl-egl --ignore-gpu-blocklist` gives WebGL 2 on llvmpipe at about 4–5 fps.
- **The defaults suit a VM with no display.** The config also sets `--headless` (there is no display) and `--no-sandbox` (Chromium runs as root, and the VM is the boundary).

Calls home, and how each is stopped:

- **Flags alone don't hold.** Playwright appends its own `--disable-features` after the launcher's, which cancels `NetworkTimeServiceQuerying`. A bare Playwright launch then still asked `clients2.google.com` for the time, over plain HTTP, so the gateway saw it. Managed policies fix this, because they apply however Chromium is started: no network time, no component updates, no metrics.
- **Some HTTPS calls never reach the gateway.** A plain `chromium --screenshot` also tried `accounts.google.com` (account lookup), `redirector.gvt1.com` (a spell-check dictionary) and `www.google.com` (search). Chromium doesn't trust the sandbox's certificate, so these fail at the handshake. The hooks never saw them, so the egress log can't show them.
- **Sign-in, spell check, search and prediction are now off by policy.** The account lookup ignores the sign-in policy, so `--gaia-url=http://127.0.0.1:9` sends it to a closed local port.
- **The build now refuses an image that calls out.** It launches Chromium both ways and reads Chromium's own net log. It fails unless WebGL reports llvmpipe and no host beyond loopback appears. It refused an image once, over `accounts.google.com`, before the `--gaia-url` fix.

For agents:

- **The environment note:** `environment.ts` adds a line when `/usr/bin/chromium` exists. It says how to launch Chromium with playwright-core, to wait about 2 s after a change, to serve pages over http, to save screenshots under `/workspace` and read them, and not to install other browsers.
- **Environment variables for pi:** the sandbox library gives pi `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD`, `PUPPETEER_SKIP_DOWNLOAD`, `PUPPETEER_EXECUTABLE_PATH` and `CHROME_PATH`. An `npm install puppeteer` then fetches no 336 MB Chrome, which is what stalled an agent's network on 27 Nov. These take effect after the next daemon restart. The image and the note apply to new agents straight away.

Checked in a Sealed sandbox on the final image, with a small three.js page:

- **The zen-temple checker** (a three.js page check run with playwright-core) passed in 42 s with no errors, with WebGL on llvmpipe.
- **A plain `chromium --screenshot`** drew the scene. Known quirk: `--window-size` gives the page a shorter viewport, so the bottom of the image is blank. Playwright sets the viewport exactly.
- **The environment note** showed the browser line.
- **Network:** the egress log recorded 0 requests, and Chromium's net log showed no host beyond loopback.

Not done: no agent has used the browser on this image yet. A zen-temple build task was written as the test for that.

## Parallel agents: timeouts, a 64 MiB cap, and slots that need no choosing (2026-12-05)

Two agents ran at once on the development daemon (a6fa5b, the zen temple; 432312, passport stamps from five
photos) against Qwen4 on one slot. Both kept failing with `Request timed out.: read ETIMEDOUT`
about every 77 s, and the passport agent compacted at about 45k tokens, far below pi's 229k threshold.
There were three separate causes.

### 1. Queued model calls died at 74 s: a keepalive patch

- **Cause.** Gondolin 0.14.0's userspace TCP (`qemu/network-stack.js`, `handleTCP`) ACKs only
  segments that carry data. A Linux keepalive probe is a bare ACK one sequence number back, so it
  goes unanswered. Guest Node 24.22 (libuv 1.52) turns keepalive on for every fetch socket: after
  60 s with nothing received it sends 10 probes 1 s apart, then the guest kernel drops the connection.
- **Why only the waiting agent.** llama-server's SSE ping (`--sse-ping-interval`, 30 s) goes only to
  the request a slot is serving. A request waiting for the slot gets nothing at all.
- **Fix.** A patch, loaded with the sandbox library, runs Gondolin's handler and then ACKs a
  bare, empty ACK at `myAck - 1`, as a real TCP peer would. It refuses to load on any Gondolin
  other than 0.14.0.
- **Test.** The keepalive test uses a stub upstream that stays silent. Patched, a 110 s call
  succeeds after 1 probe is answered. Unpatched (`--unpatched`), it dies at 74.2 s with
  `read ETIMEDOUT`. A 45 s call works either way.
- **To report upstream:** "network-stack handleTCP never answers TCP keepalive probes (zero-length
  ACK, seq = rcv_nxt - 1), so guest sockets with SO_KEEPALIVE die after idle + probes".

### 2. 413 at 64 MiB compacted a session early: `MODEL_BODY_MAX` and the guest image profile

- **The error.** The passport agent got `413 Payload Too Large: request body exceeds 67108864 bytes`,
  Gondolin's default `maxHttpBodyBytes`. pi's overflow rule treats any 413 as a full context
  (`/^413/` in `utils/overflow.js`), so it compacted.
- **Why the body was so big.** pi re-sends every image in the history on every turn. By then the
  agent had read 28 images. pi's default profile keeps up to 2000 px and 4.5 MiB of base64 per image.
- **The model server's own ceiling.** Bisected: llama-server b12973 accepts 104,857,599 bytes and
  answers 413 to 104,857,600. That is cpp-httplib's 100 MiB default (0.69.0 bundled), with no flag.
  A gateway cap above it only moves the 413 downstream.
- **What the model uses per image.** About one token per 32×32 px, capped near 4,000 tokens
  (~4.2 MP):

  | image | tokens |
  |---|---:|
  | 768×480 | 362 |
  | 1280×800 | 1,002 |
  | 2000×1250 | 2,420 |
  | 2560×1600 | 4,002 |
  | 3200×2000 | 4,002 |

  pi's 2000 px limit already fits under that cap. The waste was bytes, not pixels.
- **Changes.**
  - `MODEL_BODY_MAX` = 96 MiB. It sits under llama-server's 100 MiB because the gateway
    re-serialises each body and adds `id_slot`.
  - `GUEST_IMAGE_RESIZE` is written into the guest's `models.json` entry when the host entry sets
    none: 2000 px, 1.5 MiB, JPEG q80.
  - pi's own resizer on the passport run's 26 images: 61.2 MiB with the defaults, 12.0 MiB with
    the profile. Pixel sizes are the same, so the token cost is the same.
  - At 1.5 MiB an image, the cap holds 64 images, ~155–250k tokens' worth. The context and the
    byte cap now run out at about the same point.
- **The body-cap test.**
  - Bodies of 12, 48 and 90 MiB pass. 90 MiB crosses the VM in 0.5–0.8 s.
  - A 97 MiB body gets 413 at the gateway, and nothing reaches upstream.
  - The daemon's RSS grows by about 0.75 GB for a 90 MiB call (Gondolin's buffer, the text, the
    parsed JSON and the re-serialised body).
  - Gondolin has no limit on concurrent requests, so a hostile guest can still hold several of
    these at once. The cap bounds each request, not the total. This is the same class of risk as
    with the 64 MiB default, now 1.5x larger per request.
- **How others do it** (sourced survey, 2026-12-05):
  - **Hosted APIs** cap a request at 100–512 MB: Gemini 100 MB inline, Anthropic 128 MB, OpenAI
    512 MB. Most return 413.
  - **Self-hosted servers:** vLLM's Rust frontend 32 MiB, llama-server 100 MiB, and no cap in
    vLLM's Python frontend, Ollama's chat routes or SGLang.
  - **Agents** resize images to ~2000 px and 4.5–5 MB. Claude Code and OpenCode drop old or
    oversized images when a request won't fit. Codex, Aider and pi re-send them all.
  - So an image-pruning step in the kit would be the next lever.
- **Check.** A guest pi in a real sandbox read a 3000×3625, 4.7 MB PNG and attached it as
  1655×2000 JPEG, 0.56 MiB. Guest pi 1.5.2 accepts the profile (`--list-models`).

### 3. One slot for two agents: 8 slots sharing one pool, by default

- **What happened.** With `-np 1` the agents queued behind each other. The 8 GiB host prompt cache
  held only one ~4 GB conversation, so each switch re-read the other conversation from scratch.
  a6fa5b re-read 82k tokens in 143 s. Over 41 minutes, 12 went to prefill.
- **Why it can't be fully dynamic.** llama-server fixes its slots when it starts. But this build
  has a shared pool: `--kv-unified` plus `--kv-unified-per-slot`. With it, the slot count stops
  being a memory decision.
- **Measured on Qwen4, 2026-12-05:**

  | layout | footprint |
  |---|---:|
  | 1 slot × 262k | 8.2 GB |
  | 4 slots sharing 524k | 15 GB |
  | 8 slots sharing 524k | 16 GB |
  | 16 slots sharing 524k | Metal out of memory at warmup |

- **Shared pool (2 slots, small pool on purpose):**
  - No slot reused another's cache: an identical prompt sent to slot 1 was re-read in full. This
    keeps THREAT-MODEL I7 closed with `--cache-ram 0`.
  - Each slot kept its own cache while the other worked.
  - A request over the per-slot cap gets llama-server's "exceeds the available context size",
    which pi already compacts on.
  - A full pool purges a slot's cache and re-reads it. Nothing fails.
- **Neighbour cost:** none measured. Slot 1's decode beside a 60k-token slot 0 was 50–57 tok/s
  shared and 49–61 split (alone: 49–50).
- **The launch script.**
  - Adds `POOL=N`: one shared pool for `$SLOTS` slots, each capped at `$CTX`.
  - qwen4 now defaults to `SLOTS_DEF=8, POOL_X_DEF=2`: `-c 524288 -np 8 --kv-unified
    --kv-unified-per-slot 262144 --cache-ram 0`.
  - `SLOTS=1` restores the old server, and `SLOTS=N` without `POOL` keeps split slots.
  - The daemon's own Start button gets the new layout with no change. The model-server manager now
    reports the per-slot context of an adopted server instead of the whole pool.
- **End to end** (separate test daemon on :4791, model on :8098):
  - Two image agents ran at once on slots 0 and 1, both launched within 0.1 ms.
  - Follow-up turns re-read 14–61 tokens.
  - No notices, cancellations or purges.
- **Sub-agents:** pinning is per sandbox today, so a sub-agent in the same sandbox would share its
  parent's slot and evict it. pi can send `x-session-affinity` (`compat.sendSessionAffinityHeaders`).
  The gateway could pin by sandbox + session instead, with up to 8 slots to go round.

## A smaller composer (2026-12-07)

Asked for by the user: fewer options in the composer, approvals on Auto, network icons that say
something, and a folder that takes one click.

- **Composer:** three controls, down from five: the network mode, the folder, and one settings
  button. Thinking, approvals and the name sit behind the settings button; a dot on it says a
  setting is off its default. The same thinking and approvals controls are in the agent's sidebar
  under **How it works**.
- **Approvals default to Auto**, in the page and in `newSandbox()` (so the command line too). A browser
  that chose Ask first before keeps it. Agents restored from disk keep what they had.
- **Network icons:** a green closed lock (Sealed), a blue filter (Gated), an orange globe (Open):
  `netIcon()`. The seal ring still shows the agent's state.
- **Folder:** the chip opens a menu with recent folders (one click), **Choose a folder…**, and a
  path box. The chooser is `POST /api/pick-folder`, which runs a small JavaScript-for-Automation script. A plain
  AppleScript `choose folder` opened behind the browser, with or without `activate` (macOS does not
  let a background process take the front); an `NSOpenPanel` at the floating window level opens on
  top (checked in the window list: layer 8, first from the front) and needs no permission.
- **Thinking levels are Off, Quick, Standard and Max.** Max (`xhigh`) is new and Extended (`high`)
  is gone from the page, at the user's request: for Qwen4, Extended was Standard's effort with a
  larger budget. The API and the command line still accept `high`, which two scripts use. pi accepts
  `xhigh` at start and on a change (checked on a sandbox with no model running). It reaches Qwen4's
  template as `xhigh` through the entry's `thinkingLevelMap`; pi 1.5.2 gives it the same per-turn
  budget as `high`. Not yet checked against a running model.
- **Launchpad:** the heading is one of 48 lines, never the same twice running, and the mark's sun
  rises over the line and drifts (off with reduced motion).
