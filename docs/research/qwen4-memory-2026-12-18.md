# Qwen4 at 2 bits against 4 bits, and what a served model really holds in memory

Date: 2026-12-18. Measured on the M2 Max (96 GB), High Power, on its charger, with llama.cpp
`b13026` and Splash `1.8.1-m1`, the runtimes Groundstop installs. NemoChonk was served by
llama.cpp built from `master` at `0e66cad`.

Two questions, asked before Groundstop was first shared: which model should a Mac with 24 or
32 GB get, and are the memory figures in the recipes true. The built-in recipes, the README's
"Which Mac?" and `groundstop setup`'s advice follow from what is here.

## In short

- **Qwen4-35B-A3B at 2 bits (Unsloth UD-IQ2_XS) works and fits a 24 GB Mac.** In the 20-task
  suite it passed as many tasks as the 4-bit quant (39 of 40 each) and called tools as cleanly.
  It wrote 73% more tokens to get there, and took about 1.5 times as long.
- **The recipes' memory figures were wrong, by a lot.** `qwen4` said 25.6 GB, which was the size
  of two of its files. Served as the recipe said, with 8 lanes sharing 524,288 tokens, it held
  71.5 GB.
- **On llama.cpp, memory grows faster than the context.** The same 4-bit files held 28.7 GB with
  2 lanes sharing 65,536 tokens.
- **4 bits do not fit a 32 GB Mac** with room for a sandbox. The smallest useful layout holds
  28.7 GB of the 29.2 GB that Groundstop lets models use there.
- **Splash holds far less at long context:** 40.4 GB for 8 lanes of 400,000 tokens.
- **macOS's `footprint` of a llama.cpp server leaves out its weights.** `groundstop model check`
  measured 2.5 GB for a server that held 16.9 GB.

## The 2-bit quant against the 4-bit one

Both are Unsloth's dynamic quants of the same model, served alike: f16 KV, the MTP draft at
depth 2 with n-gram lookup, the n-gram table read from disk, the vision tower loaded. The 2-bit
shard is Unsloth's revision of 2026-12-09, which carries Qwen's MTP update of 2026-12-07; the
4-bit shard is the upload of 2026-12-04 with the older MTP head, so draft acceptance may differ
a little between the two.

### The eval suite: 20 tasks in real sandboxes, twice

`groundstop-eval run --configs kit`: thinking at medium, the kit on, one sandbox at a time,
15 minutes per task, two rounds per quant in the order 2-bit, 4-bit, 4-bit, 2-bit.

| | 2 bits (UD-IQ2_XS) | 4 bits (UD-Q4_K_XL) |
|---|---|---|
| Passed | 39 of 40 | 39 of 40 |
| Output tokens | 76.4k | 44.1k |
| Wall time, first round | 638 s | 416 s |
| Wall time, both rounds | 1,606 s | 950 s |
| Tool calls | 205 | 183 |
| Tool errors (a command failed, a file was missing) | 13 | 8 |
| Model calls | 231 | 213 |
| Tool calls the kit repaired, format errors, loops | 0 | 0 |

- Each quant failed one task, a different one, and passed it in its other round. The 2-bit quant
  never wrote `top_customers.sql` in one round of `sql-top-customers`; the 4-bit quant used
  Linux `stat` flags in one round of `shell-rotate-logs`.
- The 2-bit quant spent its extra tokens on the harder tasks: about 7k tokens on `perf-dedupe`
  where the 4-bit quant wrote 1k to 3k, and about twice as many on `log-p95`, `svg-chart` and
  `write-tests`. On short, mechanical tasks the two were level.
- The second round ran under thermal pressure, which stretched its wall times, the 2-bit
  quant's most. Pass counts and tokens are not affected. The first round is the fair time.
- **Both quants sometimes skip a tool call.** `groundstop model check` asks for one file, gives
  its content, and expects a call for a second file. Run repeatedly with the built-in recipes,
  the model answered with a made-up value instead of calling the tool in 3 of 13 runs at 2 bits
  and in 2 of 7 runs at 4 bits. The check asks at low thinking; one run of it says little.
- **What this does not show.** The tasks take 10 to 40 seconds each, and both quants are near
  the ceiling, so the suite measures effort more than ability. Whether the 2-bit quant drifts
  over a run of hours and 100k tokens was not tested. gpt-oss-20b, the other candidate for a
  24 GB Mac, was not run.

### Speed on the M2 Max

Two interleaved rounds, one lane, 65,536 tokens of context, median tokens a second.

