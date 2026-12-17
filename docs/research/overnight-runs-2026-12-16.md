# What three overnight runs say about making the agent more capable

Date: 2026-12-16. Measured on the M2 Max (96 GB), with Qwen4-35B-A3B UD-Q4_K_XL in every run. The
sources are the event logs of the two Groundstop sandboxes (Kathmandu `349f11198a52`, flight sim
`995a984bc476`), the transcript of the prototype's zen-garden agent (`ac7476`), the Splash server
log, the prototype's other 7 agent transcripts, 9 other Groundstop sandboxes and the 4 December
eval results. For the other runs only counts were read, never messages. The two security sessions
(`1a258ccb5dfc` and `3965cbc3c196`) were left out entirely.

The model is not what held these runs back:
- tool calls were clean, so the kit's guards never fired once in the 1,277 calls of the two Groundstop runs;
- decoding stayed at 90–100 tok/s all the way to 350k tokens of context;
- the agent read screenshots and used them.

What held it back is what sits around the model:
- **Slow checking:** checking work in the browser took up to 92 % of tool time.
- **No sense of time:** it stopped by itself after 2.5 hours, or, when told to keep going, it slept for 2.7 hours.
- **Fragile editing:** it went around the edit tool, editing through bash, with nothing checking the syntax afterwards.
- **Skills off:** pi is launched with skills and project context files turned off.
- **Its own judgement:** it graded its own visuals and declared them done.

Each of these can be fixed without a different model.

## The runs

| | Zen garden (prototype, 7 Dec) | Kathmandu (15 Dec) | Flight sim (16 Dec) |
|---|---|---|---|
| Length of the one turn | 2 h 32 m | 2 h 29 m, ended by the agent | 8 h 01 m, of which 2 h 41 m `sleep` |
| Tool calls (failed) | 388 (8) | 196 (8) | 1,081 (21) |
| Edit tool / edits through bash | 14 / 93 | 84 / 3 | 19 / 219 |
| Edit tool misses | 1 | 6 (7 %) | 2 |
| Browser checks: runs, minutes | 43, 12 | 25, 99 | 142, 68 |
| Screenshots read | 71 | 28 | 102 |
| Tests run | — | — | 172 runs, 56 min |
| Compactions | 2 at ~232k | none, peak 247k | 4 at ~384k → ~30k |
| Output tokens (thinking) | 403k (183k) | 200k (112k) | 1.08M (607k) |
| Median decode | ~83 tok/s | 89 tok/s | 96 tok/s, 89 above 350k |
| Code | ~6,300 lines | ~2,180 lines | 8,464 lines, 42 tests |
| Kit interventions | — | 0 | 0 |
| Registry requests | — | 0 | 0 |

Other runs, counts only:
- **The 9 other Groundstop sandboxes** were short chats, with 0–20 tool calls each. Two counts matter:
  - a sealed sandbox tried a package registry 4 times and was blocked;
  - a gated one fetched 92 web pages with `curl`, because there is no web tool.
- **One sandbox (`ce94769ae792`, 8 Dec) ended `failed`:** its supervisor exited without stopping the machine.
- **The prototype's 8 agent runs:**
  - 48 edit-tool calls, but 140 edits through bash;
  - 136 screenshots read;
  - 10 model calls that failed, all timeouts or the 64 MiB body cap, both fixed since.
- **The 4 December eval suite** passed 117 of 120 runs, with a median of 11 s per task. It no longer tells
  configurations apart; the overnight runs do.

## What held the agent back

### 1. Checking work in the browser is slow
The guest renders WebGL on llvmpipe.
- **Kathmandu:** the old checker clicked every control and took 4–12 minutes a run, 99 of 108 tool minutes. The agent got only 174 model calls in 2.5 hours.
- **Flight sim:** the scenario checker (one URL, a timeline, about 30 s) and headless tests (about 20 s) gave 10–20 times more feedback rounds.

