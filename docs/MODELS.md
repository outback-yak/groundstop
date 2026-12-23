# Models

A sandbox's agent needs a model to talk to. Groundstop is not a model server, but it can fetch a
model, start a server for it and stop it again, so that one command is enough. This document says
how that works as it is built. The commands are `groundstop model` and `groundstop runtime`;
`groundstop help model` and `groundstop help runtime` list their arguments.

The design this grew from is kept as a record in
[research/models-design.md](research/models-design.md). Where it and this document differ, this
document describes what the code does.

## In short

- A **recipe** is a small file that describes one model: which files it is, where they come from
  and their checksums, which runtime serves it, and with what values.
- A **runtime** is a program that serves models: llama.cpp, Splash's M1/M2 fork, your own build
  of llama.cpp, or `external` for a server you run yourself.
- Every recipe is also a **provider** of the same name, so a sandbox uses a recipe's model the
  way it uses any provider.

```bash
groundstop model ls
```

```bash
groundstop model pull qwen4
```

```bash
groundstop model start qwen4
```

`model ls` lists the models with whether each is downloaded and running, the size of its files,
the memory it needs and the result of its last check.

## What you need

The two built-in runtimes are builds for macOS on Apple silicon. Three models are built in, all
Qwen4-35B-A3B, one for each size of Mac. Read this before downloading 25 or 37 GB.

| Model | What it is | Runtime | Download | Memory when served | For a Mac with |
|---|---|---|---|---|---|
| `qwen4-iq2xs` | 2 bits (Unsloth UD-IQ2_XS), text only, 2 lanes sharing 65,536 tokens | `llama.cpp` | 24.5 GB | 16.9 GB | 24, 32 or 36 GB |
| `qwen4` | 4 bits (Unsloth UD-Q4_K_XL), reads images, 3 lanes sharing 131,072 tokens | `llama.cpp` | 37.1 GB | 35.2 GB | 48 GB |
| `qwen4s` | the same 4-bit files, reads images, 8 lanes of 400,000 tokens | `splash-m1` | 37.9 GB | 40.4 GB | 64 GB or more, on macOS 26.4 or newer |

- **"Memory when served" is measured**: the memory the server kept wired on an M2 Max after a
  prompt of 34,000 tokens, and an image where the model reads them
  ([research/qwen4-memory-2026-12-18.md](research/qwen4-memory-2026-12-18.md)). It is each
  recipe's `memory`.
- **A model starts when it fits in 85% of the computer's memory** (below). That rule does not
  count sandboxes. A sandbox takes from 0.4 GB idle to 2.6 GB at the most with the default
  setting; "Memory" in [REQUIREMENTS.md](REQUIREMENTS.md) has the measurements and what each model leaves on
  each size of Mac.
- **Which model `groundstop setup` suggests**: of the models that start and leave room for two
  sandboxes at their most, the one its recipe prefers most (`prefer`); when none leaves room
  for two, the best that leaves room for one. On 24 GB that is `qwen4-iq2xs` with one sandbox,
  on 48 GB `qwen4`, from 64 GB `qwen4s`.
- **On llama.cpp, memory grows faster than the context.** The 4-bit model held 28.7 GB with 2
  lanes sharing 65,536 tokens, 35.2 GB with 3 lanes sharing 131,072 and 71.5 GB with 8 lanes
  sharing 524,288. A recipe's layout is fixed: Groundstop does not fit it to the computer. On a
  Mac with more memory than a recipe was sized for, `groundstop model edit <id>` is where to
  give it more, and `groundstop model check` then says what it holds.
- **`qwen4-iq2xs` is served without the vision tower**, which saves 2 GB. The agent is told
  that the model reads no images, because the model server says so.
- **The 2-bit model costs effort, not correctness, as far as it was tested.** In the 20-task
  suite it passed as many tasks as the 4-bit model and wrote 73% more tokens. Runs of hours
  were not tested. The research record above has the numbers.
- **Nothing built in fits a Mac with 16 GB.** See "A smaller Mac" below. On 96 GB or more there
  is a larger model to try: "A bigger Mac".
