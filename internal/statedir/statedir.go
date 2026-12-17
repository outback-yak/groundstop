// Package statedir locates and prepares the one directory that holds all of
// Groundstop's state on the host (SPEC section 3).
package statedir

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// EnvVar overrides the location of the state directory. Tests always set it,
// so they never touch a real state directory.
const EnvVar = "GROUNDSTOP_STATE_DIR"

const (
	dirMode    = 0o700
	socketName = "groundstop.sock"

	// maxSocketPath is the longest socket path we accept. sockaddr_un holds
	// 104 bytes on macOS and 108 on Linux, including the final NUL.
	maxSocketPath = 103
)

// Layout names every path under one state directory.
type Layout struct {
	Root string
}

// Resolve returns the state directory: $GROUNDSTOP_STATE_DIR, else
// $XDG_STATE_HOME/groundstop, else ~/.local/state/groundstop.
func Resolve() (Layout, error) {
	if dir := os.Getenv(EnvVar); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return Layout{}, err
		}
		return Layout{Root: abs}, nil
	}
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return Layout{Root: filepath.Join(xdg, "groundstop")}, nil
	}
	return Default()
}

// Default returns the state directory used when nothing in the environment
// names another: ~/.local/state/groundstop. The service of this directory
// carries the plain service name; every other directory gets a name of its
// own (SPEC 3.2).
func Default() (Layout, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Layout{}, fmt.Errorf("cannot find a home directory; set %s: %w", EnvVar, err)
	}
	return Layout{Root: filepath.Join(home, ".local", "state", "groundstop")}, nil
}

// Socket is the path of the API socket.
func (l Layout) Socket() string { return filepath.Join(l.Root, socketName) }

// DaemonLock is the lock file that makes sure one daemon serves a state directory.
func (l Layout) DaemonLock() string { return filepath.Join(l.Root, "daemon.lock") }

// DaemonLog is where the service sends the daemon's own log. A daemon run
// in the foreground writes to its terminal instead.
func (l Layout) DaemonLog() string { return filepath.Join(l.Root, "daemon.log") }

// ConfigFile is the host configuration.
func (l Layout) ConfigFile() string { return filepath.Join(l.Root, "config.toml") }

// WebLock is held by the web app for as long as it lives.
func (l Layout) WebLock() string { return filepath.Join(l.Root, "web.lock") }

// WebFile is where the running web app says which port it serves.
func (l Layout) WebFile() string { return filepath.Join(l.Root, "web.json") }

// WebLog is the web app's own log.
func (l Layout) WebLog() string { return filepath.Join(l.Root, "web.log") }

// Models holds one directory per model server Groundstop started.
func (l Layout) Models() string { return filepath.Join(l.Root, "models") }

// Scratch holds the folders made for sandboxes started without one.
func (l Layout) Scratch() string { return filepath.Join(l.Root, "scratch") }

// AcceptedFile records which sandbox files the user accepted (SPEC 4.1).
func (l Layout) AcceptedFile() string { return filepath.Join(l.Root, "accepted.json") }

// Sandboxes is the folder that holds one directory per sandbox.
func (l Layout) Sandboxes() string { return filepath.Join(l.Root, "sandboxes") }

// Sandbox is the directory of one sandbox. The caller must have checked the
// identifier with ValidID.
func (l Layout) Sandbox(id string) string { return filepath.Join(l.Root, "sandboxes", id) }

// Ensure creates the state directory if needed and makes sure it is a real
// directory that only the user can enter.
func (l Layout) Ensure() error {
	if l.Root == "" || !filepath.IsAbs(l.Root) {
		return errors.New("state directory must be an absolute path")
	}
	if err := os.MkdirAll(l.Root, dirMode); err != nil {
		return err
	}
	fi, err := os.Lstat(l.Root)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("state directory %s is not a directory", l.Root)
	}
	if fi.Mode().Perm() != dirMode {
		if err := os.Chmod(l.Root, dirMode); err != nil {
			return fmt.Errorf("state directory %s must have mode 0700: %w", l.Root, err)
		}
	}
	if err := os.MkdirAll(l.Sandboxes(), dirMode); err != nil {
		return err
	}
	if err := os.Chmod(l.Sandboxes(), dirMode); err != nil {
		return err
	}
	// The longest socket path we will ever bind is a supervisor's.
	longest := filepath.Join(l.Sandbox("000000000000"), "ctl.sock")
	return CheckSocketPath(longest)
}

// CheckSocketPath refuses a socket path the operating system cannot bind.
func CheckSocketPath(path string) error {
	if len(path) > maxSocketPath {
		return fmt.Errorf("socket path is %d bytes, longer than the %d the system allows: %s (choose a shorter state directory with %s)",
			len(path), maxSocketPath, path, EnvVar)
	}
	return nil
}

const idLen = 12

// NewID returns a fresh sandbox identifier: 12 lower-case hex digits.
func NewID() (string, error) {
	var b [idLen / 2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ValidID reports whether s has the exact shape of a sandbox identifier. Every
// identifier that arrives from outside is checked with it before it is used
// in a path.
func ValidID(s string) bool {
	if len(s) != idLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