Without them, the zen-garden agent spent 21 minutes writing and running its own screenshot harnesses (`ab.mjs`, `shoot.mjs`, `verify.mjs`).

### 2. The agent edits through bash, and nothing checks the result
In the flight sim and the zen garden, 20–24 % of all tool calls were edits made through `python3 - <<EOF ... s.replace(...)` or `cat >`, against 2–5 % through the edit tool. The python patch is just as exact-match as the edit tool, but it can apply several replacements and assert on each, so the model prefers it.

The cost showed up in the flight sim's 15 bash calls that failed with `SyntaxError`, `TypeError` or tracebacks, for example a "stray braces removed" patch that left `autopilot.js` unparsable. A syntax check after every change to a file, however it was made, would catch these at once. The edit tool's own misses (6 of 84 in Kathmandu) get no hint about the closest lines.

### 3. No sense of time, and no way to keep going
- **Kathmandu:** the agent ended its turn after 2.5 hours, while still listing six weak spots.
- **Flight sim:** told not to stop before 8 hours, it "froze" at about 07:00 and then ran `sleep 1740`, `sleep 1500` and `sleep 1800`. That is 104 minutes of padding.
- **Its clock:** the guest clock is UTC, so its log and report said "14:08 → 22:09 UTC" when the user's time was 01:08 → 09:09.

### 4. Waiting on long jobs with `sleep`
The flight-sim agent started the slow checker with `nohup ... &` and then polled with `sleep 420`/`480`/`540`: 57 minutes in all. It had no way to wait until a job finished.

### 5. Every compaction costs about four minutes
pi's summary request does not reuse the cached prompt.
- **The summary request:** in each of the flight sim's 4 compactions, a 150–175k-token request arrived with only 64 tokens cached, so it took 181–213 s before its first token (about 820 tok/s of prefill).
- **The restart afterwards:** the new 37–43k context took another 38–45 s.

That is about 17 minutes of the night with no work done. Compaction itself worked: the agent re-read `TASK.md` and `PROGRESS.md` and carried on.

### 6. Skills and project instructions are switched off
`internal/driver/gondolin/gondolin.go:274` starts pi with `--no-skills --no-prompt-templates --no-context-files`. So:
- an `AGENTS.md` in the user's folder is ignored;
- no skills can be offered.

The `web-lab` project already has six skills that fit this work: page-check, threejs-scene, small-steps, web-research, landing-page and image-gen. Today every prompt has to carry the method itself, as `TASK.md` did.

### 7. Grading its own visuals in the same context
The flight-sim agent read 102 screenshots and still reported "DANPHE is complete" over visuals that stayed weak:
- smooth, blurry terrain;
- rivers as flat ribbons;
- snow drawn as squares;
- streaks across the night sky;
- opaque head-up display tapes.

The same model in a fresh context, asked only to criticise a screenshot against a checklist, would not share the builder's investment in its own work.

### 8. Smaller gaps
- **Lost history:** `.git` is never copied back (by design), so the flight sim's 64 commits are lost with the sandbox.
- **No web tool:** chat sandboxes fetch pages with `curl`.
- **Fonts:** no Devanagari font in the image. Kathmandu's labels drew as boxes.
- **Restarting a stopped sandbox sends `agent.task` again** (`internal/supervisor/supervisor.go:279–281`). After the Mac restarted, the Kathmandu sandbox got its whole task a second time.
- **`provider start --switch` loads the new model before stopping the old one.** For about 50 s on 16 Dec, both 40 GB models were loaded together: 11 % memory free, swap in use. `provider ls` still showed the old one "ready" during that time.

## What to build, ranked by gain for the effort

