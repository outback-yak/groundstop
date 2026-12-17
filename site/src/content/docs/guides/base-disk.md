---
title: The base disk
description: Every sandbox starts from one base disk. Add Alpine packages to it, change its size, and see what is installed.
---

Every sandbox starts from the same disk, the base disk, of which it gets a copy-on-write clone.
That is why a sandbox starts in well under a second. The base disk is Alpine Linux with git,
ripgrep, a headless Chromium and playwright-core. `groundstop start` builds it the first time.

## Add a package for every sandbox

```bash
groundstop image build --package <name>
```

That builds the base disk again with one more Alpine package. Give `--package` once for each
package. The disk is built from the stock guest each time, so name every package you want in
the one command:

```bash
groundstop image build --package python3 --package make
```

- The build runs in a virtual machine of its own that may reach Alpine's package host and the
  npm registry and nothing else, and it says which hosts it reached. It takes a few minutes.
- The disk that was there is kept as `base.previous.img`.
- Sandboxes you start afterwards get the new disk.

## Add a package for one sandbox

When only one task needs a package, let that sandbox's agent install it. Turn on the package
registries in [the sandbox file](../sandbox-file/#let-the-agent-install-packages), and the agent
can install from Alpine, npm, PyPI and the others itself.

## Change the size

The disk is 8 GB unless you say otherwise. It is sparse, so space is used as it is written.

```bash
groundstop image build --size 16
```

## See what is installed

```bash
groundstop image ls
```

lists the base disk and the agent that are installed. `groundstop image agent` installs pi, the
agent, again; `--version` names a version.

## Where it is

The base disk is `images/base.img` in the data directory: `~/.local/share/groundstop`, unless
`GROUNDSTOP_DATA_DIR` or `XDG_DATA_HOME` says otherwise. The data directory holds what a machine
needs to run and nothing of any sandbox.
