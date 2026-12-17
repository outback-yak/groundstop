# Models users manage themselves — design proposal

> This is the design as it was proposed on 2026-12-15, kept as a record. What was built is
> described in [../MODELS.md](../MODELS.md), and where the two differ, that document and the code
> are right. The main differences: recipes and user runtimes are in the state directory
> (`recipes/<id>.toml`, `runtimes/<name>.toml`), not in `~/.config/groundstop`; weights are stored
> by repository and path (`weights/<owner>/<repo>/<path>`) with an index of checksums, not under
> a checksum prefix; a recipe lists its files as `[[file]]` entries and keeps its measurements
> beside it in `<id>.measured.json`, not in `[source]`, `[draft]` and `[measured]` tables;
> `model add` takes a GGUF repository (`owner/repo`) only; `model rm` keeps the files unless
> `--files` is given; `--switch` stops the servers started longest ago, not the least recently
> used; `runtime update` installs the newest version and uses it, with no comparison table (go
> back with `runtime use`); idle stop was not built; and the web app lists, downloads, starts and
> stops models but has no box for adding one. The Nanbeige recipe used as the example here, and
> the other built-in recipes named in "As built", were later removed: `qwen4` and `qwen4s` remain.

Status: built 2026-12-15 (all of section 8; see "As built" at the end). It answers "how does a
user install, start, stop, add and update models without us", and it uses Nanbeige4.3-3B, added by
hand the same day, as the worked example of everything that should have been one command.

## 1. What is wrong today

