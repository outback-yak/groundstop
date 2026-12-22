# Contributing

Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) first, then the part of
[docs/SPEC.md](docs/SPEC.md) you are changing.

## Build and test

You need Go 1.21 or newer. Groundstop uses no cgo and is always built with it off; the Makefile
sets `CGO_ENABLED=0`, and by hand you set it yourself.

```bash
make check
```

That is the format check, `go vet`, the tests and the cross-builds for Linux and macOS, the same
as continuous integration. `make build` puts the binary in `bin/`; `make install` copies it to
`~/.local/bin`.

The tests need no virtual machine and touch nothing of yours: each one uses a state directory of
its own, and the end-to-end tests in `cmd/groundstop` run real daemon and supervisor processes
with the fake driver.

## Tests on a real virtual machine

The suites that boot real machines (SPEC section 16) use the `gondolin` driver and are behind
the `vm` build tag. They need macOS on Apple silicon and the data directory set up as
[docs/INSTALL.md](docs/INSTALL.md) says: `groundstop start` does it, and `make runtime`, `groundstop image agent` and
`groundstop image build` are its three steps:

```bash
make test-vm
```

Run them when you change the driver, the gateway, the workspace or anything else on the
boundary between host and guest, and when you change the agent's side (`internal/piext`,
`internal/piadapter`). `groundstop-eval` (`make eval`) runs agent tasks through real sandboxes
against a local model, to measure a change to the agent's side or to `internal/modelcatalog`.

## Rules

- A change to the sandbox file, the command line's `--json` output or the API is first a change
  to `docs/SPEC.md` (and `docs/API.md`).
- A change to what Groundstop defends against, or to the status of a threat, goes into
  `docs/THREAT-MODEL.md`. A probe that gets through becomes a test before it is fixed.
- The standard library and one TOML parser, nothing else.
- Everything from a guest is hostile: bound every read, check every message, never put a guest
  value into a path, a URL path or a command, and store guest values only under the `guest` key
  of an event.
- Platform-specific code goes in build-tagged files only; `GOOS=linux go build ./...` must keep
  working.
- Code is formatted with `gofmt`; `make check` fails otherwise.