- The three recipes share files, which are stored once: the 11.5 GB n-gram table is the same
  file in every Unsloth quantization, and `qwen4` and `qwen4s` share all but the draft model.
  All three take 50.9 GB of disk, not 99.
- A download that would leave less than 2 GiB free on its disk is refused.
- A measurement on your own computer can raise a recipe's memory figure, never lower it, so
  `model ls` may show more than this table.

## Recipes

A recipe is a TOML file. The built-in ones are part of the binary
(`internal/recipe/builtin/`); `groundstop model show <id>` shows what one says. Yours are in the
state directory, one file per model:

| Path in the state directory | What |
|---|---|
| `recipes/<id>.toml` | A recipe of yours. Its `id` must match the file name. One with the id of a built-in recipe replaces it. |
| `recipes/<id>.measured.json` | What the last `model check` found. Never written into the recipe. |
| `recipes/ports.json` | The port each recipe was given, so a model keeps its address. |
| `runtimes/<name>.toml` | A runtime of yours (below). |
| `runtimes/pins.json`, `runtimes/trusted.json` | Which version of a runtime is in use, and which of your runtimes you trusted. |

What a recipe downloads is in the data directory, which holds nothing of a sandbox:

| Path in the data directory | What |
|---|---|
| `weights/<owner>/<repository>/<path>` | Model files, by the repository and path they came from. A file two recipes name is stored once. |
| `runtimes/<name>-<version>/` | An installed version of a built-in runtime. |

The state directory is `~/.local/state/groundstop` and the data directory
`~/.local/share/groundstop` unless the environment says otherwise ([DEVELOPMENT.md](DEVELOPMENT.md), "Where things are").

A recipe has these parts. This one is shortened from the built-in `qwen4`, which lists three
files:

```toml
id = "qwen4"
label = "Qwen4-35B-A3B Q4 · llama.cpp"
model = "qwen4-35b-a3b"        # the name the server answers to, and agents ask for
runtime = "llama.cpp"
memory = 35190000000           # bytes when served, as measured
prefer = 20                    # which model setup suggests: the highest that suits

[[file]]
role = "model"                 # model, draft, mmproj (a vision tower) or extra
repo = "unsloth/Qwen4-35B-A3B-GGUF"
revision = "85a51187d937d87d799be9a10fa30732ee31432c"
path = "UD-Q4_K_XL/Qwen4-35B-A3B-UD-Q4_K_XL-00001-of-00002.gguf"
size = 24719106144
sha256 = "c70ce391c1a6bb464837e52c5c5648292cb48b7ab38fb01b2238ed0676b97cb8"

[serve]
context = 131072               # tokens per lane
lanes = 3                      # conversations served at once
pool = 131072                  # tokens the lanes share
kv = "f16"
draft = "mtp"
images = true
```

- Every file carries its size and a checksum (`sha256`, or `git_oid` for a small file kept in git
  itself). A recipe without them is refused, because a download could not be verified.
- `[serve]` also takes `draft_max`, `ngram`, the sampler defaults `temperature`, `top_p`, `top_k`
  and `min_p`, and `extra`, a list of further flags for the runtime.
- An optional `[agent]` table says what an agent is told about the model, in the keys of the model
  catalog (`context_window`, `max_output_tokens`, `images`, `thinking_budgets`, `pi`). Without
  one, the catalog's entry for `model` is used.
- `memory` is what serving the model takes, in bytes. Without it Groundstop estimates: the
  files, the KV cache of the whole pool, and 1 GiB. `prefer` is optional too: a number that
  orders the models `groundstop setup` chooses from.
- An optional `port` (1024 to 65535) fixes the port. Without one a recipe gets a port of its own
  between 8180 and 8299, the same each time.
- A setting the recipe format does not know is an error, so a misspelled one is noticed.

**A recipe cannot name a program.** Only a runtime says what runs. A recipe gives it values:
numbers, choices the runtime lists, and `extra` flags that are checked against the runtime's own
list of allowed flags, with values of letters, digits and a few signs only. A recipe can
therefore be shared or downloaded without becoming code that runs on your computer. Recipes and
runtimes are host configuration: a sandbox file cannot name, define or change one. It can only
name a provider.

