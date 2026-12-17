// Package service installs and removes the per-user login service that keeps
// the daemon running (SPEC section 3.2): a launchd agent on macOS, a systemd
// user unit on Linux. Neither needs administrator rights.
//
// A service belongs to one state directory. The default state directory has
// the plain service name; any other has a name that carries a hash of its
// path, so installing one never replaces another.
package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// Spec is everything a service definition is made from.
type Spec struct {
	// Instance tells services of different state directories apart: empty
	// for the default state directory, else InstanceFor its path.
	Instance string
	// Exe is the absolute path of the groundstop binary, and Args what it is
	// started with: "daemon", and the driver if one was given.
	Exe  string
	Args []string
	// StateDir is passed to the daemon in its environment, so the service
	// and the command line agree about it.
	StateDir string
	// DataDir is passed to the daemon in its environment too, when set: the
	// data directory the command line resolved (GROUNDSTOP_DATA_DIR,
	// XDG_DATA_HOME or the default). The system starts the service without
	// the user's environment, so a daemon left to resolve it would look for
	// the engine, the images and the models' files in the default place
	// whatever the user had set.
	DataDir string
	// LogPath receives the daemon's own log.
	LogPath string
}

// Status is what the system knows about one service.
type Status struct {
	// Kind is "launchd" or "systemd".
	Kind string `json:"kind"`
	// Name is the launchd label or the systemd unit.
	Name string `json:"name"`
	// File is where the definition is, or would be.
	File string `json:"file"`
	// Installed says whether the definition exists.
	Installed bool `json:"installed"`
	// Loaded says whether the service manager is keeping it running.
	Loaded bool `json:"loaded"`
	// PID is the daemon the service manager started, when it knows one.
	PID int `json:"pid,omitempty"`
}

// Backend is one service manager.
type Backend interface {
	// Status reports on the service of an instance. It changes nothing.
	Status(instance string) (Status, error)
	// Current reports whether the installed definition is exactly what
	// Install would write for spec.
	Current(spec Spec) bool
	// Install writes the definition and starts the service, replacing and
	// restarting one that is already there.
	Install(spec Spec) error
	// Remove stops the service and deletes its definition. Removing a
	// service that is not installed succeeds.
	Remove(instance string) error
	// Notice is what the user should be told before the first Install, or
	// empty.
	Notice() string
}

// ErrUnsupported means this platform has no service manager Groundstop knows.
var ErrUnsupported = errors.New("this platform has no login service Groundstop can install; run the daemon with: groundstop daemon")

// InstanceFor names the service of a state directory that is not the
// default one: the first 12 hex digits of the SHA-256 of its path.
func InstanceFor(stateDir string) string {
	sum := sha256.Sum256([]byte(stateDir))
	return hex.EncodeToString(sum[:])[:12]
}