| # | Change | Where | Evidence above | Effort |
|---|---|---|---|---|
| 1 | Turn skills and context files on: a read-only Groundstop skill pack (browser-check, long-run discipline, three.js/web-game, web-research, visual-critique) plus the workspace's `AGENTS.md` and `.pi/skills` once the user has released them | gondolin driver flags, image, review queue | 6 | S |
| 2 | A scenario screenshot CLI in the image (`.check/check.mjs` generalised), taught by the browser-check skill | image + skill | 1 | S |
| 3 | Post-change syntax check: after each tool call, run `node --check`, `python -m py_compile` or `json` parsing on the files whose modification time changed, and report only errors. Through pi's `tool-override` hook, give the edit tool a fallback that ignores leading indentation, and make a miss return the closest region with line numbers | kit | 2 | S |
| 4 | A deadline and continuation: an optional `agent.until` in the sandbox file. When the agent ends its turn early, the supervisor sends "continue with the next item in PROGRESS.md". The kit puts elapsed and remaining time in its notes, and any `sleep` over 2 minutes is refused with a pointer to item 5. Set the guest clock to the Mac's time zone | sandbox file, supervisor, kit | 3 | S–M |
| 5 | Background jobs: `job_start`, `job_status`, and `job_wait` with a timeout that returns as soon as the job exits, with the tail of its output | kit (pi extension) | 4 | S |
| 6 | A fresh-context reviewer: a `review(images, checklist)` tool that runs a second pi in the same VM with no history and the same model, and returns a short critique | kit | 7 | S–M |
| 7 | Compaction that keeps the cache: summarise by appending the instruction to the conversation as it stands (cached prefix) instead of a re-serialised transcript, starting from pi's `custom-compaction.ts` example. Try `keepRecentTokens` at 60–80k instead of 20k | kit, pi settings | 5 | M |
| 7a | Update pi from 1.5.2 to 1.10.0 (see research), then rerun the adapter and kit tests | image, adapter | research | S–M |
| 8 | Return history: write `git bundle create .groundstop/history.bundle --all` into the change set at the end of each turn (a bundle is data, not hooks or config) | supervisor | 8 | S |
| 9 | Image additions: `font-noto-devanagari`, `font-noto-emoji`, `font-noto-cjk`, `imagemagick` (crop, zoom and compare screenshots), `jq`, `fd`, `sqlite`, `tmux`; and list `python3` explicitly. It is in today's image only as a dependency: the flight-sim agent ran it in 335 tool calls, but `DefaultPackages` does not name it | image | 8, 1 | S |
| 10 | Web search and fetch through the gateway: port web-lab's `webfetch` tools so requests go through the gateway and its log | kit, gateway | 8 | S–M |
| 11 | Bugs: replay of the task on restart, the supervisor exit that left `failed`, `--switch` stopping the old model first when both won't fit, the stale `provider ls` state | supervisor, provider | 8 | S each |
| 12 | Long-horizon evals: turn the three overnight prompts into graded tasks with automatic checks (tests, screenshot stats, the hidden-trap checklists) and 1–2 hour variants. Then compare kit toggles and pi versions on them, not on the saturated 11-second tasks | eval | eval saturation | M |
| 13 | A GPU for the guest (see research): if Chromium can draw WebGL on the host GPU, checks that take 30 s–12 min become seconds, and screenshots show real frame rates. It needs a libkrun build with GPU support, patched guest Mesa (Venus), and ANGLE on Vulkan, and it puts the host's GPU stack in reach of the guest, so it goes into the threat model first | driver, image, threat model | 1 | L, uncertain |

What not to do, because the runs gave no sign it would help:
- **More guards against bad tool calls:** zero trips in 1,277 calls.
- **More registry access:** unused in every overnight run.
- **A smaller context:** decoding barely slowed down to 350k.

### Built on 16 December

Items 1–5 and the task-replay bug from item 11 are in the tree, tested in a real VM by
`internal/eval/longrun_vm_test.go` (`go test -tags vm -run TestLongRun ./internal/eval/`):

- Skills and context files: pi loads `internal/piext/skills/` (browser-check, small-steps,
  long-run, threejs-scene) from the read-only mount, plus the workspace's `.agents/skills`,
  and reads the workspace's `AGENTS.md`. `.pi/skills` stays off: it needs project trust.
  web-research and visual-critique were left out: the first needs item 10, and the second is
  part of browser-check until item 6 exists.
