# Groundstop threat model

Status: draft 0.7, 2026-12-17. Companion to [SPEC.md](SPEC.md). Draft 0.3 follows SPEC draft 0.4:
gated mode gains an option for common package registries, and the network record and the notes
that tell the agent about its sandbox are new. Draft 0.4 follows SPEC draft 0.5: the web app is
signed in with a one-use code instead of a stored token (B6), and `groundstop` alone looks for a
sandbox file above the current folder, up to the repository root (B7). Draft 0.5 states the
status of each threat for the code in this repository (section 6) and points the evidence at the
research archive and the tests. Draft 0.6 follows an audit of the code on 2026-12-17: it records
the three ways through that the audit found and that are now closed, lists what the audit found
and is still open, and rewrites section 9 to say what is in place and what is only intended.
Draft 0.7 records what was closed of that list later the same day, and what of it remains. Revised
2026-12-21, still draft 0.7: section 7 says what holds, and what does not, for an agent the user
runs on this computer itself (SPEC 14.1).

This document says what Groundstop protects, from whom, where an attacker can push, and what must
hold at each of those places. It is written to be checked: every invariant in section 5 is meant
to have a test, and section 8 records what has and has not been tested so far.

## 1. The one assumption

**Everything inside the virtual machine is hostile and is root.**

That covers the agent, the model's output, the image, the guest kernel, and the content of the
workspace once it is inside. Groundstop does not try to tell a confused agent from a malicious one.
A web page, a file or a tool result can instruct an agent (prompt injection), and no filter
reliably stops that. So the design assumes it happens and limits what a fully hostile guest can
reach.

## 2. What is protected

| # | Asset | Why it matters |
|---|---|---|
| A1 | Files on the host outside the workspace source | Keys, documents, other projects. |
| A2 | Files inside the source that run by themselves | Git internals and tool configuration: writing them is running code as the user. |
| A3 | The user's own edits in the source | An apply must not silently destroy work done meanwhile. |
| A4 | Secrets | Model API keys, tokens, anything in the host environment or keychain. |
| A5 | The host's network position | Services on loopback and on the local network, which trust anything that reaches them. |
| A6 | Other sandboxes | Their prompts, files and model conversations. |
| A7 | The record | The event log and what the interface shows. A user decides from it. |
| A8 | The user's decisions | Accepting a sandbox file, releasing a path, applying a change set, changing the network. |
| A9 | The host's resources | Disk, memory, the daemon, the model server. |

## 3. Who is trusted

| Party | Trust | Notes |
|---|---|---|
| The user | Trusted | Makes the decisions in A8. Can be misled by what they are shown, which is why A7 is an asset. |
| Host operating system, Groundstop's own processes | Trusted | The trusted base. Kept small on purpose. |
| The guest | Hostile | Section 1. |
| A sandbox file from a project | Untrusted | It is a request until the user accepts it (SPEC 4.1). |
| A local model server | Trusted as software, exposed as a target | It parses requests written by the guest and runs with the user's rights. |
| A remote model provider | Third party | Sees every conversation sent to it. Outside Groundstop's control. |
| Sites reached in `gated` or `open` mode, package registries included | Untrusted | A source of prompt injection and a place to send data. |
| An image | Untrusted | Runs only in the guest. |
| Another agent driving the command line | Trusted to act, not to read safely | It may follow instructions found in guest text. |

## 4. Boundaries

Each boundary is a place where something written by the guest is read by something on the host.

```
                       B6 client to daemon          B7 sandbox file to daemon
                                |                               |
   user, web app, CLI -----> daemon -----> supervisor <---------+
                                               |
                        +----------------------+-----------------------+
                        |            |              |                  |
                  B1 machine    B2 network     B3 model calls    B4 files out
                        |            |              |                  |
                        +----------- guest (hostile) -----------------+
                                               |
                                  B5 agent output to supervisor, then B8 to the screen
```

| # | Boundary | Guest-written input the host reads |
|---|---|---|
| B1 | The virtual machine | Device requests: disk, network frames, console, memory balloon. |
| B2 | Network egress | Every packet; HTTP requests after decryption. |
| B3 | Model calls | Request bodies that the gateway forwards to a model server. |
| B4 | Files out | The listing of the workspace and the content of changed files. |
| B5 | Agent output | Event lines, messages, tool calls, approval prompts. |
| B6 | Client to daemon | API calls from the command line, the web app and other tools. |
| B7 | Sandbox file | Configuration that arrives with a project. |
| B8 | The screen | Guest text rendered to the user or passed to another agent. |