## Runtimes

```bash
groundstop runtime ls
```

| Runtime | What it is |
|---|---|
| `llama.cpp` | `llama-server` from the official ggml-org release for macOS on Apple silicon. This binary knows version `b13026`. |
| `splash-m1` | An unofficial fork of Inco AI's Splash engine for M1 and M2 Macs, published by one person (`paperniuk` on GitHub), not by Inco AI. This binary knows versions `1.9.1-m1`, `1.8.1-m1` and `1.7.7-m1`, which need macOS 26.4 or newer. |
| `external` | A model server you run yourself, such as Ollama or LM Studio. Groundstop talks to it and never starts or stops it. There is nothing to install. |

- A built-in runtime is installed from its GitHub release. The binary carries the address and
  the SHA-256 of each release it knows, and of the program inside it. A release whose checksum
  differs is not installed, and nothing from a release runs while it is installed.
- `splash-m1` is an individual's fork. Groundstop pins its releases by checksum, which says that
  you get the files this project tried, and nothing about who wrote them. Choose it knowing that.
  In this project's own measurements it decodes faster than llama.cpp (the `qwen4s` recipe's
  note has the figures) and holds more in memory.
- `groundstop model pull` installs a recipe's runtime when it is missing, so these commands are
  for looking, and for changing versions:

| Command | Does |
|---|---|
| `groundstop runtime install <name>[@version]` | Install a version. `--from <dir>` takes it from a folder that holds the release already, recognised by its program's checksum. |
| `groundstop runtime update <name>` | Install the newest version this Groundstop knows and use it. The one before stays installed. |
| `groundstop runtime use <name> <version>` | Use an installed version. A model that runs keeps its version until it is started again. |
| `groundstop runtime rm <name>@<version>` | Delete an installed version. |
| `groundstop runtime trust <name>` | Let a runtime of yours run (below). |

### A runtime of your own

A file `runtimes/<name>.toml` in the state directory describes another program that serves
models, such as your own build of llama.cpp: `program` (an absolute path) and `args`, a list in
which `{port}`, `{context}`, `{lanes}`, `{pool}`, `{kv}`, `{served_name}`, `{draft_max}`,
`{model}`, `{draft}`, `{mmproj}` (each also with `_dir`, for its folder) and `{extra}` are
filled in from the recipe. It may also list `kv`, `drafts`, `extra` (allowed flags and how many
values each takes) and `arches`.

**Another build of llama.cpp** needs no template. A runtime file with `like = "llama.cpp"`
takes the arguments, KV types, drafts and allowed flags of the built-in `llama.cpp` runtime and
runs your program with them. It is how a model that needs a newer llama.cpp than the release
Groundstop installs is served ("A bigger Mac" below):

```toml
# ~/.local/state/groundstop/runtimes/llama-next.toml
like = "llama.cpp"
program = "/Users/you/llama.cpp/build/bin/llama-server"
```

A runtime file is code, so it runs only after you have looked at it:

```bash
groundstop runtime trust <name>
```

That shows the program and its arguments and asks. The answer holds for the file and the program
as they are now; a change to either asks again.

A file that cannot be read, or that takes the name of a built-in runtime, is left out and named
with the reason by `groundstop runtime ls` and `groundstop model ls`. The recipes that use it
are listed as not used, for that reason. Every other runtime and model is there as before.

## Getting a model

```bash
groundstop model pull qwen4
```

`pull` installs the recipe's runtime when it is missing and downloads the recipe's files from
Hugging Face.

- Each file is fetched in parallel ranges into a `.part` file, checked against its checksum, and
  only then put in place. A file whose checksum is wrong is deleted.
- The daemon runs the download, so it goes on when the command ends. Ctrl-C stops following it,
  not the download. Running `pull` again follows it, or resumes one that stopped: ranges that
  arrived are not fetched again.
- `--no-wait` returns at once. `--cancel` stops the download and keeps what came.

