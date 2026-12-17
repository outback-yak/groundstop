---
name: long-run
description: How to work for hours on one task, such as an overnight build or a polishing session with a deadline - keep a plan and a progress log that survive summaries, commit working states, run long commands as background jobs, never sleep to pass time, and keep finding the next improvement. Use when the task says to work for a long time or until a time, or when you are told time is left.
---

# long-run

A long session is many short loops of build, check, look, improve. What breaks long sessions: losing track after the conversation is summarised, breaking working code and not noticing, sleeping or idling to pass time, and stopping early.

## Files that keep you on track

- `PLAN.md`: the goal, the requirements, and a checklist. Update the checklist as you go.
- `PROGRESS.md`: a dated log, newest at the top. After each step: the time (`date +%H:%M`), what changed, what the check said, and what comes next.
- After a summary of the conversation, or when unsure what you were doing, read both files before anything else.

## The loop

1. Pick the most valuable unfinished item: first anything broken, then missing requirements, then what looks or plays worst.
2. Make one focused change.
3. Check it: tests, the syntax note the kit adds after edits, and the browser-check skill for pages. Look at screenshots if you can read images.
4. If it works, commit: `git add -A && git commit -qm "<what>"` (run `git init` once if the folder is not a repository). If it broke something and the fix is not quick, `git checkout -- <file>` and try another way.
5. Log it in PROGRESS.md and go back to 1.

## Time

- `date` gives the time. The deadline, if there is one, is in the `[Groundstop]` settings message, and kit notes say how much time is left.
- Never sleep or wait to pass time: the sandbox refuses long sleeps. There is always something to improve.
- Out of ideas? Take fresh screenshots, write the five weakest things you see into PLAN.md, and start on the worst. Other sources: missing requirements, error handling, performance, tests, accessibility, documentation.
- In the last 15 minutes: no big changes. Make sure everything runs, the checks pass, and README and PROGRESS.md say what was done and how to use it.

## Long commands

- A command that may take more than about two minutes (a dev server, a big build, a long test run) goes in a background job: `job_start`, then `job_wait` with a timeout, and `job_stop` when done. A plain bash call that runs too long blocks you.
- Servers you start for checking: stop them when the check is done.

## Habits

- Edit with `edit`, in small pieces. Do not rewrite a large working file from memory.
- Keep files under about 800 lines; split modules when they grow.
- Read an error's file and line before changing code.
- Do not stop to ask the user questions during a long run unless you truly cannot continue; make a sensible choice, note it in PROGRESS.md, and carry on.