| Today | Why a user can't do it |
|---|---|
| A local provider's `command` and `download` call a serving script and a download script outside Groundstop, by absolute path. | Those scripts are not part of Groundstop, and hold every tuning decision (flags, draft, KV type, slots) in shell. |
| `files`, `download_bytes` and `memory_bytes` are typed by hand. | Wrong numbers go unnoticed. Nanbeige's real footprint was 49 GB at its first guess, not the ~5 GB its file size suggests. |
| Context window, thinking switches, budgets and sampler come from `modelcatalog/catalog.json`, compiled in. | A model not in the binary gets `Default()` (32k, no thinking), so it is silently mis-driven until we ship a release. |
| All local providers share `:8080` and take turns (`--switch`). | Fine on one machine for one person, but it is a rule in comments, not something Groundstop knows. |
| Downloads are "any program". | Integrity depends on each script remembering to check checksums. A parallel downloader has corrupted a shard before (see package `hf`'s comment). |

## 2. The model: three things, each a small file

```
~/.config/groundstop/            (config dir, user-owned; today's config.toml stays)
  config.toml                    providers, as now
  runtimes/<name>.toml           optional: user runtimes; built-ins ship in the binary
  models/<id>.toml               one recipe per model variant
~/.local/share/groundstop/
  runtimes/<name>-<version>/     installed runtime builds (pinned, checksummed)
  weights/<sha256-prefix>/…      model files, content-addressed, shared between recipes
```

- **Runtime**: a program that serves models. Built-ins are `llama.cpp`, `splash-m1` and `external`
  (Ollama, LM Studio, anything already running). It holds one pinned version, its download URL,
  its sha256, and an **argument template** that turns a recipe into an argv. Only runtimes can say
  what program runs. That is the security boundary (section 6).
- **Model recipe**: what to fetch and how to serve it with a runtime, plus what an agent needs to
  know (today's catalog entry). It holds no program paths, only values the runtime template accepts.
- **Provider**: unchanged as a concept (an endpoint the gateway talks to). A local provider can say
  `recipe = "<id>"`, and then `command`, `files`, sizes and the catalog entry are derived from it,
  never typed. Today's hand-written providers keep working.

### A recipe (Nanbeige, as it would have been)

```toml
# ~/.config/groundstop/models/nanbeige4.3-3b.toml
id      = "nanbeige4.3-3b"
label   = "Nanbeige4.3-3B Q8 · llama.cpp"
runtime = "llama.cpp"                    # must name a runtime Groundstop knows

[source]
repo  = "hf:Nanbeige/Nanbeige4.3-3B-GGUF"
files = [{ path = "Nanbeige4.3-3B-Q8_0.gguf", sha256 = "<from the Hub, filled in by `model add`>" }]

[draft]                                  # optional speculative decoding
repo  = "hf:Nanbeige/Nanbeige4.3-3B-Dflash2-GGUF"
files = [{ path = "Nanbeige4.3-3B-Dflash2-Q8_0.gguf", sha256 = "…" }]
kind  = "dflash2"                        # runtime template maps this to --spec-type draft-dflash2
max   = 8

[serve]
context = 65536                          # per lane
lanes   = 4
pool    = 131072                         # shared KV pool
kv      = "q8_0"                         # card: Q8_0 verified with q8_0 KV
extra   = ["--reasoning-format", "deepseek"]   # checked against the runtime's flag allow-list

[agent]                                  # today's catalog.json entry, per model
context_window    = 65536
max_output_tokens = 32768
images            = false
thinking_budgets  = { high = 25000 }
sampling          = { temperature = 1.0, top_p = 0.95, top_k = 20, min_p = 0.0 }
thinking          = { enable = "enable_thinking", preserve = true }   # no reasoning_effort

[measured]                               # written by `model check`, never by hand
footprint_bytes = 14_000_000_000
decode_tok_s    = [58, 87]
checked         = "2026-12-15 llama.cpp b13026: chat, tools x2, thinking off, budget"
```

The compiled `catalog.json` becomes the **built-in recipe set**: the models we have tuned and
measured (Qwen4 on both runtimes, Qwen3.8, Ornith, and Nanbeige now). A user file with the same
`id` overrides it, and `groundstop model show <id>` says which one is in effect.

## 3. Commands

```
groundstop model ls                       built-in + user recipes: installed?, fits?, running?, where
groundstop model add <source> [--runtime r] [--quant Q8_0] [--id …]
                                          hf:org/repo[:quant] | a local .gguf | an MLX folder
groundstop model pull <id>                download (resumable, verified), or `--cancel`
groundstop model check <id>               start it on a scratch port, run the smoke suite, record [measured]
groundstop model start <id> [--switch]    = provider start for the recipe's provider
groundstop model stop [<id>]
groundstop model rm <id> [--keep-files]   files are removed only when no other recipe uses them
groundstop model edit <id>                open the recipe in $EDITOR, validate on save
groundstop runtime ls | install <name>[@version] | update <name> | rm <name>@<version>
```

`model add` does the work we did by hand for Nanbeige:

1. Resolves the repo, lists the quants with their sizes, and picks the one asked for, or the largest
   that fits in memory with room for context.
2. Reads the GGUF header without downloading it (HTTP range request on the first MiB): architecture,
   layers, **loop count**, KV heads and dims, trained context, chat template. It also records
   sha256 values from the Hub's LFS metadata.
3. Asks the runtime whether it supports the architecture. llama.cpp: its build lists `qwen4exp`,
   `nanbeige` and others. Splash: its verified-format list. If not, it says so and stops.
4. Computes the footprint: weights + `KV bytes/token × pool` (× loops), and picks `lanes/pool/kv`
   so it fits the Metal working set with headroom. This catches the 49 GB surprise before a start,
   not after.
5. Fills `[agent]` from the chat template: does it take `enable_thinking`, `reasoning_effort`,
   `preserve_thinking`? Does it have a tool-call format? It reads the card's recommended sampler
   when the repo gives `generation_config.json` or GGUF `general.sampling.*`.
6. Looks for known drafts in the same org (`*-Dflash2-GGUF`, MTP heads inside the GGUF) and offers them.
7. Writes the recipe, marked `unchecked`, and suggests `model check`.

`model check` is the smoke script written while Qwen4 was tuned, moved into
Go: pong with thinking off, two sequential tool calls, a thinking budget that is honoured, and an
image in a user message and in a tool result when `images = true`. It records decode and prefill
speed and peak footprint. A model whose check fails can still be started, but the web app shows it
as unchecked and says what failed (for example "ignores the thinking budget", which needs a guard).

## 4. Start, stop, several at once

- Each recipe's provider gets its own port from a range (`127.0.0.1:8180+`), recorded in its run
  directory, so several models can run together. `--switch` becomes a policy: **memory admission**.
  A start that would push the sum of running footprints past the working set either refuses, or
  with `--switch` stops the least recently used one. This replaces the "everything on :8080" convention.
- The gateway already routes by provider, so the guest still sees `model.groundstop.internal`.
- Idle stop (optional, per recipe): stop after N minutes with no calls. This matters on 32 GB Macs.
- Lifecycle stays as it is today: own session, lock file, `external` when someone else serves the port.

## 5. Runtimes and updates

- A built-in runtime entry pins `version`, `url`, `sha256` and the template. `runtime install` fetches
  into `share/groundstop/runtimes/<name>-<version>/` and never runs an installer script. The old version stays until `runtime rm`.
- `runtime update splash-m1` installs the new version **beside** the old one, runs `model check` for
  every installed recipe on that runtime against both, shows a before/after table, and switches only
  on the user's yes. Today's Splash 1.7.7 → 1.8.1 upgrade took that path by hand: pin, download,
  smoke, compare step costs (21.4 → 19.4 ms).
- A runtime update can change model-level defaults. Splash 1.8 switched the default draft to Inco's
  and prefers a BF16 n-gram table. The runtime entry carries those as `defaults` that recipes inherit,
  so the change is visible in `model show`.
- User runtimes (`runtimes/<name>.toml`) are allowed: a program path, an argument template, and a
  health URL. They are the escape hatch for "my own build of llama.cpp" or vLLM-on-Mac experiments.

## 6. Security (check against THREAT-MODEL.md before building)

- **Only runtimes name programs.** A recipe supplies values: numbers, enums, and `extra` flags
  matched against the runtime's allow-list. A recipe can be shared, downloaded or written by an agent
  without becoming code execution on the host. A user runtime file is code, so `groundstop` shows
  its argv and asks once on first use, as `accept` does for sandbox files.
- Recipes and runtimes are host configuration. A sandbox file still cannot name, define or alter
  them (SPEC 4.2). A sandbox picks a provider by name, as now.
- Every downloaded file is verified against a sha256 recorded before the download starts (Hub LFS
  metadata or the recipe). A mismatch deletes the file and fails. The recipe's hashes pin exactly
  what `model check` tested.
- No remote code: repos that need `trust_remote_code`, Python tokenizers or custom kernels are
  refused by the built-in runtimes. That is a known oMLX and Transformers-engine pattern.
- Weights live outside every workspace and are never mounted into a guest.
- `model add` from a URL in a task or a chat is never automatic. Adding a model is something only
  the user does on the host (CLI or web app), like adding a provider.

## 7. Web app

A **Models** page: cards with fit chips (an earlier prototype had these for quants),
Download / Start / Stop / Check, live footprint and tok/s (the stats the web app already shows), and an
"Add model" box that takes a Hugging Face link and shows step 3.2's preview (size, footprint at the
chosen context, supported, draft found) before anything downloads. Over ~20 GB, or less disk free than
needed, it asks first.

## 8. Order of work

1. Recipe file + loader. Built-in recipes generated from `catalog.json` and today's providers.
   `provider.recipe` resolves to the derived command, files and sizes. No behaviour change.
2. Runtime entries for llama.cpp and splash-m1 with pinned installs (move the two fetch scripts
   into Go). Retire the dependency on an outside serving script for built-in recipes.
3. Verified `model pull` (port the download script's logic: parallel, resumable, sha256).
4. `model check` (port the smoke script) and `[measured]`.
5. `model add` with GGUF header inspection and footprint math.
6. Per-model ports and memory admission; then `runtime update` with the A/B table.
7. Web app Models page.

Steps 1–3 already let us ship Nanbeige as a built-in, and let a user add any GGUF that the bundled
llama.cpp supports.

## Open questions

- Do recipes keep pi-specific keys (`pi.compat`) or a neutral form that each agent adapter maps?
  A neutral form is better for other agents later.
- Quant choice for 16–32 GB Macs: should `add` prefer a smaller quant with more context, or a larger
  quant with less? This needs a default and an override.
- MLX recipes (oMLX or mlx-serve as runtimes): wait until one of them passes `model check` on Qwen4
  tool calls.

## As built (2026-12-15)

- Code: `internal/recipe` (recipes, runtimes, pull, add, providers), `internal/hf` (Hub client,
  verified resumable download), `internal/gguf` (header reader), `internal/modelcheck`,
  `internal/daemon/models.go`, `internal/cli/model.go`. Built-ins in `internal/recipe/builtin/`:
  qwen4, qwen4-q6, qwen4s, qwen4s-q6, nanbeige. (16 December: the Q6 recipes and Nanbeige were
  removed; qwen4 and qwen4s remain, and `[models] default` in config.toml names qwen4s.)
- Decided: recipes keep the agent's keys as they are under `[agent]` (a modelcatalog entry); a
  neutral form waits for a second agent. `add` picks the largest quant that fits 85% of memory with
  its KV pool, and `--quant` overrides it.
- Memory: macOS `footprint` undercounts Metal memory (17 GB measured where the GPU held ~25 GB for
  Qwen4 Q4), so a measurement only raises a recipe's `memory`, never lowers it.
- llama.cpp Qwen4 is 8 lanes sharing 2 x 262k, not the 2 x 400k used before: on b13026 the 800k pool
  ran out of Metal memory on its first request with nothing else on the GPU. Splash holds 400k.
- Stopping a model waits for its whole process group: Splash's launcher drops the lock it inherits,
  and its server outlived a stop by four minutes holding 40 GB.
- A file shared by two recipes is stored once: a second repository's copy of a shard is a hard
  link of the first's, found through the checksum index.