**Files you already have.** `--from <dir>` (repeatable) looks under a folder for files with the
right name and size, checks each by its checksum, and links it into place, which takes no space
when it is on the same disk:

```bash
groundstop model pull qwen4 --from ~/models
```

`--from` downloads nothing. What it does not find is an error, and a plain `pull` afterwards
fetches the rest. The runtime has to be installed first (`groundstop runtime install llama.cpp`).

**A Hugging Face token.** A private or gated repository needs a token, and the Hub may slow
downloads that have none. Set `HF_TOKEN`, or `HF_TOKEN_FILE` to a file that holds it, in the
terminal you run the command in:

```bash
HF_TOKEN=<your token> groundstop model pull qwen4
```

The daemon runs the download, and it is a login service that does not have your shell's
variables. So the command sends the token along with its request, over the daemon's own socket,
and the daemon gives it to that one download. It is written into no file: not the service's
definition, not the configuration, not a log. A download started in the web app has no token.
`HF_ENDPOINT` is not sent: a download through the daemon comes from the Hub.

A download stops waiting on a server that sends nothing for a minute and asks for that part
again; after a few tries it fails, and running `pull` again resumes it.

With `--here` the command downloads by itself instead, with the whole environment of your
shell, `HF_ENDPOINT` included: Ctrl-C stops it, and running it again resumes. Add `--from <dir>`
to the same command to take what you have and download the rest.

## The model catalog

The models the Groundstop team has run with Groundstop on real Macs are published as a catalog
([catalog/README.md](../catalog/README.md)), which the Mac app shows under **Models › Discover**:
each model with who made it, what it is good for, whether it fits your Mac, how it was checked
and how fast it was. Its **Get** button adds the model's recipe and downloads it. A recipe from
the catalog, or any recipe file, is added from a terminal with:

```bash
groundstop model add <file.toml>
```

which checks it against its runtime and copies it into your recipes folder as it is, comments
and all. `--replace` replaces a recipe of yours with the same id, `--pull` downloads at once.

A model the team is still testing may come with a recipe that was made but not yet run. Muse
Glimmer 30B is one: [recipes/muse-glimmer.toml](recipes/muse-glimmer.toml) pins its 4-bit
files, its vision tower and its DFlash drafter for the built-in `llama.cpp`, with an estimated
27.8 GB of memory. Run `groundstop model check muse-glimmer` before giving it real work.

## Adding a model from Hugging Face

```bash
groundstop model add <owner/repo>
```

`add` makes a recipe for a GGUF repository without downloading the model. It:

1. lists the repository's files with the checksums the Hub publishes, pinned to the newest commit
   (or `--revision`);
2. reads the model's header to learn its architecture and how much memory a token of context
   takes;
3. picks the largest quantization that fits in 85% of this computer's memory together with its
   context, its vision tower and its draft model (or the one `--quant` names). The weights as
   trained (F16, BF16) are taken only when nothing smaller is there or fits. What a runtime
   leaves on disk is not counted: for Qwen4 on llama.cpp that is its engram table, 11.5 GB and
   more of every quant, which `add` finds by reading each file's list of tensors and keeps on
   disk with the flags the built-in recipes use. The recipe records it as `on_disk_bytes`;
4. works out from the chat template how an agent turns thinking on and off, and writes that
   into the recipe's `[agent]` table;
5. shows what it found and asks before it writes `recipes/<id>.toml`.

The defaults are the `llama.cpp` runtime, 4 lanes of 65,536 tokens (fewer if the model was
trained for fewer) sharing a pool of twice that, and the vision tower when the repository has
one. `--context`, `--lanes`, `--kv`, `--runtime`, `--draft <owner/repo>`, `--no-images` and
`--id` change them; `--pull` downloads at once; `--yes` writes without asking.
`groundstop model add --help` has the list. `add` runs in the command itself, so it reads
`HF_TOKEN` from your shell.

`add` handles GGUF repositories only. A recipe for anything else is written by hand.

A recipe `add` wrote is a starting point. Edit it, then check it:

```bash
groundstop model edit <id>
```

