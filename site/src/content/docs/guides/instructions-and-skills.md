---
title: Instructions and skills
description: What the agent in a sandbox knows about your project - AGENTS.md, skills in .agents/skills, the skills Groundstop adds, and what is left out on purpose.
---

The agent in a sandbox reads your project's own instructions and skills, as it would on your
computer. They come in with the copy of the folder. They steer the agent; they decide nothing
about what it can reach. That is the [sandbox file](../sandbox-file/)'s part.

## Give the agent instructions

Put an `AGENTS.md` (or `CLAUDE.md`) in the project folder. The agent reads it, as it would on
your computer: how to run the tests, what not to touch, how you like changes made.

## Add a skill

A skill is a folder with a `SKILL.md` in the project's `.agents/skills`:

```text
your-project/
  AGENTS.md
  .agents/
    skills/
      release-notes/
        SKILL.md
```

The agent reads a skill when a task matches it, so a skill costs nothing in a task it does not
fit.

## The skills Groundstop adds

Every sandbox has a few skills of Groundstop's own, read-only:

- checking web pages in the sandbox's browser, with a checker that prints errors and what its
  screenshots show;
- working in small, checked steps;
- long runs;
- three.js scenes.

## What a sandbox does not load, on purpose

pi's extensions, prompt templates and skills from outside the project are not loaded. The agent
runs with Groundstop's own extension and nothing else, so that what it can reach is decided by
the sandbox file and not by something a project brought along.

## When the agent changes its own instructions

Instructions are files an agent on your computer reads by itself, so a change to `AGENTS.md` or
`CLAUDE.md` made in a sandbox is held: it is kept out of every apply until you release it. Read
the held file, then let it through:

```bash
groundstop sandbox diff <sandbox> AGENTS.md
```

```bash
groundstop sandbox apply <sandbox> --release AGENTS.md
```

The same holds for editor and agent configuration (`.vscode`, `.claude`, `.cursor` and the like),
git hooks and `.github`. [Section 6.4 of the specification](../../reference/spec/#64-protected-paths)
has the list.

## Long tasks

For a task that should run for hours, give a deadline:

```bash
groundstop run . --task "..." --until 8h
```

The agent is told the time left as it works, and told to go on when it stops early. `--until`
also takes a clock time (`07:30`), and `until` in the sandbox file's `[agent]` table does the
same. The deadline does not stop the agent: a turn under way when it passes runs to its end.
