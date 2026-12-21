---
name: small-steps
description: Work through a multi-step build one small, checked step at a time with a PLAN.md checklist. Use for any task with more than three steps, a whole new app, game or scene, or when earlier attempts went in circles.
---

# small-steps

Large one-shot builds drift. Work in steps you can check.

1. **Plan.** Write `PLAN.md`: a one-line goal, then 3-10 checkbox steps. Each step changes one thing a check can confirm ("the ground and lights render", not "make it look good").
2. **Do one step.** Make the smallest change that completes it. Prefer `edit` over rewriting a whole file.
3. **Check.** Run the project's tests, or the browser-check skill for anything with a page. Read the output.
{{- if .Host}}
4. **Record.** Tick the box and add one line under it: what changed and what the check said. Save a checkpoint (`checkpoint save "step: ..."`); do not commit to the user's repository unless they asked.
{{- else}}
4. **Record.** Tick the box and add one line under it: what changed and what the check said. Commit with git if the folder is a repository (`git add -A && git commit -qm "step: ..."`).
{{- end}}
5. **Repeat** from step 2.

## When stuck

- The same error after two fixes: stop editing. Read the file around the error line again, then write in PLAN.md what you think the cause is before trying again.
- Three failed attempts at one step: try a simpler way to reach the same goal, or move on and come back later. Write down what failed.
- Do not start a new step while the check still shows problems from the current one.
- Do not reason at length about code you have not read. Read it.
- An edit that does not apply means the file is not what you remember: read the lines again before the next edit.

## Finishing

Tick the last box, run every check once more, and end with: what was built, where it is, and what the checks said.