`edit` opens the recipe in `$EDITOR`. A built-in recipe is copied to your recipes folder first,
and your copy then replaces it. `groundstop model rm <id>` removes a recipe of yours; with
`--files` it also deletes the model's files, except those another recipe uses. For a built-in
model `--files` is the only thing to remove.

## Checking a model

```bash
groundstop model check <id>
```

`check` starts the model when it is not running and tries it the way an agent uses it: an answer
with thinking off, a tool call and a second one after its result, a thinking budget, an image
inside a tool result when the model reads images, then decode and prefill speed and the memory
the server holds. The result is kept beside the recipe and shown by `model ls` and `model show`.
A model the check started is stopped afterwards unless `--keep` is given.

- Each check runs once. It says whether agents will stumble, and is not a benchmark.
- A model whose check fails can still be started.
- `check` needs a recipe with files. It does not run on an `external` recipe.

## Starting and stopping

```bash
groundstop model start <id>
```

```bash
groundstop model stop <id>
```

```bash
groundstop model log <id>
```

These are `groundstop provider start`, `stop` and `log` under another name. `start` returns when
the model is loaded (`--no-wait` returns at once). The server is a process of its own: it keeps
running when the daemon stops, and the next daemon finds it again. `log` prints the end of what
the server printed, and `--follow` keeps printing.

Each recipe is served at a port of its own on `127.0.0.1`, so several models can run together.
What limits them is memory:

- A model that alone needs more than 85% of the computer's memory is refused. Give its recipe a
  smaller context or fewer lanes.
- A model that does not fit beside the model servers already running is refused too, with their
  names. `--switch` stops the ones that were started longest ago until it fits; agents using
  those lose their model.
- What a model "needs" is the recipe's `memory` when it has one, else an estimate: the files,
  the KV cache of the whole pool, and 1 GiB. A larger measurement from `model check` raises
  either; a smaller one changes nothing, because macOS's footprint of a process leaves out
  model files that llama.cpp maps and hands to the GPU, which is most of what it holds.
- The rule counts the model servers Groundstop started. It does not count sandboxes
  (`resources.memory` in the sandbox file, `"2G"` each by default) or your other programs.

## Which model a sandbox uses

A sandbox file may name a provider (`model.provider`). When it names none, the sandbox uses, in
this order:

1. the only local provider there is;
2. the one local provider whose model server Groundstop runs, so starting a model is choosing it;
3. the default, when none or several run.

The default is named in `config.toml` in the state directory:

```toml
[models]
default = "qwen4"
```

`groundstop model start` with no name starts the default, and `model ls` and `provider ls` mark
it. Without a default, none or several running is an error that says which to start or name.

What the agent is told about its model comes from the recipe's `[agent]` table, else from the
catalog in the binary (`internal/modelcatalog`), which knows `qwen4-35b-a3b`, `qwen3.8-27b` and
`ornith-1.5-122b`: the context window, the longest reply, whether it reads images, how much it
may think, and how pi asks it to think. When a sandbox starts, the driver also asks the model
server what it serves (the context it was started with, which request field carries a thinking
budget, which differs between llama.cpp and Splash, and whether llama.cpp was started without
the vision tower). It uses the smaller context, and tells the agent that a server without the
vision tower reads no images. For
Qwen4-35B-A3B the catalog says 400,000 tokens of context and up to 25,000 tokens of thinking per
turn at the highest level.

## Recipes and providers

A provider is a model endpoint (SPEC section 8). There are two ways to have one:

- **A recipe.** Every recipe of yours is a provider of the same name. A built-in recipe becomes
  one as soon as any of its files is on disk, so `groundstop provider ls` does not list models
  you never downloaded. `groundstop model ls` lists them all.
- **A table in `config.toml`**, written by `groundstop provider add` or by hand: an address, and
  optionally the command that starts a server there. Its files and sizes, if it names any, are
  what you typed.

```bash
groundstop provider add local --url http://127.0.0.1:8080 --model <model name> -- /path/to/start-model-server
```