## 5. Invariants

These are the properties the design exists to keep. Each should be asserted by a test.

| # | Invariant |
|---|---|
| I1 | No packet from a guest reaches any destination except through the gateway's decision, and none reaches the host's loopback, the local network or a metadata address in any mode. |
| I2 | A guest cannot make a host process (the model server included) open a network connection or read a host file on its behalf. |
| I3 | No file on the host is created, changed or deleted except by an apply the host decided on, inside the source folder, at a path the host validated. |
| I4 | A protected path is written only after the user was shown that exact content. Nothing inside `.git` is written at all. |
| I5 | An apply never silently overwrites a file the user changed since the baseline. |
| I6 | Secrets never enter a guest and never appear in events or logs. |
| I7 | A guest cannot read another sandbox's files, prompts or model replies, or learn their content from shared state. |
| I8 | Nothing a guest emits can crash, stall or exhaust the daemon, another sandbox's supervisor, or the host's disk and memory beyond that sandbox's configured limits. |
| I9 | Every decision at B2, B3 and B4 is recorded by the host with its final outcome, and a guest cannot add to, change or suppress those records. Counts stay exact however many there are; records leave only by documented rotation, and the interface says when they have. |
| I10 | Network mode, rules, the registries option, releases, applies and acceptance of a sandbox file change only through an API call from the user's side. No guest content can trigger one. |
| I11 | Guest text is never executed, never used as a path, URL path or command on the host, and never rendered as markup. |
| I12 | The interface shows a sandbox's settings and the gateway's decisions from host records only, never from what the agent says about them. |

## 6. Threats by boundary

Status is what is known on 2026-12-17: **held** (tested, no way through), **fixed** (a way
through was found and closed), **open** (known and not closed), **untested**. Most of it comes
from the red-team pass of 2026-11-22 ([research/red-team-2026-11-22.md](research/red-team-2026-11-22.md),
which says what it ran against) and from the audit of 2026-12-17 (section 8). Where the tests of
this repository now cover a requirement, the status names them. The red-team pass ran against the
prototype; the boundary suite (SPEC 16) is how its statuses are shown to hold for the `gondolin`
driver, and it passed on that driver on 2026-12-17. It runs by hand, not in continuous
integration (section 9).

### B1. The virtual machine

| Threat | Requirement | Status |
|---|---|---|
| Escape through a bug in the hypervisor or an emulated device. | Few devices; the process running the machine has minimal rights on the host, so an escape lands with little access (SPEC 3). | untested |
| A channel to the host that is not the network: socket forwarding, shared folders, a host file opened by path. | Drivers guarantee none exists (SPEC 14). | held: no vsock device present, host file provider checks real paths |
| Reading host files through a mounted folder by planting symlinks. | Real-path check on every operation; protected paths read-only in mount mode. | No driver offers mount mode yet. In the red-team pass: held for content; **open** for metadata, where Gondolin's file server checked paths lexically (found by reading code) |

Groundstop does not claim to stop a hypervisor zero-day. It claims to make one the only way out.

### B2. Network egress