- `pagecheck.mjs` in the same mount: the flight-sim checker made general (file or URL, key
  presses, clicks, page scripts, timed screenshots, overflow and broken images).
- Kit: syntax check after write, edit and bash (.js .mjs .cjs .json .py .sh and inline scripts
  and import maps in HTML); edits retried with indentation ignored when that finds one place;
  the closest lines after a miss; sleeps over two minutes refused; `job_start`, `job_wait`
  (which also lists jobs and only looks with a timeout of 0) and `job_stop`.
- `agent.until` (and `run --until`): the kit shows the time left every half hour, the settings
  name the deadline, and the supervisor tells an agent that went idle early to keep going,
  stopping after three continuations without a tool call. The guest's `TZ` is the Mac's, as a
  POSIX string (Node reads whole-hour zones only; musl reads all).
- A sandbox started again no longer gets its task again (`task_sent` in `state.json`).

## pi, skills and sandbox tooling (research)

Checked 2026-12-16. The pi tarballs for 1.5.2 and 1.10.0 were unpacked and compared. The other sources are linked.

### pi 1.10.0
pi is at **1.10.0** (11 Dec; [repository](https://github.com/earendil-works/pi), `packages/coding-agent`).

What changed after 1.5.2 that matters here:
- **1.9.1:** the system prompt names the model, because without that Qwen4 35B A3B "skipped reasoning on about half of its agent turns". Groundstop's runs are not affected: the server forces thinking on, and Qwen4 reasoned on 98–99 % of calls in both runs (174 of 177, and 1,053 of 1,061). The fix is still worth having.
- **1.10.0:** thinking levels are taken from the chat template, but only through pi's own llama.cpp provider. That is not checked against Groundstop's `sandbox` provider.
- **1.6.x:**
  - bash no longer answers "(no output)" when output ends in one very long line;
  - bash says why truncated output was not saved;
  - `read` no longer stores a stale "cannot see images" note.
- **1.8.0:** `appendUsage` lets a subagent extension report its tokens.

Breaking changes to check against the adapter and the kit:
- 1.6.0: component `render()` returns a readonly array, and `find` paths are relative to the search folder.
- 1.8.0: `SessionManager.open` places sessions differently.
- 1.10.0: codemode `reachesTools` changed.

What did not change since 1.5.2:
- **The edit tool is byte-identical.** It already forgives trailing whitespace, smart quotes, Unicode dashes and NFKC differences, but not leading indentation. A miss shows no nearest text.
- **Compaction defaults:** `reserveTokens` is 16,384 and `keepRecentTokens` is 20,000. That is exactly the ~384k → ~30k measured above.

What pi still does not have:
- **Clock or date** in the prompt.
- **A bash timeout or background jobs.**
- **Built-in plan, todo or subagent tools.** It ships only examples to build them from: `todo.ts`, `plan-mode/`, `subagent/`, `handoff.ts`, `custom-compaction.ts`, `tool-override.ts`, `git-checkpoint.ts`.

Skills follow the [Agent Skills spec](https://agentskills.io/specification). Only each skill's name, description and path go into the prompt, so a skill pack costs little context until a skill is used.

### Ready-made packages
The [pi package gallery](https://pi.dev/packages) has a package for most of the items above. None has been reviewed for safety, and the following were current on 16 Dec:

| Need | Packages |
|---|---|
| Diagnostics after edits | `pi-lens` 4.6.2 |
| Anchor-based edits | `pi-hashline-edit-pro` 7.2.1 |
| Structural search and rewrite | `@nicknisi/pi-ast-grep` 0.3.14 |
| Background jobs | `pi-better-background-tasks` 0.24.10 (its managed mode downloads a runtime) |
| Todo list that survives compaction | `@juicesharp/rpiv-todo` 2.16.0 |
| Subagents | `pi-subagents` 0.90.0 |
| Compaction without a model call | `@sting8k/pi-vcc` 0.13.1 |
| Starting a fresh context with budget reminders | `pi-posthorse` 0.10.78 |
| Image crop, zoom or diff | none found |

Most of what the runs need is a few dozen lines on top of pi's own examples: time, sleep and jobs; the syntax check; the reviewer. Writing them into the kit keeps third-party code out of a sandbox whose job is to contain code. For anything bigger, take the packages as references, not dependencies.

### What other agent sandboxes ship
- **[codex-universal](https://github.com/openai/codex-universal):** Python 3.10–3.14 with uv and ruff, Node 18–24, Go, Rust and Java. Also ripgrep, fd, jq, sqlite3, universal-ctags, inotify-tools and build-essential.
- **[Claude Code on the web](https://code.claude.com/docs/en/cloud-environments):** Ubuntu 24.04 with Python and uv, Node 22/24, Chrome for Testing, Docker, PostgreSQL, Redis, gh, jq, yq, ripgrep and tmux.
- **[E2B base](https://docs.e2b.dev/template/base-image):** Debian with Python, Node, git, curl, build-essential and gh.
- **[Daytona](https://www.daytona.io/docs/en/snapshots):** language servers as well.

All of them treat Python, jq, a job runner (tmux) and a browser as standard. Groundstop's image has the browser and, unlisted, Python. The Ubuntu/Debian image in the December harness study (its item 6) remains the bigger version of item 9 above.

### A GPU in the guest
The path is the guest's Mesa Venus Vulkan driver → libkrun's virtio-gpu → virglrenderer → MoltenVK → Metal.
- **Speed reported:** on an M1 Max with krunkit, a 300k-triangle scene ran at 60 fps against 3.9 fps on llvmpipe ([agentbox #464](https://github.com/leciric/agentbox/pull/464)). three.js scenes also reached about 60 fps.

What it took:
- a libkrun with the 16 KiB-page fix (PR #886, Oct 2026; [write-up](https://gruchalski.com/posts/2026-10-30-gpu-in-a-vm-on-apple-silicon/));
- Mesa with the matching fix (MR #44783, aimed at 26.3);
- a Mesa patch so ANGLE runs without dma-buf;
- Chromium on ANGLE-over-Vulkan. Zink lacks WebGL there ([helix #3371](https://github.com/helixml/helix/pull/3371)).

Gotchas reported:
- WebGL2 flat varyings take the wrong vertex.
- Timer queries hung until another patch.
- Repeated GPU crashes eventually hung a VM.

Groundstop's starting point: Gondolin's runner has no GPU option at all, and Alpine has `mesa-vulkan-virtio` only on edge. All the evidence is community pull requests and blog posts.

### Techniques for local models
- **Edits:** tolerant matching consistently matters. Aider reports 9 times more edit errors without it ([aider](https://aider.chat/docs/unified-diffs.html)). Anchor-based "hashline" edits helped weak models most in one benchmark run by their author ([stencil](https://stencil.so/blog/the-harness-problem)); a smaller replication found less effect.
- **Time:** agents misjudge elapsed time, and removing timestamps doubled their error in an August 2026 study ([LessWrong](https://www.lesswrong.com/posts/eAbuPXbjakop5rSJx/your-agents-are-not-time-aware)). That supports item 4.
- **Checks after editing:** lint-gated edits were part of SWE-agent's gains ([arXiv 2405.15793](https://arxiv.org/abs/2405.15793)). That supports item 3.
- **Plan files:** a rewritten todo file keeps the goal near the end of the context ([Manus](https://manus.im/blog/Context-Engineering-for-AI-Agents-Lessons-from-Building-Manus)). The runs already did this by instruction (`PROGRESS.md`); a skill would make it the default.

## How to measure the changes

Run each change as a toggle against the long-horizon tasks (item 12):
- three runs per configuration, on the charger, with nothing else on the GPU;
- record wall time, model and tool minutes, sleep minutes, edit misses, syntax errors, compactions and their cost, and the rubric score.

The flight-sim log already gives a baseline for every number in the table above.