The words after `--` are the command that starts the model server; with it, Groundstop starts
and stops the server for you (`groundstop provider start`, `stop`, `log`). Without it, a server
you started yourself at that address is used as it is and never stopped by Groundstop. `--model`
names the model to ask for; a sandbox cannot start without it. A provider may carry a `label`
and a `note` in `config.toml`, which the web app shows. Providers live in the `[providers]`
table; `add` and `rm` change that provider's lines and leave the rest of the file as you wrote
it.

The two meet in one place: a provider's table may say `recipe = "<id>"` and nothing else but a
`label`, a `note` or a `base_url` of its own. Its command, files and sizes then come from the
recipe. A provider in `config.toml` with the name of a recipe replaces that recipe's provider.

Providers written by hand may share an address: one model in several quantizations, or on
several runtimes, or several models that take turns on one port. Only one runs there at a time;
the others are listed as stopped, with the one that runs. `provider start <name> --switch` stops
that one and starts this one (agents at work lose their model until it has loaded). Recipes do
not need to share: each has its own port.

A provider anywhere but on this computer is remote. A sandbox that names one sends the
conversation off this computer, so its sandbox file has to be accepted first. The secret is
given as a reference to where it is kept, never as the secret:

```bash
groundstop provider add hosted --url https://api.example.com/v1 --model example-large --secret env:EXAMPLE_KEY
```

Remote providers can be added and listed, but no sandbox can use one yet: the gateway does not
handle secrets.

## A smaller Mac

On 24, 32 or 36 GB the built-in `qwen4-iq2xs` is the model to use ("What you need" above). On
16 GB nothing built in fits, and the built-in recipes are the only models this project has
tuned. There are two ways to use Groundstop on such a Mac, or with any other model.

**Add a smaller GGUF model.** `groundstop model add <owner/repo>` picks the largest quantization
that fits your memory and refuses when none does; `--context` and `--lanes` make it smaller.
Then `model pull`, and `model check` to see whether it calls tools at all. Two things to know
about the recipe it writes:

- Its memory is an estimate from the model's header: the files, less what stays on disk
  (`on_disk_bytes` under `[shape]`), the KV cache and 1 GiB. For Qwen4 on llama.cpp it leaves
  out the engram table and counts 56 kB per token of context, which is what the server held
  when measured with up to 131,072 tokens and the MTP draft; the header alone says 20 kB. It
  is still an estimate, within about 1 GB of the built-in recipes' measured figures and too
  low beyond 200,000 tokens of pool. Write `memory` into your recipe from what you measure.
- `add` takes the largest quant that fits, so the model fills what models may use and may
  leave no room for a sandbox, which runs in what the model leaves. `add` says so when that
  happens. `--quant` with a smaller one, `--lanes`, `--context` and `--no-images` leave more:
  on a Mac with 24 GB, `--quant UD-IQ2_XS --lanes 2 --context 32768 --no-images` leaves room
  for one.
- With `--lanes 1` or several, llama.cpp is started with its host prompt cache off
  (`--cache-ram 0`): the cache would take up to 8 GiB that no figure counts.

**Run your own server and tell Groundstop where it is.** Start Ollama, LM Studio or any server
that speaks the OpenAI chat completions API (`POST /v1/chat/completions`) over plain HTTP on a
loopback address. Then either add it as a provider:

```bash
groundstop provider add mine --url http://127.0.0.1:11434 --model <the name your server answers to>
```

or write an `external` recipe, `recipes/mine.toml` in the state directory, which can also say
what the agent should be told:

```toml
id = "mine"
model = "<the name your server answers to>"
runtime = "external"
url = "http://127.0.0.1:11434"

[agent]
context_window = 32768
max_output_tokens = 8192
images = false
```

Groundstop never starts or stops such a server, and `model pull` has nothing to download for it.

**What Groundstop assumes about a model it does not know.** A model that is neither in the
catalog nor described by a recipe's `[agent]` table gets 32,768 tokens of context, replies of at
most 8,192 tokens, text only, and no thinking. That is safe and small. A provider added with
`provider add` for such a model gets exactly this, which is the reason to prefer a recipe: its
`[agent]` table is where you say more. If the server was started with less context than the
agent is told, the server's figure is used.

