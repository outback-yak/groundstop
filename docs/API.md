# Groundstop API reference

The daemon's API (SPEC section 13) as the command line and the web app use it. HTTP/1.1 and JSON
over the daemon's Unix socket; the web app reaches the same routes under `/api` through its own
server. All routes are under `/v1`. Errors are `{"error": {"code": "...", "message": "..."}}`
with a matching HTTP status. Within `v1`, routes and fields are only added.

This file is the contract between the daemon, the command line and the web app. Where it and the
code disagree, one of them has a bug.

## Sandboxes

| Route | Does |
|---|---|
| `GET /v1/sandboxes` | `{"sandboxes": [Sandbox]}`, oldest first. `?project=<path>` lists one project's, most recently active first. |
| `POST /v1/sandboxes` | Start one. Body `{"path", "task"?, "until"?, "accept"?, "allow_tags"?, "driver"?, "thinking"?, "approval_mode"?, "network"?, "provider"?}`, or `{"scratch": true, …}` instead of `path`: a new, empty folder in the state directory (`scratch/`), named after the task's first words, is the project; it stays when the sandbox is removed, and is then listed by the doctor. `network` is `{"mode"?, "allow"?: [host], "registries"?: bool}`, the network policy the user chose: the sandbox starts with it, it takes the place of the sandbox file's network section (a field left out is the sealed default, not the file's value), and it needs no acceptance (SPEC 4.1). `provider` names the local model provider the user chose: it takes the place of the sandbox file's `model.provider` and needs no acceptance either; 400 `bad_request` for a provider this computer does not have or a remote one. 201 `Sandbox`. 409 `acceptance_required` carries `acceptance: {file, hash, fields: [{field, value, why}]}`. `"driver": "host"` runs the agent on this computer itself, not in a machine (SPEC 14.1): it needs the `host_agents` setting (403 `host_agents_off` without it, 503 `driver_unavailable` when this computer lacks Node.js or the agent), takes no `network` (400), and is answered 409 `host_confirmation_required` until the body carries `"confirm_host": "<token>"` from that answer, which carries `host: {folder, warning, token}` (`folder` is empty with `scratch`). 409 `sandbox_running` when another such agent works in the folder. |
| `GET /v1/sandboxes/{id}` | One `Sandbox`, with `file`, `accepted_hash`, `spec`, `guest_input`. |
| `DELETE /v1/sandboxes/{id}` | Remove a stopped sandbox. 409 `sandbox_running`. |
| `POST /v1/sandboxes/{id}/stop`, `/start` | Stop, and start again. `Sandbox`. `/start` may carry `{"confirm_host"}`: a sandbox whose agent runs on this computer is answered 409 `host_confirmation_required`, with `host: {folder, warning, token, sandbox}`, at every start until it does. |
| `POST /v1/sandboxes/{id}/name` | Rename it, whether its machine is on or off. Body `{"name"}`, trimmed; checked as a sandbox file's `name` is (at most 128 bytes, nothing that is not printable). `Sandbox`. 400 `invalid_name`. |
| `GET /v1/sandboxes/{id}/events?after=<seq>&follow=true` | The event log as server-sent events, one named event per log event. |

### The Sandbox object

```
id, name, project, created, driver, isolation ("vm"|"none"), warnings?
                                                   # driver "host": the agent runs on this computer (SPEC 14.1)
name_source       "file"|"user"|"generated"|"default"  # where the name came from (below)
state ("starting"|"idle"|"working"|"waiting"|"stopped"|"failed"), state_source ("host"|"agent"), error?
machine ("running"|"off"), supervisor ("running"|"gone"|"unresponsive"), last_seq
last_used         "…"                              # the latest message, tool call or turn; created while there was
                                                   # none. Starting, stopping and renaming do not change it
network_mode, pending_changes                      # kept for older clients; see network and changes
thinking          "off"|"low"|"medium"|"high"|"xhigh"
approval_mode     "auto"|"ask"
approvals         [{id, prompt, asked}]            # questions that wait for the user (ask mode); guest text
auto_compaction   true|false                       # absent until the agent has said
activity          "…"                              # what the agent says it is doing now; guest text
usage             {input_tokens, output_tokens, cached_tokens, context_tokens, context_window,
                   turns, tool_calls, compactions, thinking_ms, reasoning_tokens?,
                   output_per_second?, reasoning_per_second?, prompt_per_second?}   # the agent's claim
network           {mode, allow: [host], registries, reached, blocked, model_calls}
changes           {n, collected?, pending, held, conflicts, applied}
provider          "…"                              # the model provider its calls go to (SPEC 8): the one it
                                                   # was started with, or the one chosen at its last boot
model_problem     "…"                              # why it has no provider, when it has none
```

`state_source: "agent"` means the state is what the agent says about itself, and an interface shows
it as a claim. `usage`, `activity` and the prompts in `approvals` are the guest's words.

`usage` grows during a turn, not only at its end: the agent reports what the turn has used after
each model call and each message that joins its context (pi's adapter does), and each report adds
only what grew since the one before, so the end of the turn counts nothing twice. `context_tokens`
is the model server's count as of the last model call. Between counts, `GET live` shows the
context with the agent's estimate of what was read and written since (below).

`name` is never the guest's (SPEC 8.1). `name_source` is `file` when the sandbox file named the
sandbox, `user` after a rename, `generated` when the sandbox's own model gave it a short title of
the task or first message, and `default` otherwise: the first words of the task, lower case and
joined by `-` (`fix-the-flaky-login-test`), or the folder's name until the first message, which
then names it the same way. The host's `[naming]` mode decides which of the last two a new sandbox
gets. The daemon never replaces a `file` or `user` name. A name can change while a sandbox runs,
so scripts keep the `id`.

## The agent channel

All under `/v1/sandboxes/{id}`. A route that needs the machine answers 409 `sandbox_stopped` when
it is off.

| Route | Body | Does |
|---|---|---|
| `POST messages` | `{"text", "images"?: [{"mime", "data"}]}` | Hand the agent a message. 202 `Sandbox`. `data` is base64; at most 8 images of at most 5 MiB each (decoded), `mime` one of `image/png`, `image/jpeg`, `image/gif`, `image/webp`. 413 `too_large` otherwise. |
| `POST abort` | none | End the agent's turn where it is. 202 `Sandbox`. |
| `POST thinking` | `{"level"}` | Set the thinking level. `Sandbox`. |
| `POST approval-mode` | `{"mode": "auto"\|"ask"}` | Switching to `auto` answers yes to everything that waits. `Sandbox`. |
| `POST approvals/{approvalId}` | `{"approve": true\|false}` | Answer one question. `Sandbox`. 404 when no such question waits. |
| `POST compact` | `{"keep"?: "what the summary must keep"}` | Compact the agent's context now. 202 `Sandbox`. |
| `POST auto-compaction` | `{"enabled": true\|false}` | Turn automatic compaction on or off. `Sandbox`. |
| `GET live` | none | Server-sent events of what the agent is writing right now. Not part of the event log. |

`GET live` sends, as named events with one JSON object each:

| Event | Data | Meaning |
|---|---|---|
| `snapshot` | `{"text", "thinking", "thinking_tokens", "activity", "usage"}` | First, on connect: the answer and the thinking written so far in the running turn (empty strings when idle), the tokens of that thinking, and the usage as the `usage` event gives it (`null` before there is any). |
| `text` | `{"delta"}` | More of the answer. |
| `thinking` | `{"delta", "tokens"}` | More of the agent's thinking, and the tokens of the stretch so far (0 when the agent does not count them). |
| `activity` | `{"text"}` | What the agent says it is doing (a tool and its argument, "thinking"). Empty when idle. |
| `reset` | `{}` | The piece being written is finished: it is in the event log now. Clear what was shown. |
| `usage` | the Sandbox's `usage` fields, and `"estimated"` | The usage as it stands, when it changed: at most twice a second while the model writes, and after each model call. `context_tokens` adds to the last count the agent's estimate of what joined the context since (a message or a tool's result, at four characters a token, 1 200 tokens an image) and of the reply being written; `output_tokens` adds that reply's tokens so far. `estimated` is true while the context holds such an estimate. |

Everything in it is guest text. The stream is best effort: a slow reader loses deltas and gets a
`snapshot` again. The whole answer always arrives as `agent.message` in the event log.

## The network

All under `/v1/sandboxes/{id}`.

| Route | Does |
|---|---|
| `GET network` | `{"mode", "allow", "rules", "registries", "reached", "blocked", "model_calls", "hosts": [{"host", "reached", "blocked"}], "registry_hosts": [host]}`. `hosts` has at most 100 entries, busiest first. `registry_hosts` is the fixed list `registries` opens. `rules` are the sandbox file's rules (SPEC 7.1: `host`, `ports`, `methods`, `paths`, `websocket`) for the hosts of `allow`; a host without one has the defaults. |
| `POST network` | Body `{"mode"?, "allow"?: [host], "registries"?: bool}`; a field left out keeps its value. Changes the policy of a running sandbox at once and for its later starts; a stopped sandbox takes it at its next start. `Sandbox`. The agent is told. `allow` replaces the list of hosts: a host that stays keeps the rules the sandbox file gave it, a host that is added gets the defaults (ports 80 and 443, any method, any path, no WebSocket), and a host that is taken off and put back has the file's rules again. 409 `not_sandboxed` for an agent on this computer (SPEC 14.1), running or stopped: it has no policy. |
| `GET requests?outcome=allow\|deny&host=<name>&model=true&before=<seq>&limit=<n>` | One page of the network record, newest first: `{"requests": [{"seq", "t", "decision", "model", "reason"?, "method", "url", "host"}], "next_before": seq\|null, "complete": bool}`. `limit` is 1 to 200, default 50. Model calls are left out unless `model=true`. `method`, `url` and `host` are the guest's words. |

Modes: `sealed` (the model only), `gated` (the model, the hosts in `allow`, and with `registries`
the package registries for downloads: `GET` and `HEAD` only), `open` (the model and any public
host). A host is `example.com` or `*.example.com`. The host computer and private networks are out
of reach in every mode.

## The workspace

All under `/v1/sandboxes/{id}`. A change set is what the agent changed in its workspace relative
to what was copied in (SPEC 6). It is collected when the agent finishes a turn and when the
sandbox stops, and kept on the host until applied or discarded. Each collection replaces the one
before it, so there is at most one pending change set, numbered `n`.

| Route | Does |
|---|---|
| `GET changes` | The pending change set: `{"n", "collected", "files": [File], "counts": {"added", "modified", "deleted", "held", "conflicts"}, "truncated": bool}`. `n: 0` and no files when there is none. At most 2 000 files are listed. |
| `POST collect` | Collect now, from a running sandbox. Returns the change set as `GET changes` does. |
| `GET changes/{n}/diff?path=<path>` | One file: `{"path", "status", "binary", "old"?, "new"?, "truncated"}`. `old` and `new` are text, each at most 256 KiB. |
| `GET changes/{n}/file?path=<path>&side=new\|old` | The file's bytes, at most 8 MiB, for showing an image. Served as `image/*` for PNG, JPEG, GIF and WebP by their content, else `application/octet-stream`, with `Content-Security-Policy: sandbox` and `X-Content-Type-Options: nosniff`. |
| `POST changes/{n}/apply` | Body `{"release"?: [path], "only"?: [path]}`. Writes the changes to the project folder. `{"applied": [path], "held": [path], "conflicts": [path], "backup"?: dir}`. 409 `stale_change_set` when `n` is not the pending one. |
| `POST changes/{n}/discard` | Drop the change set. `{"discarded": true}`. |

`File` is `{"path", "status": "added"|"modified"|"deleted", "size", "binary", "held", "held_why"?,
"conflict", "executable", "mode_changed"}`. `path` is the guest's word: a relative path that
stays inside the workspace. `executable` says the agent's file can be run, and `mode_changed`
that this differs from the file that was copied in; a file can be `modified` in nothing else.
That is all of a file's mode that leaves a guest: a new file is applied as 0644 or 0755, and a
modified file keeps the mode it has in the project folder but for the executable bits. The
answer of `GET changes/{n}/diff` carries the same two fields.

- A **held** file is on a protected path (SPEC 6.4): one that can run code on the host without the
  user choosing to, such as `.git/**`, git hooks, `.envrc`, editor and agent tool configuration.
  It is applied only when its path is in `release`. Nothing under `.git` is ever applied.
- A **conflict** is a file the project folder changed since it was copied in. It is not applied;
  the file in the folder stays as it is.
- Applying replaces files; what it replaces is copied to `backup` first.
- A sandbox file with `workspace.apply = "auto"` has each change set applied as it is collected.
  Held files and conflicts wait all the same.

## Providers and the host

| Route | Does |
|---|---|
| `GET /version`, `GET /v1/version` | `{"daemon", "build"?, "api", "sandbox_file", "driver", "isolation", "warnings"?, "host_agents"?}`: the versions of the daemon, the API and the sandbox file, and the driver the daemon starts sandboxes with. `host_agents` is `{"allowed", "ready", "problem"?, "warning"}`: whether a sandbox may run its agent on this computer (the setting), whether one can (`problem` says what is missing), and the warning to show (SPEC 14.1). An interface offers the choice only while `allowed` is true. |
| `POST /v1/web/signin` | Body `{"sandbox"?: id}`, or none. Starts the web app if it is not running and answers `{"url", "expires_in", "web", "sandbox"?}`: a sign-in address that works once, for `expires_in` seconds (SPEC 13.1). 503 `web_unavailable` when the web app does not start. Not passed on by the web app. |
| `POST /v1/web/redeem` | Body `{"code"}`. Spends a sign-in code; the web app calls it. `{"sandbox"?}`. 403 `signin_refused` for a code that is unknown, expired or already used. Not passed on by the web app. |
| `GET /v1/providers` | `{"providers": [Provider]}`. |
| `GET /v1/providers/{name}` | One `Provider`, with `log_tail` when its server was started and is not running. |
| `POST /v1/providers` | Add one. `DELETE /v1/providers/{name}` removes it. Adding is for the command line only: 403 `command_line_only` for a request that came through the web app, which marks what it passes on with the header `X-Groundstop-Via`. |
| `/v1/images` | 501 `not_implemented`: the image store of SPEC section 14 is not built. |
| `POST /v1/providers/{name}/start`, `/stop` | Start or stop a local provider's model server. `Provider`. A start where another provider's server that Groundstop runs holds the same address is 409 `address_in_use`; `start?switch=true` stops that one first. |
| `GET /v1/providers/{name}/log` | The output of the model server Groundstop last started for it, kept after it stops: `{"path", "text", "from", "to", "size", "running"}`. `?max=<bytes>` (64 KiB by default, at most 1 MiB) of the end, or with `?after=<offset>` what follows that byte (ask again with `after` = `to`). 404 when Groundstop never started it. |
| `POST /v1/providers/{name}/download` | Start, or resume, the download of a local provider's model files. `Provider`. 409 `not_downloadable` when the provider has no `download` command, 409 `not_enough_space` when it would leave less than 2 GB free. An optional body `{"hf_token": "..."}` gives the download a token for Hugging Face, which the command line takes from its own `HF_TOKEN` or `HF_TOKEN_FILE`; the daemon passes it to that one download and keeps it nowhere. |
| `POST /v1/providers/{name}/download/cancel` | Stop it. What was downloaded is kept. `Provider`. |
| `GET /v1/overview` | Everything the overview page shows, in one answer (below). |
| `GET /v1/host/settings` | The settings of `config.toml` the web app offers: `{"naming": "model"\|"task"\|"folder", "host_agents": bool, "host_agents_status": {"allowed", "ready", "problem"?, "warning"}}` (SPEC 8.1, 14.1). 409 `invalid_config` when `config.toml` does not read. |
| `PUT /v1/host/settings` | Body: the settings to change, as `GET` gives them (`host_agents_status` is not one). Changes only their lines of `config.toml` and answers with all of them. An interface shows the warning and asks before it sends `"host_agents": true`. 400 `invalid_config` for a value this version does not know; 409 `invalid_config` when the edit would leave the file unreadable, which is then unchanged. |
| `POST /v1/host/choose-folder` | Body `{"start"?: path}`. Shows the system's folder dialog on this computer and answers `{"path": "/absolute/folder"}`, or 204 when the user cancelled, or 501 `not_supported` where there is no dialog. |
| `GET /v1/doctor` | `{"checks": [{"name", "ok", "detail", "fix"?}], "leftovers": [{"id", "kind", "detail", "path"?, "pid"?, "bytes"?}]}`. |
| `DELETE /v1/leftovers/{id}` | Remove one leftover. `{"removed": true}`. |
| `GET /v1/onboarding` | Where this computer stands before its first sandbox. `{"steps": [{"id", "title", "state", "summary", "do"?, "checks"?: [{"name", "ok", "detail", "fix"?}]}], "advice"?, "ready"}`. The steps are `computer`, `daemon`, `parts`, `model` and `sandbox`, in that order; `state` is `done`, `todo` or `blocked`; `do` is the command that does a step. `ready` says a sandbox can start and has a model. `advice` is `{"memory_bytes", "share_bytes", "disk_free_bytes", "pick", "reason", "have", "fits": [{"id", "bytes", "have_bytes", "memory_bytes", "builtin", "default", "installed", "ready", "starts", "room_bytes", "sandboxes", "comfortable", "download_bytes", "disk_short_bytes", "why"}]}`: `pick` is the model that suits this computer, empty when none fits, and `fits` has every model, the best first. It changes nothing. |

`Provider` is `{"name", "kind", "label"?, "note"?, "base_url", "remote", "model"?, "secret"?,
"command"?, "recipe"?, "problem"?, "default"?, "state", "pid"?, "started"?, "log"?, "log_tail"?}`
plus:

```
served_by      "name"                 # another provider whose server runs at this address
files          [path]                 # the model's files, when host configuration names them
installed      true|false             # whether every one of them is there (only with files)
memory_bytes   123                    # what the model needs in memory, when configured
downloadable   true|false             # host configuration has a download command
download_command [program, argument…] # that command
download       {state: "idle"|"running"|"done"|"failed", bytes_done, bytes_total,
                bytes_per_second?, eta_seconds?, error?}
metrics        {tokens_generated, tokens_prompt, tokens_cached, generation_seconds?, prompt_seconds?,
                tokens_per_second?, prompt_tokens_per_second?, requests_processing?, requests_deferred?}
```

`state` is `remote`, `stopped`, `starting`, `ready`, or `external`. `metrics` is present when the
provider's server offers llama.cpp's or Splash's `/metrics`; a provider that does not is simply
without it. The counts and seconds are totals since the server started, so two readings give the
speed between them; the speeds are the server's own averages.
Host configuration for these, in a provider's table: `files = ["/abs/model.gguf"]`,
`download = ["/abs/program", "argument"]`, `download_bytes = 123`, `memory_bytes = 123`.

### Models and runtimes

Models are recipes ([MODELS.md](MODELS.md)): built-in ones, and the user's TOML files in
`<state>/recipes/`. Each recipe of the user's, and each built-in one with files here, is also a
provider of the same name, with `"recipe": "<id>"` and, when it cannot start, `"problem"`.
`"default": true` marks the provider that `[models] default` in `config.toml` names.

| Route | Does |
|---|---|
| `GET /v1/models` | `{"models": [Model], "invalid"?: {"<id>": "why"}, "runtimes": [Runtime], "memory_bytes", "recipe_dir"}`. `invalid` names the user's recipe files that could not be used, and `invalid_runtimes` (same shape, by file name) the user's runtime files that could not: such a file is that runtime's problem and hides nothing else; `memory_bytes` is the computer's memory. |
| `GET /v1/models/{id}` | One `Model`. |
| `POST /v1/models/{id}/pull` | Start, or resume, fetching its runtime and files; follow it on the provider's `download`. `Provider`. Takes the same optional body as a provider's download. |
| `DELETE /v1/models/{id}` | Remove a user recipe. `?files=true` also removes its files that no other recipe uses; for a built-in recipe that is all it removes. `{"id", "removed"?: true, "freed_bytes"?}`. 409 `provider_running` while the model is served or downloaded. |
| `GET /v1/runtimes` | `{"runtimes": [Runtime]}`. |

`Model` is `{"recipe": Recipe, "provider": Provider, "bytes", "memory_bytes", "verified",
"problem"?}`; `recipe.measured` holds the last `groundstop model check`: `{when, runtime, passed,
checks: [{name, passed, detail, decode_tok_s?}], footprint_bytes?, ready_seconds?, speeds?}`.
`Runtime` is `{"name", "about", "kind": "builtin"|"user"|"external", "versions"?, "installed"?,
"in_use"?, "update"?, "program"?, "trusted", "file"?}`.

A start of a recipe model is refused with 409 `not_enough_memory` when it alone needs more than
85% of memory, or when it does not fit beside the models that run; `start?switch=true` then stops
the longest-running ones first.

`GET /v1/overview`:

```
host       {os, arch, cpus, memory_bytes, memory_available_bytes?, disk_free_bytes, disk_total_bytes}
daemon     {version, api, driver, isolation, warnings?, started, uptime_seconds, state_dir}
sandboxes  {total, running, by_state: {"working": 1, …}}
totals     {requests_reached, requests_blocked, model_calls, input_tokens, output_tokens, cached_tokens,
            turns, tool_calls, changes_pending, changes_held, approvals_waiting}
providers  [Provider]
activity   [{t, sandbox, name, type, text?, guest_text?, decision?}]   # the latest 50 events across sandboxes, newest first
```

In `activity`, `type` is the event's type, `text` is a short description made by the host, and
`guest_text` is the guest's words (a message's beginning, a tool's name), at most 200 characters.
`decision` is `"allow"` or `"deny"` on a `net.decision` entry.

## Events

One JSON object per event: `{"v": 1, "seq", "t", "type", "data"}`. Values under `data.guest` were
written by the guest. Types: 

| Type | Data |
|---|---|
| `sandbox.state` | Host: `{state, source: "host", error?, reason?}`. Agent's claim: `{source: "agent", guest: {state}}`. |
| `sandbox.named` | `{name, source: "user"\|"generated"\|"default"}`: the name changed, by a rename, the first message or the model |
| `model.call` | A call the host made itself: `{by: "host", purpose: "naming", provider, model, sent, ms, answer?, error?}`. `sent` is the user's text the call carried; `answer` is the model's, at most 300 characters. |
| `user.message` | `{text, images?: n}` |
| `agent.message` | `{guest: {text}, truncated?}` |
| `agent.thinking` | `{ms, guest: {text, tokens?}}`: a finished stretch of thinking; `text` at most 16 KiB |
| `agent.tool` | `{guest: {name, input}}`; `input` is a JSON string of the arguments |
| `agent.tool.result` | `{ok: bool, ms, guest: {name, output}}`; `output` at most 4 KiB |
| `agent.approval` | `{guest: {id, prompt}}`: the agent asked |
| `approval.answered` | `{approve: bool, by: "auto"\|"user", guest: {id}}` |
| `agent.turn` | `{ms, aborted?: true, guest: {input_tokens, output_tokens, cached_tokens, context_tokens, context_window, thinking_ms?, reasoning_tokens?, output_per_second?, reasoning_per_second?, prompt_per_second?}}`: a turn ended. The speeds are tokens a second: output over the time the model spent writing it, thinking over the time spent thinking, and the prompt tokens the server had not cached over the time to the first token. |
| `agent.compaction` | `{reason: "user"\|"auto", ok: bool, guest: {tokens_before, tokens_after, summary}}` |
| `agent.told` | `{text, reason?}`: a note the host gave the agent about its sandbox; `reason` is `"deadline"` when it was told to keep working (SPEC 9.3) |
| `agent.settings` | `{thinking?, approval_mode?, auto_compaction?}`: the user changed one |
| `net.decision` | `{decision: "allow"\|"deny", model, reason?, guest: {method, url}}` |
| `policy.changed` | `{mode, allow, registries}` |
| `workspace.changeset` | `{n, added, modified, deleted, held, conflicts, reason: "turn"\|"stopped"\|"user"}` |
| `workspace.applied` | `{n, applied, held, conflicts, by: "user"\|"auto"}` |
| `workspace.discarded` | `{n}` |
| `limit.hit` | `{bound, count, limit?}` |

## Command line

`groundstop sandbox …` unless said otherwise. `<sandbox>` is an identifier, the start of one, or a
name. Every command accepts `--json` and prints the route's answer with it.

| Command | Route |
|---|---|
| `run [path] [--task "…"] [--until 8h\|07:30] [--thinking level] [--approvals auto\|ask] [--model provider] [--host [--confirm-host token]]` | `POST sandboxes`, with `--host` `"driver": "host"` and, once the user said yes to the warning, `confirm_host` |
| `start <sandbox> [--confirm-host token]` | `POST start`, with `confirm_host` for an agent on this computer |
| `rename <sandbox> "name"` | `POST name` |
| `send <sandbox> "message" [--image file]… [--no-wait]` | `POST messages` |
| `chat <sandbox>` | `POST messages`, and `GET live` to print the answer as it is written |
| `abort <sandbox>` | `POST abort` |
| `thinking <sandbox> [level]` | Show, or `POST thinking` |
| `approvals <sandbox> [ask\|auto]` | Show the mode and what waits, or `POST approval-mode` |
| `approve <sandbox> [id]`, `deny <sandbox> [id]` | `POST approvals/{id}`; without an id, the one question that waits |
| `compact <sandbox> [--keep "…"]`, `compact <sandbox> --auto on\|off` | `POST compact`, `POST auto-compaction` |
| `net <sandbox> [sealed\|gated\|open] [--allow host]… [--registries on\|off]` | `GET network`, or `POST network` |
| `requests <sandbox> [--denied\|--allowed] [--host name] [--model] [--before seq] [--limit n]` | `GET requests` |
| `collect <sandbox>` | `POST collect` |
| `diff <sandbox> [path]` | `GET changes`; with a path, `GET changes/{n}/diff` printed as a unified diff |
| `apply <sandbox> [--release path]… [--only path]…` | `POST changes/{n}/apply` |
| `discard <sandbox>` | `POST changes/{n}/discard` |
| `groundstop provider start [name] [--switch] [--no-wait]` | `POST providers/{name}/start`, `?switch=true` |
| `groundstop provider log [name] [--lines n] [--follow]` | `GET providers/{name}/log`, then `?after=` |
| `groundstop provider download <name> [--cancel] [--no-wait]` | `POST providers/{name}/download` |
| `groundstop model ls`, `groundstop model show <id>` | `GET models`, `GET models/{id}` |
| `groundstop model pull <id> [--cancel] [--no-wait]` | `POST models/{id}/pull`, then the provider's `download`; with `--here` or `--from` no route: the command does the work itself |
| `groundstop model start\|stop\|log` | The `provider` routes of the same names |
| `groundstop model check <id>` | `GET models/{id}`, `POST providers/{id}/start` and `/stop` when it has to start the model; the checks go to the model server |
| `groundstop model rm <id> [--files]` | `DELETE models/{id}`, `?files=true` |
| `groundstop model add`, `groundstop model edit`, `groundstop runtime …` | No route: they read and write the recipes and runtimes on this computer themselves |
| `groundstop web start [sandbox] [--print]` | `POST web/signin` |
| `groundstop settings [host-agents on\|off \| naming model\|task\|folder]` | `GET host/settings`, or `PUT host/settings` (turning `host-agents` on asks first, or takes `--yes`) |
| `groundstop doctor [--clean]` | `GET doctor`; `--clean` removes the leftovers it lists, after asking |
| `groundstop setup [--check]` | `GET onboarding`, then the routes of `start`, `model pull`, `model start` and `run --scratch`; without a daemon it reads the same report from the state directory itself |
