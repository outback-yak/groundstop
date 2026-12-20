# Groundstop uses no cgo, and is built and tested with it switched off.
export CGO_ENABLED = 0

GO ?= go

# Where `make install` puts the binary. ~/.local/bin needs no administrator
# rights; packagers set PREFIX=/usr/local or DESTDIR=staging as usual.
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

.PHONY: all build eval install uninstall runtime dist app app-package test test-vm vet fmt cross check

all: build

build:
	$(GO) build -trimpath -o bin/groundstop ./cmd/groundstop

# The developer tool that measures agents in real sandboxes (see the README).
eval:
	$(GO) build -trimpath -o bin/groundstop-eval ./cmd/groundstop-eval

# Installs a copy, not a link into bin/, so that a rebuild never changes the
# binary under a running daemon.
install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 0755 bin/groundstop "$(DESTDIR)$(BINDIR)/groundstop"
	@"$(DESTDIR)$(BINDIR)/groundstop" version
	@case ":$$PATH:" in *":$(BINDIR):"*) ;; *) echo "note: $(BINDIR) is not on your PATH";; esac

uninstall:
	rm -f "$(DESTDIR)$(BINDIR)/groundstop"

# Installs what the gondolin driver needs to run a machine into the data
# directory (~/.local/share/groundstop): Gondolin's engine, built from source,
# the libkrun runner and the guest's kernel. Then, with the groundstop command:
#   groundstop image agent     install pi, the agent
#   groundstop image build     build the base disk
runtime:
	./scripts/runtime.sh

# A release for macOS on Apple silicon, into dist/: make dist VERSION=v0.2.0.
# The release workflow runs the same script on a tag.
dist:
	./scripts/dist.sh "$(VERSION)"

# The Mac app, into macos/build/Groundstop.app (macos/README.md). It needs the
# Swift toolchain of the Command Line Tools, not Xcode, and carries the release
# in dist/ when there is one, for a Mac that has no groundstop command yet.
app:
	./macos/scripts/build-app.sh

# The Mac app packed for someone else: a disk image and a zip in macos/dist/.
app-package:
	./macos/scripts/package.sh

test:
	$(GO) test -count=1 -timeout 5m ./...

# The suites that need a real virtual machine: the conformance suites of
# SPEC section 16 and the agent kit's checks. They need the runtime above.
test-vm:
	$(GO) test -count=1 -timeout 30m -tags vm ./...

vet:
	$(GO) vet ./...

# Fails when a file is not formatted.
fmt:
	@test -z "$$(gofmt -l .)" || { echo "not formatted (run gofmt -w):"; gofmt -l .; exit 1; }

# The same code builds for every platform Groundstop targets.
cross:
	GOOS=linux GOARCH=amd64 $(GO) build ./...
	GOOS=linux GOARCH=arm64 $(GO) build ./...
	GOOS=darwin GOARCH=arm64 $(GO) build ./...

check: fmt vet test cross
