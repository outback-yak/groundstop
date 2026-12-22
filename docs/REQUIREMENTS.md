# Requirements

Which Mac Groundstop runs on, which model suits it, and what the model and the sandboxes take from
its memory.

## Which Mac?

Real sandboxes need a Mac with Apple silicon, M1 or newer. How much memory it has decides the
model, and the model decides how many sandboxes fit beside it. `groundstop setup` makes this
choice for you; this is what it chooses and why.

The recommended model is **Qwen4-35B-A3B**, in the largest form that leaves room for sandboxes.
Its three recipes are built in. On 96 GB there is room for a larger model as well.

| Your Mac | Start with | What it is | Download | Memory when served | Left for sandboxes |
|---|---|---|---|---|---|
| 24 GB | `qwen4-iq2xs` | 2 bits, text only, 65,536 tokens of context | 24.5 GB | 16.9 GB | about 5 GB: one sandbox |
| 32 or 36 GB | `qwen4-iq2xs` | the same | 24.5 GB | 16.9 GB | about 12 GB: four sandboxes |
| 48 GB | `qwen4` | 4 bits, reads images, 131,072 tokens of context | 37.1 GB | 35.2 GB | about 8.6 GB: three sandboxes |
| 64 GB | `qwen4s` | the same 4-bit files on Splash: faster, 400,000 tokens of context | 37.9 GB | 40.4 GB | about 18 GB: seven sandboxes |
| 96 GB or more | NemoChonk-Nano-95B-A7B, a preview with a setup of its own (below); `qwen4s` out of the box | Mistral's 95B model at 4 bits, reads images, 131,072 tokens of context | 63.3 GB | about 71 GB | about 16 GB: six sandboxes |
| 16 GB | a small model you serve yourself: "A smaller Mac" in [MODELS.md](MODELS.md) | | | | |

- **"Memory when served" is measured**, on an M2 Max, as the memory the model server holds after
  a long prompt. **"Left for sandboxes" is a sum**, not a run on each size of Mac: what
  Groundstop's rule leaves of 85% of memory after the model, with each sandbox counted at its
  most (2.6 GB at the default setting). "Memory" below has the measurements.
- **What 2 bits cost.** In this project's 20-task suite the 2-bit model passed as many tasks as
  the 4-bit one (39 of 40 each) and called tools as cleanly, but it wrote 73% more tokens and
  took about 1.5 times as long for the same work. The tasks take under a minute each, so this
  says nothing yet about runs of hours. It is served without the vision tower to save 2 GB, so
  the agent reads no screenshots. The numbers are in
  [docs/research/qwen4-memory-2026-12-18.md](research/qwen4-memory-2026-12-18.md).
- **Why not 4 bits on 32 GB.** The 4-bit weights alone put 24.7 GB on the GPU. Served with the
  smallest useful context and no vision tower they held 28.7 GB, which leaves a 32 GB Mac no
  room for a sandbox.
- **`qwen4s` runs on an unofficial fork of Splash** for M1 and M2 Macs that one person
  publishes, and needs macOS 26.4 or newer. It writes about 1.6 times as fast as llama.cpp and
  holds eight conversations of 400,000 tokens in the memory llama.cpp needs for three of
  131,072. If you would rather use the official runtime, `qwen4` runs on any Mac from 48 GB up.
- **NemoChonk-Nano-95B-A7B on 96 GB or more** is Mistral's 95-billion-parameter preview. It is
  not built in yet, because no llama.cpp release can load it: it takes a llama.cpp you build
  yourself and a recipe you copy, five steps in "A bigger Mac" in
  [MODELS.md](MODELS.md). `groundstop setup` therefore suggests `qwen4s` there. On an
  M2 Max it passed Groundstop's model check and ran a sandbox's task, and it writes about a
  third as fast as `qwen4s`; whether it does an agent's work better was not measured.

Any other GGUF model is one command away (`groundstop model add <owner/repo>`), and a model
server you run yourself can be used as it is ([MODELS.md](MODELS.md)).

## What you need

**Real sandboxes run on macOS on Apple silicon, and nowhere else yet.** The `gondolin` driver is
the only virtual machine driver there is. On an Intel Mac or on Linux the code builds, but there
is no driver: only the two-minute demo in [DEVELOPMENT.md](DEVELOPMENT.md) works there, and it uses the fake driver, which
isolates nothing.