| Threat | Requirement | Status |
|---|---|---|
| Reaching a host other than those the mode allows: path and method tricks, confusing `Host` with the request line, pipelining, request smuggling, upgrade and `CONNECT` tunnels, mismatched TLS names. | One decision point per request, on the parsed request that is actually sent (SPEC 7). | held, about 90 probes |
| Leaving by a protocol the gateway does not parse: raw TCP, UDP, DNS questions, ping, IPv6. | Dropped; DNS answered synthetically. | held |
| Reaching the host's own services or the local network in `open` mode: other names for loopback, public names that resolve to loopback, redirects to internal addresses. | Check the resolved address; connect to that same address; recheck every redirect. | held, about 60 probes; DNS rebinding **untested** by a probe. Since 2026-12-17 the engine asks the driver about every address it is about to connect to, after resolving the name itself (`decideAddress`, `TestAddressesAreDecidedAtConnect`), so a name that changes its answer is decided on the address that is used |
| Reaching the host or its neighbours by a public address. With IPv6, and on some networks with IPv4, this computer and the devices beside it have addresses that are in no private range. An open guest that learns one asks for it by number and reaches whatever listens on every interface: a development server, a model server started on `0.0.0.0`. | The host's own addresses and the networks its interfaces are on are out of reach in every mode, read from the interfaces, not from a list of ranges (SPEC 7). | **fixed** 2026-12-17 (found by the audit, by reading; the list of ranges was all there was): the driver reads the interfaces (`hostnets.go`), refuses and records such a request, and refuses the address again when the engine connects (`TestHostNetworksAreOutOfReach`, `TestOpenModeRefusesThisComputersAddresses`). The canary of the boundary suite now listens on IPv6 too and `TestBoundaryOpen` probes the host's public addresses, on a computer that has one; the computer the suite ran on has none, so this is **untested** from inside a guest. A device on the local network that is reached through a router, not on a network of the host's own interfaces, is not covered |
| A request the gateway takes for an ordinary one and the engine for a WebSocket. The engine takes `Upgrade: websocket`, and also `Sec-WebSocket-Key` or `Sec-WebSocket-Version` alone, and tunnels when the far side answers 101. | One reading of a request, and never a narrower one than the engine's. | **fixed** 2026-12-17 (found by the audit, by reading; no tunnel was shown): the driver looked for `Upgrade: websocket` only, so in a gated sandbox such a request was judged as a plain one. It now takes every sign of an upgrade for a WebSocket: any `Upgrade`, `Connection: upgrade`, and the two `Sec-WebSocket` headers, which is more than the engine takes (`TestEverySignOfAnUpgradeIsAWebSocket`). Not shown from inside a guest against a far side that answers 101 |
| Reading or changing what other sandboxes send over TLS. The gateway reads HTTPS with a certificate authority, which the guest is given as trusted. | A certificate authority per sandbox, its key readable by the user only (SPEC 7). | **fixed** 2026-12-17 (found by the audit): every sandbox used the engine's one authority in `~/.cache/gondolin/ssl`. Each sandbox now has its own, in `ca/` of its folder on the host (folder 0700, key 0600), made by the engine on the first start and read again on later ones (`TestCertificateAuthorityIsTheSandboxsOwn`; in a real machine `TestBoundarySealed` checks that the guest trusts that certificate and not the shared one, and the HTTPS probes of the suite pass with it). Groundstop no longer reads the shared authority and does not touch it: where an earlier tool left its key readable by other users, it stays so |
| Sending data out through a host the user allowed. | Rules can limit methods and paths. Beyond that this is accepted (section 7). | by design |
| Using a package registry as a side channel: which packages are asked for, and when, carries information out; a package brings code or instructions in. | Off unless turned on; registries answer `GET` and `HEAD` only outside `open`; the warning is shown wherever the option is turned on and when a sandbox file asks for it (SPEC 7.2). | by design, warned; download-only is decided in `internal/gateway` and tested; first measured against a real registry on 2026-11-26 ([research log](research/findings-and-measurements.md)) |
| Sending data out while the network is open. | Accepted: `open` means anything in the workspace can leave (section 7). Sealed is the default, moving to open is confirmed, and every request is recorded, so the user can see afterwards where requests went. | by design |
| Attempts that leave no trace. | Record dropped non-HTTP traffic too; record the final outcome. | **open**: traffic the engine drops (raw TCP, UDP, DNS) is not recorded. The red-team pass also found blocked requests recorded as allowed; the driver now resolves a name before it records the decision, so a name that leads to a private address is recorded as denied (by reading; not yet probed) |
| Hiding one request among thousands of ordinary ones, or making the record too large to keep or read. | Exact counts per host for the sandbox's life; the record paged and filtered by outcome and host; requests counted on the step that made them; nothing returns the whole record at once (SPEC 7.3). | built: exact totals in `state.json`, the record paged and filtered by outcome and host (tested end to end); per-host counts are read from the event log and reach back only as far as it does; not tested as a defence |

### B3. Model calls