| | 2 bits | 4 bits | 2 bits against 4 |
|---|---|---|---|
| Writing code | 70.7 | 66.3 | +7% |
| Writing prose | 61.0 | 56.0 | +9% |
| Writing JSON | 77.0 | 69.0 | +12% |
| Writing a file edit | 79.7 | 71.3 | +12% |
| Reading 2.3k tokens | 809 | 836 | −3% |
| Reading 9.1k tokens | 791 | 830 | −5% |
| Reading 34k tokens | 768 | 799 | −4% |

The M2 Max has memory bandwidth to spare for a model with 3B active parameters, so halving the
weights buys little here. On a Mac with less bandwidth the gain in writing should be larger;
that was not measured. Speed per token being about equal, the 73% more tokens are what make the
2-bit quant slower at a task.

## Memory

### How it was measured

The figure is **wired memory**: the rise in the system's "pages wired down" (`vm_stat`) from
before the server started to after it had read a prompt of 34,000 tokens and, where it reads
images, one image. It fell back to its starting value when the server stopped. The first three
rows are from the 2-bit test, which read wired memory the same way.

The other ways of counting each miss something for a llama.cpp server:

| For the 4-bit model with 8 lanes sharing 524,288 tokens | |
|---|---|
| Wired | 71.5 GB |
| Resident size of the process | 46.1 GB |
| macOS `footprint` of the process | 17.5 GB |
| The recipe's `memory`, before this | 25.6 GB |

- llama.cpp maps its model file and hands it to the GPU as it is. `footprint` does not count
  mapped files, so it leaves out the weights. For the 2-bit model with 2 lanes it said 2.5 GB.
- The resident size counts the weights, and also the parts of the n-gram table that were read
  from disk, which macOS can drop again. It does not count what the GPU driver wires on top.
- For Splash the three agree: 40.4 GB wired, 40.2 GB of footprint.

### What each layout held

All with f16 KV and the MTP draft, on llama.cpp unless said otherwise.

| Files | Lanes and context | Vision tower | Wired |
|---|---|---|---|
| 2 bits | 1 lane of 65,536 | no | 16.4 GB |
| 2 bits | 1 lane of 65,536 | yes | 18.7 GB |
| 2 bits | 1 lane of 131,072 | yes | 21.8 GB |
| 2 bits | 2 lanes sharing 65,536 | no | **16.9 GB** (`qwen4-iq2xs`) |
| 2 bits | 2 lanes sharing 65,536 | yes | 18.9 GB |
| 2 bits | 2 lanes sharing 131,072 | yes | 22.6 GB |
| 4 bits | 2 lanes sharing 65,536 | no | 28.7 GB |
| 4 bits | 3 lanes sharing 131,072 | yes | **35.2 GB** (`qwen4`) |
| 4 bits | 4 lanes of 131,072 sharing 196,608 | yes | 38.5 GB |
| 4 bits | 4 lanes of 131,072 sharing 262,144 | yes | 43.1 GB |
| 4 bits | 8 lanes of 262,144 sharing 524,288 | yes | 71.5 GB |
| 4 bits, on Splash | 8 lanes of 400,000 | yes | **40.4 GB** (`qwen4s`) |

- **The weights** on the GPU are 13.0 GB at 2 bits and 24.7 GB at 4 bits. The 11.5 GB n-gram
  table stays on disk and is not in these figures.
- **The vision tower** costs about 2 GB: 0.9 GB of weights and its buffers.
- **Context** costs about 4 GB for 2 lanes sharing 65,536 tokens, and more per token as the pool
  and the lanes grow: about 56 kB per token of pool between 65,536 and 131,072, and over 100 kB
  between 262,144 and 524,288 with 8 lanes. The recipes assumed 20 kB
  (`kv_bytes_per_token_f16`), which is what the model's header says for the KV cache alone. The
  MTP draft keeps a cache of its own, and every lane costs memory for the context it may reach,
  whatever the pool it shares.
- **A lane** costs about 0.5 GB at 65,536 tokens and about 0.9 GB at 131,072.

### What it leaves on each Mac

Groundstop lets models use 85% of memory. A sandbox takes 2.6 GB at its most with the default
setting. These are sums on the figures above, not runs on such Macs.