On a Mac with Apple silicon you need:

- **Nothing else to install first.** A release is one download: the Mac app's disk image, which
  carries the `groundstop` command and the virtual machine engine, already built; or, for the
  command line alone, the same command and engine as a tarball. No Go, git, Rust or Homebrew.
  (Building from a checkout instead needs Go, git and Rust's `cargo`: [INSTALL.md](INSTALL.md).)
- **macOS 26 (Tahoe) or newer for the app.** The command line needs no particular version
  beyond what the engine needs; `qwen4s` needs macOS 26.4 ("Which Mac?").
- **A model that fits your memory.** "Which Mac?" above says which to start with. Groundstop
  downloads it, checks every file against its checksum, and serves it for you.
- **Memory for the model and the sandboxes together.** "Memory" below has the figures.
- **Disk** for that model, and for the sandboxes: the disk every sandbox starts from is an 8 GB
  sparse file, of which each sandbox gets a copy-on-write clone. Each sandbox's machine gets
  4 virtual CPUs and 2G of memory unless its sandbox file says otherwise.

## Memory

Groundstop starts a model only when it fits in 85% of the computer's memory beside the models
that already run, and leaves the other 15% to macOS. **Sandboxes are not part of that check.**
What is left of the 85% after the model is yours to budget, and nothing stops you from starting
more sandboxes than fit.

What one sandbox takes from the computer, measured with the `gondolin` driver in December 2026:

| | Memory |
|---|---|
| The daemon and the web app, together | under 50 MB |
| A sandbox that has just started | about 0.2 GB |
| A sandbox whose agent is idle | about 0.4 GB |
| A sandbox with its browser open on one page | about 1.6 GB |
| A sandbox at most | its memory setting and about 0.4 GB more: 2.6 GB at the default of 2G |

- **The memory setting is a ceiling, not a reservation.** A sandbox takes what it has used, so a
  larger setting costs almost nothing until the agent needs it.
- **A running sandbox does not give memory back.** What it takes stays at the most it ever
  used, also after the browser is closed or a build has ended. Stopping the sandbox frees it.
  Whether macOS can take some of it back when memory runs short was not tested.
- **There is no swap in a sandbox.** A program that asks for more than the setting fails in the
  sandbox, and the computer is not affected.
- **2G is tight for the browser and a build at once.** Chromium alone took about 0.7 GB with one
  page open. Give such a sandbox more in its sandbox file: `memory = "4G"` under `[resources]`.

What a built-in model holds when it is served, measured on an M2 Max in December 2026 as the
memory the server keeps wired after a prompt of 34,000 tokens (and an image, where it reads
them):

| Model | Served as | Memory |
|---|---|---|
| `qwen4-iq2xs` | 2 lanes sharing 65,536 tokens, text only | 16.9 GB |
| `qwen4` | 3 lanes sharing 131,072 tokens, with the vision tower | 35.2 GB |
| `qwen4s` | 8 lanes of 400,000 tokens, with the vision tower | 40.4 GB |

- **Context is what costs.** On llama.cpp, memory grows faster than the context: the 4-bit
  model held 28.7 GB with 2 lanes sharing 65,536 tokens and 71.5 GB with 8 lanes sharing
  524,288. The recipes are sized so that each fits the Mac it is meant for; a larger context is
  a line in the recipe (`groundstop model edit`) once you know your memory allows it.
- **The 11.5 GB table in every Qwen4 download stays on disk.** It is read as it is needed and
  is not part of these figures, but it is faster when macOS has memory left to cache it.

What is left for sandboxes after the model, by the 85% rule. These are sums on the figures
above, not runs on such Macs. All figures are in billions of bytes, as the models' sizes are; a
Mac sold with 32 GB has 34.4 of them.

| Mac | With `qwen4-iq2xs` | With `qwen4` | With `qwen4s` |
|---|---|---|---|
| 24 GB | about 5 GB: one sandbox | does not start | does not start |
| 32 GB | about 12 GB: four sandboxes | does not start | does not start |
| 48 GB | about 27 GB | about 8.6 GB: three sandboxes | about 3.4 GB: one sandbox |
| 64 GB | about 41 GB | about 23 GB: nine sandboxes | about 18 GB: seven sandboxes |
| 96 GB | about 71 GB | about 52 GB | about 47 GB |