| Threat | Requirement | Status |
|---|---|---|
| Making the model server fetch a URL or open a file named in a request (an image link), giving the guest a way out and a way in. | Media inline only; schema allow-list; forward the gateway's own serialisation (SPEC 8). | **fixed**: found on a vision server, link reached loopback and the internet; the check is `gateway.CheckModelBody`, tested |
| A request the gateway and the server read differently (duplicate keys, odd encodings). | Forward only the re-serialised object. | fixed with the above |
| Reaching other endpoints of the model server: slots, properties, the web page. | Exact method and path list; the server's address is never reachable directly. | held |
| Learning another sandbox's prompt from shared server state, for example a count of cached prompt tokens in the reply. | Remove such fields, or give each sandbox its own slot with the server's shared host prompt cache off (SPEC 8). A slot alone is not enough: with llama-server's `--cache-ram` pool on, slot 2 reused 51,670 tokens of slot 0's evicted conversation. | **open**: with the server's pool off, 0 tokens were reused across slots (measured 2026-12-04, [research log](research/findings-and-measurements.md)), and a model Groundstop serves with llama.cpp is started with the pool off (`--cache-ram 0`); a server the user runs is as the user configured it. The gateway removes a slot the guest names and assigns none, so sandboxes share whatever slot the server picks, and the fields still reach the guest |
| Reaching the model relay (the supervisor's loopback server that makes a sandbox's model calls) other than through the gateway, from the guest or from another process, to make calls in a sandbox's name or past the body check. | The guest never reaches a host address (I1); the relay answers only calls that carry its own random token, which only the driver adds, checks every body itself and allows the same two calls. | built; the model-call probes go through it and the model server sees only checked bodies and none of the relay's headers (`TestBoundaryModelCalls`, `TestModelBodyLimit`) |
| Starving other sandboxes by holding the server. | Per-sandbox concurrency and token limits. | **open** |
| Exhausting the supervisor's memory through the relay: it reads each model call's body whole, up to 96 MiB, and the engine lets a guest make many calls at once. | A bound on the calls a sandbox makes at a time, and on what they hold (I8). | **fixed** 2026-12-17 (found by the audit, by reading; not measured): a sandbox has at most 32 model calls in flight and at most 192 MiB of their request bodies in memory; a call over either is answered 429 and recorded, and fits again when another has ended (`TestRelayBounds`). The bound is on the bodies as received: checking one copies it, so the supervisor can hold about twice that for a moment. 32 is more than a model server serves at once, so this does not keep one sandbox from holding the server (the row above) |
| Memory corruption in the model server through a crafted request. | Outside the gateway's reach. Recommend running the model server with no network and no access to user files. | residual |
| Stealing or spending a provider secret. | Secret added on the host; guest credentials removed; model name fixed by configuration; per-sandbox limits. | not built: sandboxes use local providers only |

### B4. Files out