| Mac sold with | Models may use | `qwen4-iq2xs`, 16.9 GB | `qwen4`, 35.2 GB | `qwen4s`, 40.4 GB |
|---|---|---|---|---|
| 24 GB | 21.9 GB | 5.0 GB left: 1 sandbox | does not start | does not start |
| 32 GB | 29.2 GB | 12.3 GB: 4 | does not start | does not start |
| 36 GB | 32.9 GB | 15.9 GB: 6 | does not start | does not start |
| 48 GB | 43.8 GB | 26.9 GB: 10 | 8.6 GB: 3 | 3.4 GB: 1 |
| 64 GB | 58.4 GB | 41.5 GB: 16 | 23.2 GB: 9 | 18.0 GB: 7 |
| 96 GB | 87.6 GB | 70.7 GB: 27 | 52.4 GB: 20 | 47.2 GB: 18 |

- **24 GB:** 2 bits, without the vision tower. With it the model holds 18.9 GB and leaves 3 GB,
  which is one sandbox with nothing to spare.
- **32 GB:** the 4-bit model's smallest useful layout, text only, holds 28.7 GB and leaves
  0.5 GB. So a 32 GB Mac gets the 2-bit model too. There is room there for the vision tower and
  131,072 tokens (22.6 GB), which the built-in recipe does not use, because a recipe has one
  layout. A quant between the two (Unsloth has UD-IQ3_XXS at 17.2 GB and UD-Q3_K_XL at 19.4 GB
  for the GPU) would fit with a sandbox or two; none was downloaded or run.
- **48 GB:** the 4-bit model on llama.cpp with 3 lanes sharing 131,072 tokens. Splash starts
  there and leaves room for one sandbox.
- **64 GB and more:** Splash.

## NemoChonk-Nano-95B-A7B on 96 GB

Mistral 5 Nano's preview, `ggml-org/NemoChonk-Nano-95B-A7B-Preview-GGUF`, MXFP4 with the BF16
vision tower, 63.3 GB of files. No llama.cpp release loads it: the support was merged on
2026-12-17 after `b13435`, the newest release on 2026-12-18.

| Served with 4 lanes of 131,072 tokens sharing 262,144, MTP draft, vision tower | |
|---|---|
| Wired | 70.3 GB (67.0 GB with 2 lanes sharing 131,072) |
| Writing | 22 to 28 tokens a second |
| Reading | 385 tokens a second over 6k tokens, 337 over 33k, 241 over 106k |
| `groundstop model check` | passed: two tool calls, a thinking budget, an image in a tool result |
| Recall over a long prompt | three codes placed at 4%, 50% and 96% of a prompt of 105,972 tokens: all three returned, with the MTP draft on |

- One real sandbox ran on it, sealed, through pi: a task of 16 tool calls (write, edit, bash, the
  page checker, reading its own screenshot) finished in 160 seconds with nothing repaired.
- It is about a third as fast as Qwen4 on Splash on this Mac (74 tokens a second writing,
  981 reading). Whether it does an agent's work better was not measured: no eval suite was run.
- Its template takes `reasoning_effort` low, high or max and has no way to turn thinking off.
- The recipe is `docs/recipes/nemochonk.toml`, for a runtime that is the user's own build of
  llama.cpp (`like = "llama.cpp"`).

## What changed in Groundstop

- Built-in recipes: `qwen4-iq2xs` is new; `qwen4` went from 8 lanes sharing 524,288 tokens to
  3 lanes sharing 131,072; all three carry their measured `memory` and a `prefer` that orders
  them for `groundstop setup`.
- A measurement from `model check` can raise a recipe's memory and no longer replaces an
  estimate with the smaller footprint.
- `groundstop setup` suggests the best model that leaves room for two sandboxes, where it used
  to want room for four, and the best is the one the recipes prefer.
- llama.cpp is started with its host prompt cache off (`--cache-ram 0`) with one lane too. The
  cache defaults to 8 GiB that no figure counted.
- The agent is told that a model reads no images when its server was started without the
  vision tower.
- A runtime file with `like = "llama.cpp"` runs another build of `llama-server` with the
  built-in arguments.

## Not done

- No run on a Mac with 24, 32, 48 or 64 GB. What macOS itself needs there, how fast the n-gram
  table is read when little memory is left to cache it, and whether the GPU's own limit is
  reached before Groundstop's 85% are not known.
- No long agent run on the 2-bit quant, and no sandbox run on the built-in `qwen4-iq2xs` recipe
  as it is now, without the vision tower: the eval above served the 2-bit files with it. The
  recipe passed `groundstop model check`, and its server reports that it reads no images.
- `model add` estimated memory from the model's header, counted the n-gram table that stays
  on disk, and took 20 kB per token of context for Qwen4. (Changed later the same day: it
  leaves the table out and counts 56 kB per token for this architecture on llama.cpp;
  docs/MODELS.md, "Adding a model from Hugging Face".)
- `model check` still reads `footprint`.
- A recipe's layout is not fitted to the computer.
