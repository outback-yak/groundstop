// Package version holds the versions Groundstop reports (SPEC section 15).
package version

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"regexp"
	"runtime/debug"
	"sync"
)

// base is the version of the source tree, used when nothing better is known.
const base = "0.1.0-dev"

// Version is the release version of the binary. A release build sets it with
//
//	-ldflags "-X github.com/outback-yak/groundstop/internal/version.Version=..."
//
// Otherwise it comes from what the Go toolchain recorded in the binary: the
// tag for `go install .../cmd/groundstop@v1.2.3`, else base plus the commit
// the binary was built from, so that two local builds (and the binary on PATH
// against the one the daemon runs) can be told apart.
var Version = base

const (
	// API is the version prefix of every API route.
	API = "v1"
	// SandboxFile is the only value of `spec` this build accepts in a sandbox file.
	SandboxFile = 1
)

var (
	buildOnce sync.Once
	build     string
)

// Build identifies this very binary: the start of the SHA-256 of the
// executable file, or "" when the file cannot be read. Two builds of one
// uncommitted source tree have the same Version; Build tells them apart, so
// that a daemon still running the binary a new one replaced can be seen for
// what it is. It is worked out once, so a daemon that asks at its start
// keeps the answer of the file it was started from.
func Build() string {
	buildOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		f, err := os.Open(exe)
		if err != nil {
			return
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return
		}
		build = hex.EncodeToString(h.Sum(nil))[:12]
	})
	return build
}

func init() {
	if Version != base {
		return // set at build time
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		Version = fromBuildInfo(info)
	}
}

// release matches a tagged version such as v1.2.3 or v1.2.3-rc1, and not a
// pseudo-version (v0.0.0-20261122114148-2e5fa88c068d), whose pre-release part
// holds hyphens.
var release = regexp.MustCompile(`^v(\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?)(\+dirty)?$`)

func fromBuildInfo(info *debug.BuildInfo) string {
	if m := release.FindStringSubmatch(info.Main.Version); m != nil {
		return m[1] + m[3]
	}
	var rev string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if rev == "" {
		return base
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	v := base + "+" + rev
	if modified {
		v += ".dirty"
	}
	return v
}
