// Package driver defines what Groundstop needs from the code that runs virtual
// machines on one platform (SPEC section 14).
//
// A driver creates, starts, stops and destroys a virtual machine, attaches
// its disk, and connects its one network interface to the gateway. A real
// driver MUST guarantee:
//
//   - no host folder is visible in the guest except a mount the sandbox file
//     asked for and the user accepted;
//   - no channel from guest to host exists other than the network interface,
//     the disk and the supervisor's control channel (in particular no socket
//     forwarding);
//   - the resource ceilings in the sandbox file hold;
//   - the machine dies with its supervisor.
//
// Version 1 targets two drivers, macOS on Apple silicon and Linux with KVM.
// The first is the sub-package gondolin; the second is not built. The
// sub-package fake is a stand-in for testing Groundstop itself, which
// guarantees none of the above and says so in Info.
//
// The sub-package host is not a machine at all: it runs the agent on this
// computer, with the user's rights, in the project folder itself, for the
// sandboxes a user chose to run that way (SPEC 14.1). It guarantees none of
// the above either, says so in Info, and is never a daemon's driver: the
// daemon uses it beside its own, for the sandboxes that ask for it.
package driver

import (
	"context"
	"io"
	"os"

	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// Isolation says what stands between a guest and the host.
type Isolation string

const (
	// IsolationVM means a virtual machine boundary.
	IsolationVM Isolation = "vm"
	// IsolationNone means there is no boundary at all.
	IsolationNone Isolation = "none"
)

// Info describes a driver.
type Info struct {
	Name      string
	Isolation Isolation
	// Warning is shown to the user wherever a sandbox of this driver is
	// started or listed. It is empty for a driver that keeps the guarantees.
	Warning string
	// MountMode reports whether the driver offers workspace.mode = "mount".
	// A driver may offer it only if it presents protected paths read-only to
	// the guest (SPEC 6.6).
	MountMode bool
	// Host reports that the agent runs on this computer itself, in the
	// workspace source (SPEC 14.1): there is no copy, so no baseline and no
	// change sets, and no network policy, so nothing to decide or record.
	Host bool
}

// Config is everything a driver is told about one machine.
type Config struct {
	// ID is the sandbox identifier: 12 lower-case hex digits.
	ID string
	// Dir is the sandbox directory. A driver may keep its own files there.
	Dir string
	// DiskPath is where the sandbox's writable disk lives or will live.
	DiskPath string
	// Resource ceilings from the sandbox file.
	CPUs        int
	MemoryBytes int64
	DiskBytes   int64
	// Network is the host end of the machine's one network interface, handed
	// over by the gateway. It is nil while no gateway exists; a real driver
	// MUST then start the machine with no network at all.
	Network *os.File
	// Workspace is the host folder copied into the guest at /workspace the
	// first time the machine starts, or empty.
	Workspace string
	// Net is what the guest may reach besides the model.
	Net Net
	// Model is where model calls go, or nil when the sandbox has no model
	// it can use; NoModel then says why.
	Model   *Model
	NoModel string
	// Thinking is the agent's thinking level when it starts, and
	// ApprovalMode "auto" or "ask": whether the agent's questions are
	// answered yes at once or wait for the user.
	Thinking     string
	ApprovalMode string
	// AgentEnv is the environment the sandbox file asks for the agent
	// (agent.env). A driver's own settings of the same name win.
	AgentEnv map[string]string
	// OnRequest, when not nil, is told of every request the guest made
	// outside itself and what was decided. method and url are the guest's
	// words; reason is made on the host.
	OnRequest func(allowed, model bool, reason, method, url string)
	// Exclude, when not nil, reports whether a path of the workspace is left
	// out of the copy: a path relative to Workspace, with slashes. A folder
	// left out is left out with everything in it (workspace.exclude).
	Exclude func(rel string) bool
	// Mount is the host folder to share live, or nil. It is set only when
	// the sandbox file asked for mount mode and the user accepted it.
	Mount *Mount
}

// Net is a sandbox's network policy (SPEC 7).
type Net struct {
	// Mode is "sealed" (the model only), "gated" (the model and Allow) or
	// "open" (the model and any public host).
	Mode string
	// Allow lists the hosts a gated sandbox may reach.
	Allow []string
	// Rules narrow hosts of Allow to ports, methods and paths (SPEC 7.1).
	Rules []sandboxfile.Rule
	// Registries lets a gated sandbox download from the common package
	// registries (SPEC 7.2).
	Registries bool
}

// NetSetter is a machine whose network policy can be changed while it runs.
type NetSetter interface {
	// SetNet replaces the policy. It applies to requests made afterwards.
	SetNet(ctx context.Context, net Net) error
}

// Model is the model endpoint a sandbox's agent talks to. The guest never
// learns the address: it calls a fixed name, and the driver's network sends
// that to Host:Port on the host.
type Model struct {
	Host string
	Port int
	// ID is the model to ask for.
	ID string
}

// Mount is a host folder shared live with the guest.
type Mount struct {
	Source string
	// ReadOnly lists paths under Source that the driver MUST present
	// read-only: the protected paths of SPEC 6.4.
	ReadOnly []string
}

// Collector is a machine that can copy the guest's workspace out to the
// host. The supervisor asks for it before it shuts a machine down, so what
// the agent made is not lost with the machine (SPEC 5).
type Collector interface {
	// Collect writes the guest's workspace into dst, replacing what is
	// there. What the guest sends is read as hostile. It returns the paths
	// it did not take although the guest has them, so that they are
	// recorded and never mistaken for files the agent deleted.
	Collect(ctx context.Context, dst string) ([]Refused, error)
}

// Refused is a path of the guest's workspace that a collection did not take.
type Refused struct {
	// Path is the guest's name for it, with slashes. It is guest text.
	Path string
	// Why is the host's reason.
	Why string
}

// Exit says how a machine ended.
type Exit struct {
	// Code is the machine's exit status, or -1 if it was killed or never ran.
	Code int
	// Err is set when the driver itself failed to run the machine.
	Err error
}

// Driver creates machines.
type Driver interface {
	Info() Info
	// Create prepares a machine: its disk and its definition. It does not
	// start it.
	Create(ctx context.Context, cfg Config) (Machine, error)
	// Destroy removes everything Create made for a sandbox whose machine is
	// off. The caller removes the sandbox directory afterwards.
	Destroy(ctx context.Context, cfg Config) error
}

// Machine is one virtual machine.
type Machine interface {
	// Start boots the machine.
	Start(ctx context.Context) error
	// Control is the supervisor's control channel to the program that runs
	// first in the guest. It is valid after Start. Bytes read from it were
	// written by the guest and are hostile.
	Control() io.ReadWriteCloser
	// Wait returns a channel that delivers one value when the machine is off.
	Wait() <-chan Exit
	// Stop shuts the machine down in an orderly way, and by force once ctx
	// is done. It returns when the machine is off.
	Stop(ctx context.Context) error
	// Kill turns the machine off at once.
	Kill() error
}