## A bigger Mac

On a Mac with 96 GB or more there is a larger model to try: **NemoChonk-Nano-95B-A7B**, the
preview of Mistral 5 Nano, a mixture-of-experts model of 95 billion parameters of which about
7 billion work on each token, with a vision tower. It is not built in, because no release of
llama.cpp can load it yet: the support was merged on 2026-12-17, after the newest release
(`b13435`). Until a release has it, it takes a llama.cpp you build yourself.

What this project measured on an M2 Max with 96 GB, with llama.cpp built from its `master`
branch at commit `0e66cad` (2026-12-18):

| | NemoChonk-Nano-95B-A7B MXFP4 | `qwen4s`, for comparison |
|---|---|---|
| Download | 63.3 GB | 37.9 GB |
| Memory when served | about 71 GB, 4 lanes sharing 262,144 tokens | 40.4 GB |
| Writing | 22 to 28 tokens a second | 74 |
| Reading a prompt | 385 tokens a second | 981 |
| `groundstop model check` | passed: tool calls, a thinking budget, an image in a tool result | passed |

It leaves a 96 GB Mac about 16 GB for sandboxes: six at their most. Whether it does an agent's
work better than Qwen4 was not measured; that it is about three times slower was. Its licence
is Mistral's own ("Mistral 5 ecosystem open weight"), not Apache-2.0: read `LICENSE.md` in its
repository before using it for more than trying it.

To use it:

1. Build `llama-server` from llama.cpp's source, at `master` or any commit after pull requests
   35028 and 35052. It needs Xcode's command line tools and CMake:

   ```bash
   git clone https://github.com/ggml-org/llama.cpp && cmake -S llama.cpp -B llama.cpp/build -DCMAKE_BUILD_TYPE=Release && cmake --build llama.cpp/build --target llama-server -j
   ```

2. Tell Groundstop about it as a runtime named `llama-next`, in the file
   `~/.local/state/groundstop/runtimes/llama-next.toml`, with the absolute path of your build:

   ```toml
   like = "llama.cpp"
   program = "/Users/you/llama.cpp/build/bin/llama-server"
   ```

3. Let it run. This shows what will run and asks:

   ```bash
   groundstop runtime trust llama-next
   ```

4. Add the recipe [recipes/nemochonk.toml](recipes/nemochonk.toml) (the Mac app's **Get** in
   Models › Discover does the same):

   ```bash
   curl -fsSL https://raw.githubusercontent.com/outback-yak/groundstop/main/docs/recipes/nemochonk.toml -o nemochonk.toml && groundstop model add nemochonk.toml
   ```

5. Download it, check it, and start it:

   ```bash
   groundstop model pull nemochonk
   ```

   ```bash
   groundstop model check nemochonk
   ```

   ```bash
   groundstop model start nemochonk --switch
   ```

- The model always thinks. Its template takes the levels low, high and max and has no "off",
  so with thinking off in Groundstop it thinks at its own default, which is high.
- When a llama.cpp release can load it, Groundstop will pin that release and build the recipe
  in. Your `llama-next` runtime and recipe keep working until you remove them.

## Not built

- Remote providers can be added and listed, but no sandbox can use one yet (SPEC section 18).
- A model server is not stopped when it has been idle.
- A recipe's layout (lanes, context) is not fitted to the computer's memory: each built-in
  recipe is sized for one size of Mac.
- `model add`'s memory estimate knows what stays on disk and what context costs only for the
  architectures this project measured on llama.cpp (Qwen4). For the others it is the files,
  the header's KV cache and 1 GiB, and it does not know what a draft head or a vision tower
  adds per token of context ("A smaller Mac").
- `model add` takes the largest quant that fits what models may use, not the largest that
  leaves room for a sandbox beside it. It says when none is left.
- `model check` measures memory as macOS's footprint, which leaves out model files that
  llama.cpp maps. It can raise a recipe's figure and cannot confirm one.
- `runtime update` does not compare the old and the new version for you. Run `model check`
  before and after.
- The web app lists models and downloads, starts and stops them. Adding a recipe is a command.
