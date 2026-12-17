---
title: The sandbox file
description: Say what a sandbox gets with a groundstop.toml in the project - memory, what the network may reach, the task and a deadline.
---

A `groundstop.toml` in a project folder says what a sandbox started there gets: which folder is
copied in, what the network may reach, how large the machine is, and the task. Every field has a
default, so an empty file and no file mean the same: this folder, a sealed network, the default
model.

Start a sandbox from the file by naming its folder:

```bash
groundstop run .
```

## Give the machine more memory

A sandbox's machine gets 4 virtual CPUs and 2G of memory unless the file says otherwise. 2G is
tight for the browser and a build at once.

```toml
[resources]
cpus = 4
memory = "4G"
```

The memory setting is a ceiling, not a reservation. A size is a whole number followed by `K`,
`M`, `G` or `T`.

## Let the agent install packages

Installing a package is the most common reason to leave a sealed sandbox. `gated` with
`registries` lets downloads from common package registries through (npm, PyPI, crates.io, Go,
Maven and Gradle, RubyGems, Alpine), without listing their hosts:

```toml
[network]
mode = "gated"
registries = true
```

Outside `open` mode a registry answers only `GET` and `HEAD`, so nothing can be published through
one. Two things still hold, and Groundstop says so when it asks you to accept the file: what the
agent asks a registry for reaches the registry, which is a way for information to leave, and a
package can bring code or instructions into the sandbox.

## Let it reach a host you name

In `gated` mode, each `[[network.allow]]` rule lets one host through. A rule can narrow ports,
methods and path prefixes:

```toml
[network]
mode = "gated"

[[network.allow]]
host = "*.githubusercontent.com"
methods = ["GET"]
```

`host` is an exact name, or `*.example.com` for any subdomain. Without `methods`, every method
is allowed; without `paths`, every path.

## Open the network

```toml
[network]
mode = "open"
```

`open` reaches the model and any public host. It never reaches this computer or your local
network: loopback, private and link-local addresses are denied in every mode.

## Set the task, and how long to work

```toml
[agent]
task = "Make the test suite pass without changing the tests."
until = "8h"
```

`task` is the first message sent to the agent. `until` keeps the agent working on a long task: a
duration (`"8h"`) or a clock time (`"07:30"`). The agent is told the time left, and told to go
on when it stops early. `--task` and `--until` on `groundstop run` replace them.

## Leave folders out

Names in `exclude` are skipped at any depth, on the way in and on the way out:

```toml
[workspace]
exclude = ["node_modules", ".venv"]
```

## Accept what the file asks for

A sandbox file is a request, not a grant. The file usually sits in the project, and the project
may come from someone else, so anything wider than the sealed default is shown to you and needs
your yes: a network that is `gated` or `open`, each rule, `registries`, a folder outside the
project.

- At a terminal, `groundstop run` shows those fields and asks. Your answer is remembered for
  that file and those fields.
- Change one of those fields and Groundstop asks again.
- Without a terminal nothing is started: the fields are shown with a hash, and the command exits
  with code 4. A script passes the hash it accepts:

```bash
groundstop run . --accept <hash>
```

There is no flag that accepts whatever the file says.

## When the file is refused

A key Groundstop does not know is an error that names the key, at every level, so a misspelt
`netwrok.mode` cannot silently leave a sandbox on the defaults.

## Change a sandbox that is running

The network of a running sandbox can be changed without the file, and the agent is told:

```bash
groundstop sandbox net <sandbox> gated --allow api.github.com
```

`--allow` replaces the list of hosts; give it once for each host. `--registries on` turns the
package registries on. Moving to `open`, or turning the registries on, asks you to confirm;
moving towards `sealed` does not.

`groundstop sandbox net <sandbox>` alone shows what the sandbox may reach. To see what it asked
for and was refused:

```bash
groundstop sandbox requests <sandbox> --denied
```

## Not built yet

- `resources.disk` is not applied: a sandbox's disk is the size of the base disk.
- `image.ref` is not used: every sandbox starts from [the base disk](../base-disk/).
- `agent.adapter` accepts `acp` and `command`, and only `pi` runs.
- A provider that is not on this computer can be named, and no sandbox can use one yet.

## Every field

The table of fields, their defaults and which of them widen access is in
[section 4 of the specification](../../reference/spec/#4-the-sandbox-file). The network modes
and rules are in [section 7](../../reference/spec/#7-network).
