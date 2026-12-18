---
title: Your own model or model server
description: Add a model from Hugging Face, point Groundstop at a model server you run, choose which model a sandbox uses, and what to do on a Mac with 16 GB.
---

A sandbox's agent needs a model to talk to. Three are built in, one model at three sizes for
Macs from 24 GB up, and `groundstop setup` picks the one that suits yours. This page is for
everything else: another model from Hugging Face, or a model server you already run.

Two words first. A **recipe** describes one model that Groundstop downloads and serves: its
files and their checksums, the runtime that serves it, and with what values. A **provider** is
any model endpoint. Every recipe is also a provider of the same name; a server you run yourself
is a provider without a recipe.

```bash
groundstop model ls
```

lists the models with whether each is downloaded and running, the size of its files and the
memory it needs.

## Add a model from Hugging Face

```bash
groundstop model add <owner/repo>
```

`add` makes a recipe for a GGUF repository without downloading the model. It picks the largest
quantization that fits in 85% of this computer's memory together with its context, shows what
it found, and asks before it writes the recipe. `groundstop model add --help` lists what you
can change: the quantization, the context, the runtime and more.

Then download it, check it, and start it:

```bash
groundstop model pull <id>
```

```bash
groundstop model check <id>
```

```bash
groundstop model start <id>
```

- `pull` checks every file against its checksum. Run it again to follow a download or to resume
  one that stopped.
- `check` tries the model the way an agent uses it: a tool call and a second one after its
  result, thinking, an image when the model reads images, then speed and memory. It says whether
  agents will stumble, and is not a benchmark.
- `add` handles GGUF repositories only. A recipe for anything else is written by hand.

To change how a model is served, edit its recipe and check it again:

```bash
groundstop model edit <id>
```

## Use a model server you run

Start Ollama, LM Studio, or any server that speaks the OpenAI chat completions API
(`POST /v1/chat/completions`) over plain HTTP on a loopback address. Then tell Groundstop where
it is:

```bash
groundstop provider add mine --url http://127.0.0.1:11434 --model <the name your server answers to>
```

Groundstop uses such a server as it is, and never starts or stops it. `--model` names the model
to ask for; a sandbox cannot start without it.

Groundstop assumes little about a model it does not know: 32,768 tokens of context, replies of
at most 8,192 tokens, text only, and no thinking. To say more, describe the server in a recipe
instead: a file `recipes/mine.toml` in the state directory (`~/.local/state/groundstop`).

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

If the server was started with less context than the agent is told, the server's figure is used.

## Have Groundstop start your server

Give `provider add` the command that starts the server, after `--`. Groundstop then starts and
stops it for you with `groundstop provider start`, `stop` and `log`:

```bash
groundstop provider add local --url http://127.0.0.1:8080 --model <model name> -- /path/to/start-model-server
```

## Choose which model a sandbox uses

A sandbox file may name a provider:

```toml
[model]
provider = "mine"
```

When it names none, the sandbox uses the only local provider there is; else the one whose model
server Groundstop runs, so starting a model is choosing it; else the default. The default is
named in `config.toml` in the state directory:

```toml
[models]
default = "qwen4"
```

## On a Mac with 16 GB

Nothing built in fits: the smallest built-in model needs 24 GB. The built-in recipes are the
only models this project has tuned. Both ways above work on such a Mac, and both leave the
choice of model to you:

- **Add a smaller GGUF model.** `groundstop model add <owner/repo>` picks the largest
  quantization that fits your memory and refuses when none does; `--context` and `--lanes` make
  it smaller. Then `model pull`, and `model check` to see whether it calls tools at all.
- **Run your own server**, and add it as a provider or an `external` recipe.

`groundstop setup --model none` sets up everything but the model, for when you run a server
yourself.

## Files you already have, and tokens

- `groundstop model pull <id> --from <dir>` looks under a folder for files with the right name
  and size, checks each by its checksum, and links it into place. It downloads nothing.
- A private or gated repository needs a Hugging Face token. The daemon is a login service and
  does not have your shell's variables, so download in the command itself:

```bash
HF_TOKEN=<your token> groundstop model pull <id> --here
```

## Not built yet

A provider anywhere but on this computer is remote. One can be added and listed, but no sandbox
can use one yet.

## More

[Models](../../reference/models/) is the reference: what a recipe says, runtimes, how a download
works, starting and stopping, and what each built-in model needs.