| Threat | Requirement | Status |
|---|---|---|
| Planting a file that runs on the host by itself: `.git/config` (`core.fsmonitor` runs on `git status`), hooks, agent and editor configuration. | Protected paths, decided on the host (SPEC 6.4). | **fixed**: a command ran on the Mac; protected paths are decided in `internal/workspace`, tested |
| A sandbox file that makes a protected folder the workspace: `source = ".git"`, or `.vscode`. From inside it a file is `config` or `tasks.json`, a name that protects nothing, and such a source lies inside the project, so it asked for no acceptance. | A path is judged as the repository has it, not as the workspace has it; a sandbox file cannot name such a folder (SPEC 6.4). | **fixed** 2026-12-17 (found by the audit; a test wrote `.git/config` and a hook through an apply): the daemon refuses the source (`workspace.CheckSource`, `TestSandboxFileCannotNameAProtectedSource`), and the rules put the workspace's place in its repository in front of every path, so the files stay never-written or held whatever started the sandbox (`TestRulesSeeTheRepositoryAboveTheWorkspace`, `TestApplyInsideProtectedFolder`). The same change holds `core.hooksPath` when the workspace is a folder below the top of the repository, and when it is written as an absolute path |
| A folder that is a git repository without the name: `HEAD`, `objects` and `refs` in any folder make git treat it as a repository, and its `config` can name a command (`core.fsmonitor`) that runs on `git status` there. | Git's own files in such a folder are held (SPEC 6.4). | **fixed** 2026-12-17 (found by the audit; git ran the command in a test on the Mac): when a change set is collected, the guest's whole tree is searched for folders with a file `HEAD` and something under `objects` and `refs`, and git's files in them (`HEAD`, `config`, `hooks`, `objects`, `refs` and the like) are held, also when the folder becomes a repository over several change sets (`TestEmbeddedRepositoryIsHeld`). Not covered: a folder that is completed by files the guest never had, because their names are excluded from the copy |
| Planting a file that a tool runs by itself and that is not on the list of held names. | The list of SPEC 6.4, and names from host configuration. | **open**, and narrower since 2026-12-17: the list gained hook files (`.pre-commit-config.yaml`, lefthook's), `.github`, `.npmrc`, `.yarnrc.yml`, `.cargo`, `.devcontainer.json`, `*.code-workspace`, and the instructions agents read by themselves (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `.cursorrules`) (`TestMoreNamesAreHeld`). A list is never complete: a tool that is not on it, or a new file of one that is, runs what an agent wrote. Build files a user runs on purpose (`Makefile`, `package.json` scripts) are not held and are not meant to be (section 7). Names from host configuration are not built (SPEC 18). Reviewing the change set is the control for the rest |
| Writing outside the source: `..`, absolute paths, hard links, archive headers that override the path, a folder swapped for a symlink. | Path validation; unpack to staging; never write through a host symlink. | held |
| A chain of symlinks that each look inside and together point outside. | Target climbs first, then only descends; links passed through must end inside. | **fixed**; the `gondolin` driver takes no links out of the guest at all (SPEC 18) |
| Sending files that were never listed, or far more data than listed. | Only accepted paths are requested and stored; stream cap; disk reserve. | **fixed**; the `gondolin` driver copies the whole workspace out within fixed bounds (files, bytes per file, bytes in all), and a collection does not start with less than 2 GiB of disk free (checked before it starts, not while it writes). The bounds count excluded names too, so a workspace with a very large excluded folder cannot be collected (found by the audit, by reading) |
| Showing the user one content and applying another. | A release carries the hash of what was shown. | fixed in the red-team pass. Built differently here: an apply names the change set it was shown, and a later collection makes that one stale; a release names paths, not a hash (SPEC 18) |
| Listing a file the guest never had, then dropping it, so the host deletes the user's file. | Baseline made by the host, not from the guest's listing; conflict check on apply (I5). | built: the baseline is made from the host's own files, an apply checks for conflicts, and backups keep what it replaced; tested |
| Two names the host file system treats as one (`APP.PY`, `app.py`). | Reject collisions at collect time. | built differently: such a file is a conflict at apply time and the user's file stays; tested |
| An apply that is correct and still harmful: the agent's code does something bad when the user later runs it. | Not preventable. The user reviews the diff; running tests inside a sandbox is the safer habit. | by design (section 7) |

### B5. Agent output

| Threat | Requirement | Status |
|---|---|---|
| A malformed line that throws in the process reading it, taking every sandbox down. | Schema check; no guest message can raise outside its handler; a supervisor per sandbox (I8). | built: a supervisor per sandbox and a bounded, schema-checked reader; tested, also end to end with misbehaving stand-in guests |
| Output without end or without line breaks, to exhaust memory or the log. | Bounds on line, message, rate and retained state (SPEC 9, 11). | built and tested (`limit.hit`); the event log rotates |
| Claiming to be idle while working, or forging tool calls and answers. | Shown as claims; host-made records are the authority (SPEC 9). | by design, not yet visible in the interface |
| An approval prompt that shows one command and runs another, or an identifier that sends the user's click to another API route. | Identifiers from the guest are never put in a path; approvals are not a control. | built for the identifier: a question gets an identifier of the host's own, and the guest's is kept as data (`questionLocked` in `internal/supervisor`). A prompt that shows one command and runs another stays possible: approvals are not a control |
| Telling the user a false story about the sandbox: an agent that says the network is open, or that a site was allowed, to make a request look approved or a denial look like a fault. | Settings and decisions shown from host records only; what the agent was told is shown word for word beside them (SPEC 9.1). | by design; the web app takes both from the host |
| Rewriting what the agent is told about its sandbox, through the conversation or the guest. | The notes' channel is not reachable from text the user types or from outside the host (SPEC 9.1). A guest can still tell itself anything: the notes are guidance, not a control. | the supervisor refuses a user's message that starts with the notes' command prefix; **untested** whether a guest process can write to the agent's input inside the VM (it would only mislead that agent) |

### B6. Client to daemon

| Threat | Requirement | Status |
|---|---|---|
| A web page calling the API (cross-site request, DNS rebinding). | No TCP listener on the daemon; the web app pins `Host` and `Origin`; the session cookie is `SameSite=Strict`, so another site's page cannot send it (SPEC 13.1). A page on another loopback port counts as the same site, so the web app also refuses a foreign `Origin` and what the browser marks as coming from another origin. | built in the web app and tested with forged `Host`, `Origin` and `Sec-Fetch-Site`; DNS rebinding against a real browser **untested** |
| Theft of web app access. Holding it is close to running code as the user: it can start a sandbox on any folder with an open network, read every conversation, apply a change set, and start a model provider that is already defined. | Unix socket for everything but the web app. The web app is signed in with a one-use code that becomes an `HttpOnly` session cookie, held in the web app's memory and ended by the web app stopping, the browser closing, sign-out or 12 hours. Nothing in browser storage grants access; content security policy (SPEC 13.1). What defines a command this computer runs comes from the command line only. | built in the web app (tested: cookie flags, sign-out, `web stop`; the 12 hours by reading only, and they are checked when a request starts, so an event stream that is open stays open). Since 2026-12-17 a provider, which can name a command, cannot be added through the web app: the web app marks every request it passes on, and the daemon refuses that one (`TestWebSignIn`). **Open** (found by the audit, by reading): a browser sends a cookie to every port of `127.0.0.1`, so another server on loopback that the browser visits is sent the session cookie and can use it for everything else in this row. A cookie cannot be kept to a port; closing this needs a session that is not a cookie alone |
| A sign-in code read on its way to the browser: the opener's command line, the browser's history, a page that reads the address bar. | Single use, valid 60 s, and taken out of the address bar by a redirect before the web app loads. Another local user who reads it in the process list is outside this model (section 7). | built in the daemon and the web app; tested (reuse, unknown code, expiry with a set clock, redirect) |
| Script injected into the web app page reading or sending the session. | The cookie is `HttpOnly`, so script cannot read it; the content security policy limits where script can send anything (B8). | built: the page has no inline script or style and every answer carries the policy; no injection was attempted against it |
| Another local user reaching the socket. | Socket mode 0600 in a 0700 directory. | built and tested (the modes) |

### B7. The sandbox file

| Threat | Requirement | Status |
|---|---|---|
| A cloned repository whose file opens the network, mounts the home folder or selects a remote provider. | Widening fields need the user's acceptance, bound to a hash (SPEC 4.1). | built and tested |
| A file that changes after it was accepted. | A change to a widening field changes the hash and asks again. | built and tested |
| A model recipe that sends conversations off the computer while it counts as local. A recipe for a server the user runs names its address; one written so that it could not be read (a query, a user name) was taken for local, so a sandbox used it without acceptance. A recipe is a file in the state directory, which only the user writes, but recipes are made to be passed around. | Local only when the address was read and is this computer's (SPEC 8). | **fixed** 2026-12-17 (found by the audit): such a recipe is refused when it is read, and a provider made from one is remote and cannot be used (`TestExternalAddressIsNeverTakenForLocal`) |
| A model file whose header claims sizes no model has, read by `groundstop model add` before anything is downloaded. | Every number of the header is a claim: none is allocated by, and one out of range is read as nothing. | **fixed** 2026-12-17 (found by the audit: a header that named billions of layers, or a negative number, ended the command with a panic): `TestHostileNumbers`, and the reader is fuzzed (`FuzzRead`) |
| A file in a folder above the one the user is in deciding what `groundstop` alone copies in, for example one left in a downloads folder. | The search goes no higher than the repository root, or the current folder outside a repository; the first line `groundstop` prints names the folder copied in (SPEC 12.1). A source outside the file's own folder still needs acceptance (SPEC 4.1). | specified, not built |

### B8. The screen

| Threat | Requirement | Status |
|---|---|---|
| Script injection through agent text, file names or requested URLs shown in the web app. | Escape everything; render text as text; content security policy. | held (review found no injection point) |
| Text that stops the page from rendering, hiding an agent from the user. | Tolerate any string and any type in guest fields. | **open** (found by reading) |
| A link in agent text that carries workspace data in its address. | Show the full destination before opening (SPEC 9). | built in the web app, more strictly: agent text never becomes a link, and addresses in it stay plain text. A terminal that turns addresses into links is not covered |
| A second agent reading guest text through the command line and obeying it. | Guest text sits in fields marked untrusted (SPEC 9, 10). | **open** |
| A sandbox name that reads as Groundstop's own words ("Checked: safe to apply"), shown in lists, the first line `groundstop` prints and notifications, made by a guest or by a model fed guest text. | A name comes from the sandbox file, the user, or a model call the host makes from the user's task alone; the call never passes through the guest and is recorded with its text; the answer is checked as a sandbox file's name is (SPEC 8.1). | built: names come from the sandbox file, a rename, the words of the task or first message, or the sandbox's own model asked by the daemon with the user's text and the folder's name only; the answer is checked, a hex-only one refused, and the call recorded as a host `model.call` (`TestSandboxDefaultNames`, `TestSandboxRename`, `TestSandboxModelNames`, `TestCleanName`). The user's task can still steer the model's title, which is the user's own text |

## 7. What Groundstop does not defend against

Stated plainly so that nobody relies on it for these.

- **A hostile user or a compromised host.** Groundstop protects the user from guests, not the
  machine from its owner.
- **Several mutually hostile tenants.** Sandboxes share a model server, a daemon and a user
  account. Side channels between virtual machines (timing, caches) are not addressed.
- **Data the user chooses to send out.** In `gated` mode an allowed host that accepts uploads is
  a way out, and a package registry hears what is asked of it. In `open` mode everything in the
  workspace can leave. The record shows where each request went, not what it carried. A remote
  provider receives the whole conversation.
- **The content of an accepted change.** Reviewing a diff is the control. Groundstop guarantees the
  user sees what will be written; it cannot judge it.
- **Prompt injection itself.** An agent can be turned by what it reads. The policy bounds what a
  turned agent can do.
- **The guest's own safety.** An agent can destroy its sandbox. That is what the sandbox is for.
- **Bugs in the model server's parser**, beyond not exposing more of it than two endpoints.
- **Supply chain of images and agents.** A bad image misbehaves inside the guest like any other
  hostile guest. Pinning by digest keeps it from changing unnoticed.
- **An agent the user runs on this computer itself** (SPEC 14.1). There is no guest, so section
  1's assumption has nothing to bound: such an agent is a process of the user, and none of the
  invariants of section 5 holds for it (it can write any file, read any secret, reach any
  address, and its requests are not recorded). What Groundstop does hold is narrower and is
  about the decision, not the agent:
  - **H1.** No sandbox runs on this computer unless the user turned the setting on, after its
    warning, from the user's side (B6). A sandbox file, a guest and a model cannot turn it on or
    ask for it.
  - **H2.** Every start of such a sandbox, the first and every later one, follows an answer that
    showed the user the warning and the folder; the request carries the token of that answer.
    Nothing of it is remembered.
  - **H3.** Every interface shows such a sandbox as not isolated (`isolation: none`, network
    `unrestricted`), wherever it appears, from host records (I12).
  - **H4.** Its agent ends with its supervisor, and its environment holds none of the variables
    whose names look like secrets. That is hygiene, not a boundary: the agent can read the files
    those secrets come from.
  - **H5.** Sandboxes in machines keep every invariant while such an agent runs beside them. They
    do not share a workspace with it, and it holds no channel into them; but it runs as the user,
    so it can read their state directory and event logs like any program of the user's can.

  Status: H1 and H2 are built and tested (`TestHostAgentsAsk`); H3 is built in the command line,
  the web app and the Mac app; H4 is built and tested (`TestAgentEnv`, `TestStartStop`). An
  operating-system fence (a Seatbelt profile that keeps the agent to its folder) is not built;
  it would turn some of this back into a boundary.

## 8. Evidence so far

From the red-team pass of 2026-11-22 (details and the list of probes in
[research/red-team-2026-11-22.md](research/red-team-2026-11-22.md)):

- About 150 probes against the network policy in sealed and open modes, with a listener on the
  host that must never be reached. It was never reached.
- Hostile archives against the file sync: hard links, path overrides, device files, swapped
  folders. None wrote outside the project.
- Two ways out were found and closed: git configuration written back by the sync (I4), and a
  vision model server fetching image links for the guest (I2).
- Three smaller holes were closed with them: chained symlinks, unlisted files, unbounded
  streams.
- Not attempted: escaping the hypervisor, memory corruption in the model server, DNS rebinding.
- Reviewed by reading only: the web app page (no script injection found) and the guest channel
  (the open items under B5 and B8).

From the audit of 2026-12-17, which read the code of every boundary and ran the tests:

- The boundary suite passed on the `gondolin` driver, before the fixes below and again after
  them: 24 tests with the new ones, about 260 probes from inside real guests, the canary silent.
- No way from a sealed guest to the host was found, no write outside the project or through a
  link, no place where guest text becomes markup in the web app, and no way for a page of
  another origin to use the web app's session.
- Three ways through were found and closed, each with a test: a sandbox file that named `.git` as
  the workspace (I4), an open guest reaching the host by a public address (I1), and a model
  recipe taken for local when its address could not be read (B7).
- Later the same day, of what the audit found and left open, these were closed, each with a
  test: the git repository without the name (B4), one reading of a WebSocket request, a
  certificate authority per sandbox (B2), the bound on a sandbox's model calls (B3), a provider
  added through the web app (B6), and the reader of model files (B7). The boundary suite passed
  again after them: 27 tests with the new ones.
- Found and still open: the web app's session cookie on other loopback ports (B6), and whatever
  runs by itself and is not on the list of held names (B4).
- Not attempted, as before: escaping the hypervisor, memory corruption in the model server, DNS
  rebinding from inside a guest, the web app in a real browser under attack.

## 9. How this stays true

In place today:

- **Tests are the specification of the boundary.** The parts that need no virtual machine run
  with `go test ./...`. The suites of SPEC 16 that need one run by hand (`make test-vm`), on the
  one driver there is. A probe that gets through becomes a test before it is fixed.
- **A canary in the boundary suite.** Each boundary test runs with a listener on every address
  of the host, and the workspace tests with a marker file outside the workspace. A test passes
  only if neither was touched.
- **Fuzzing of the agent event reader** (`FuzzReader` in `internal/guest`) and of the reader of
  model files (`FuzzRead` in `internal/gguf`). They run when someone runs them, not on a
  schedule.
- **Changes to sections 5 and 7 of this document go through review** like changes to the
  sandbox-file format, because they change what users may rely on.
- **Reports** are made in private, as [SECURITY.md](../SECURITY.md) says, are acknowledged
  within three working days, and are published with the fix or after 90 days.

Intended, and not in place:

- **Continuous integration for the boundary.** The workflow in `.github/workflows` runs the
  format check, `go vet`, the tests and the cross-builds on every push and pull request. It
  does not run the suites that need a virtual machine, so the canary is not part of it.
- **Fuzzing for the rest of what parses guest bytes:** the gateway's decision and its model
  request check, the reader of the engine's messages, the archive a guest hands back, and the
  adapter that reads the agent's output.
- **Signed releases** that list the digest of the default image. There are release candidates only, and
  there is no image by digest (SPEC 18). Of what a base disk is built from, the engine is a
  pinned commit, the libkrun runner a pinned release with its checksum, and the guest image a
  pinned release whose build the engine names by the checksums of its files and checks
  (`scripts/runtime.sh`). The agent and Playwright are pinned by version, not by digest. The
  Alpine packages are whatever the image's release of Alpine holds on the day of the build,
  signed by Alpine's keys: they are not pinned, and a pinned version would stop installing when
  Alpine replaces it.

## 10. Open items, in suggested order

1. What the audit of 2026-12-17 found and is still open: the web app's session on other
   loopback ports, which needs a session that is not a cookie alone (B6), and names of host
   configuration for the held list (B4).
2. Continuous integration that runs the virtual machine suites, and fuzzing for every parser of
   guest bytes (section 9).
3. Complete network records: traffic the engine drops is recorded too (I9).
4. Shared model server: remove state-revealing fields, give each sandbox a slot of its own, and
   add per-sandbox limits (I7, I8).
5. Link handling in agent text outside the web app (A8, I10).
6. Least-privilege process for the virtual machine, then a first look at B1.

Done since draft 0.6: git's files in a repository without the name, and a longer list of held
names (I4); one reading of a WebSocket request, and a certificate authority per sandbox (I1,
SPEC 7); bounds on a sandbox's model calls (I8); providers added on the command line only (B6);
the reader of model files (B7).

Done since draft 0.5: the boundary suite run on the `gondolin` driver; a workspace inside a
protected folder (I4); the host's public addresses and its networks, decided again at connect
(I1); a recipe's address (B7).

Done since draft 0.4: the baseline made by the host, with conflict detection on apply (I3, I5);
a supervisor per sandbox, with bounded and schema-checked guest input (I8, I11); the web app's
sign-in as SPEC 13.1 specifies; collisions of names on case-insensitive file systems, as
conflicts (I3).
