// Package api holds the JSON shapes of the Groundstop API (SPEC section 13).
// The daemon writes them, the command line reads them, and the --json output
// of the command line prints them unchanged. Within API version v1, fields
// are only ever added.
package api

import (
	"encoding/json"
	"fmt"

	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/store"
)

// Version is the answer to GET /version.
type Version struct {
	Daemon string `json:"daemon"`
	// Build identifies the daemon's binary: two builds of one version
	// differ in it. Empty when the daemon could not read its own file.
	Build       string `json:"build,omitempty"`
	API         string `json:"api"`
	SandboxFile int    `json:"sandbox_file"`
	// Driver is the driver this daemon starts sandboxes with, empty if none.
	Driver string `json:"driver"`
	// Isolation is "vm" or "none", empty when there is no driver.
	Isolation string   `json:"isolation"`
	Warnings  []string `json:"warnings,omitempty"`
	// HostAgents says whether a sandbox may run its agent on this computer
	// itself (SPEC 14.1), and whether one can.
	HostAgents *HostAgents `json:"host_agents,omitempty"`
}

// HostAgents is whether agents may run on this computer itself (SPEC
// 14.1): the user's setting, and whether this computer has what such an
// agent needs (Node.js and the agent). An interface offers the choice only
// when Allowed is true; Problem says what is missing when Ready is false.
type HostAgents struct {
	Allowed bool   `json:"allowed"`
	Ready   bool   `json:"ready"`
	Problem string `json:"problem,omitempty"`
	// Warning is what the user is shown before they turn the setting on
	// and before each such sandbox starts.
	Warning string `json:"warning"`
}

// CreateRequest is the body of POST /v1/sandboxes.
type CreateRequest struct {
	// Path is the absolute path of a sandbox file, or of a folder. A folder
	// is searched for groundstop.toml and means the defaults if it has none.
	Path string `json:"path,omitempty"`
	// Scratch starts the sandbox in a new, empty folder that Groundstop
	// makes for it in the state directory, instead of Path or Spec. Its
	// changes wait for review like any other's; applying them writes them
	// into that folder, which stays when the sandbox is removed.
	Scratch bool `json:"scratch,omitempty"`
	// Spec is a sandbox file as JSON, used instead of Path. Relative paths
	// in it are resolved against BaseDir.
	Spec    json.RawMessage `json:"spec,omitempty"`
	BaseDir string          `json:"base_dir,omitempty"`
	// Task replaces agent.task when it is not nil.
	Task *string `json:"task,omitempty"`
	// Until replaces agent.until when it is not nil: "8h", "07:30" or a
	// time in RFC 3339; empty removes the deadline.
	Until *string `json:"until,omitempty"`
	// Accept is the hash of the widening fields the user accepts (SPEC 4.1).
	Accept string `json:"accept,omitempty"`
	// AllowTags allows an image reference without a digest for this run.
	AllowTags bool `json:"allow_tags,omitempty"`
	// Driver, when set, must name the driver the daemon was started with,
	// or "host": the agent then runs on this computer itself, with the
	// user's rights, in the folder itself (SPEC 14.1). That needs the
	// host_agents setting and ConfirmHost.
	Driver string `json:"driver,omitempty"`
	// ConfirmHost is the token of the host_confirmation_required answer:
	// the user saw its warning, for this folder, and confirmed it. It is
	// asked for on every start of such a sandbox and never remembered.
	ConfirmHost string `json:"confirm_host,omitempty"`
	// Thinking and ApprovalMode set what the agent starts with: a thinking
	// level, and "auto" or "ask". Empty means medium and auto.
	Thinking     string `json:"thinking,omitempty"`
	ApprovalMode string `json:"approval_mode,omitempty"`
	// Provider is the model provider the user chose for this sandbox, a
	// local one by name. It takes the place of the sandbox file's
	// model.provider and needs no acceptance; empty leaves the file's, or
	// the host's choice (SPEC 8).
	Provider string `json:"provider,omitempty"`
	// Network is the network policy the user chose for this sandbox. It
	// takes the place of the sandbox file's network section, of which
	// nothing is used: a field left out here is the sealed default, not
	// the file's value. It is the user's own choice, as a change after the
	// start is (POST network), so it needs no acceptance; what else the
	// file asks for still does.
	Network *NetworkRequest `json:"network,omitempty"`
}

// Sandbox describes one sandbox.
type Sandbox struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// NameSource says where the name came from: "file", "user" or
	// "default" (SPEC 8.1).
	NameSource string `json:"name_source,omitempty"`
	// State is one of starting, idle, working, waiting, stopped, failed.
	State string `json:"state"`
	// StateSource is "host" when Groundstop determined the state itself, and
	// "agent" when the state is what the agent says about itself.
	StateSource string `json:"state_source"`
	Error       string `json:"error,omitempty"`
	// Machine is "running" or "off", as the host knows it.
	Machine string `json:"machine"`
	// Supervisor is "running", "gone" or "unresponsive".
	Supervisor    string `json:"supervisor"`
	SupervisorPID int    `json:"supervisor_pid,omitempty"`
	Driver        string `json:"driver"`
	// Isolation is "vm" or "none".
	Isolation string `json:"isolation"`
	// Project is the folder the sandbox was started on: its workspace source
	// as an absolute path with every symlink resolved (SPEC 2).
	Project        string `json:"project,omitempty"`
	NetworkMode    string `json:"network_mode"`
	PendingChanges int    `json:"pending_changes"`
	Created        string `json:"created"`
	// LastUsed is the time of the latest message, tool call or turn, or
	// Created while there was none. Starting, stopping and renaming a
	// sandbox do not change it.
	LastUsed string `json:"last_used,omitempty"`
	LastSeq  uint64 `json:"last_seq"`
	// Warnings are host-made notes the user should see, such as the absence
	// of isolation.
	Warnings []string `json:"warnings,omitempty"`

	// The agent's settings and what the sandbox's features report
	// (package store, status.go). Thinking is the agent's thinking level;
	// ApprovalMode is "auto" or "ask"; Approvals are the agent's questions
	// that wait for the user; Activity is what the agent says it is doing.
	// Activity, the prompts and Usage are the guest's words.
	Thinking       string               `json:"thinking,omitempty"`
	ApprovalMode   string               `json:"approval_mode,omitempty"`
	Approvals      []store.Approval     `json:"approvals,omitempty"`
	AutoCompaction *bool                `json:"auto_compaction,omitempty"`
	Activity       string               `json:"activity,omitempty"`
	Usage          *store.Usage         `json:"usage,omitempty"`
	Network        *store.NetStatus     `json:"network,omitempty"`
	Changes        *store.ChangesStatus `json:"changes,omitempty"`
	// Provider is the model provider the sandbox's model calls go to: the
	// one its sandbox file or its start named, or the one chosen for it at
	// its last boot (SPEC 8). ModelProblem says why it has none.
	Provider     string `json:"provider,omitempty"`
	ModelProblem string `json:"model_problem,omitempty"`

	// The fields below are filled in for one sandbox in detail.
	File         string            `json:"file,omitempty"`
	AcceptedHash string            `json:"accepted_hash,omitempty"`
	Spec         *sandboxfile.File `json:"spec,omitempty"`
	GuestInput   *guest.Stats      `json:"guest_input,omitempty"`
}

// SandboxList is the answer to GET /v1/sandboxes.
type SandboxList struct {
	Sandboxes []Sandbox `json:"sandboxes"`
}

// Removed is the answer to DELETE /v1/sandboxes/{id}.
type Removed struct {
	ID      string `json:"id"`
	Removed bool   `json:"removed"`
}

// MessageRequest is the body of POST /v1/sandboxes/{id}/messages.
type MessageRequest struct {
	Text string `json:"text"`
}

// SigninRequest is the body of POST /v1/web/signin. It may be empty.
type SigninRequest struct {
	// Sandbox is the sandbox the web app opens at, or empty for the overview.
	Sandbox string `json:"sandbox,omitempty"`
}

// Signin is the answer to POST /v1/web/signin (SPEC 13.1).
type Signin struct {
	// URL is the sign-in address. It carries a code that works once, for
	// ExpiresIn seconds.
	URL       string `json:"url"`
	ExpiresIn int    `json:"expires_in"`
	// Web is the address of the web app itself, which grants nothing.
	Web string `json:"web"`
	// Sandbox is the sandbox the web app opens at, if any.
	Sandbox string `json:"sandbox,omitempty"`
}

// RedeemRequest is the body of POST /v1/web/redeem, which the web app
// calls when a browser arrives with a sign-in code.
type RedeemRequest struct {
	Code string `json:"code"`
}

// Redeemed is the answer to a code that was good. The code is spent.
type Redeemed struct {
	Sandbox string `json:"sandbox,omitempty"`
}

// Service describes the login service of a state directory (SPEC 3.2).
type Service struct {
	// Kind is "launchd" or "systemd".
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	File      string `json:"file"`
	Installed bool   `json:"installed"`
	Loaded    bool   `json:"loaded"`
	PID       int    `json:"pid,omitempty"`
}

// DaemonStarted is what "groundstop start --json" prints.
type DaemonStarted struct {
	Service  Service `json:"service"`
	StateDir string  `json:"state_dir"`
	// Changed is false when the service was already installed and running
	// as asked, and nothing was done.
	Changed bool    `json:"changed"`
	Daemon  Version `json:"daemon"`
}

// DaemonStopped is what "groundstop stop --json" prints.
type DaemonStopped struct {
	Service  Service `json:"service"`
	StateDir string  `json:"state_dir"`
	// Removed is false when no service was installed.
	Removed bool `json:"removed"`
	// WebStopped says whether a web app was running and was stopped.
	WebStopped bool `json:"web_stopped"`
	// SandboxesRunning is how many sandboxes keep running without a daemon.
	SandboxesRunning int `json:"sandboxes_running"`
	// ModelServersRunning names the providers whose model servers keep
	// running without a daemon.
	ModelServersRunning []string `json:"model_servers_running,omitempty"`
	// ForegroundDaemon is the process of a daemon that was not started by
	// the service and is therefore still running, or 0.
	ForegroundDaemon int `json:"foreground_daemon,omitempty"`
}

// WebStopped is what "groundstop web stop --json" prints.
type WebStopped struct {
	// Stopped is false when no web app was running.
	Stopped bool `json:"stopped"`
}

// WebStarted is what "groundstop web start --json" prints after it handed
// the sign-in address to the browser. The address itself is not repeated.
type WebStarted struct {
	Opened  bool   `json:"opened"`
	Web     string `json:"web"`
	Sandbox string `json:"sandbox,omitempty"`
}

// Status is what "groundstop status --json" prints.
type Status struct {
	StateDir string `json:"state_dir"`
	// Daemon is null when no daemon answers.
	Daemon    *Version `json:"daemon"`
	DaemonPID int      `json:"daemon_pid,omitempty"`
	// Service is null on a platform with no service manager.
	Service *Service `json:"service"`
	Web     struct {
		Running bool   `json:"running"`
		Address string `json:"address,omitempty"`
		PID     int    `json:"pid,omitempty"`
	} `json:"web"`
	Sandboxes struct {
		Total   int `json:"total"`
		Running int `json:"running"`
	} `json:"sandboxes"`
}

// Error codes.
// HeaderVia is set by the web app on every request it passes on to the
// daemon, to the value "web". The daemon's socket is the user's own, so
// what the header says is the web app's word: the command line never sets
// it. The daemon refuses through the web app what must come from a
// terminal: defining a command that runs on this computer.
const HeaderVia = "X-Groundstop-Via"

// CodeCommandLineOnly is the error for a request the daemon takes from the
// command line only.
const CodeCommandLineOnly = "command_line_only"

const (
	CodeBadRequest         = "bad_request"
	CodeNotFound           = "not_found"
	CodeMethodNotAllowed   = "method_not_allowed"
	CodeAcceptanceRequired = "acceptance_required"
	CodeInvalidSandboxFile = "invalid_sandbox_file"
	CodeInvalidName        = "invalid_name"
	CodeDriverUnavailable  = "driver_unavailable"
	CodeSandboxRunning     = "sandbox_running"
	CodeSandboxStopped     = "sandbox_stopped"
	CodeNotImplemented     = "not_implemented"
	CodeInvalidConfig      = "invalid_config"
	CodeProviderExists     = "provider_exists"
	CodeProviderRunning    = "provider_running"
	CodeNotStartable       = "not_startable"
	CodeAddressInUse       = "address_in_use"
	CodeSigninRefused      = "signin_refused"
	CodeWebUnavailable     = "web_unavailable"
	CodeInternal           = "internal"
	// CodeHostConfirmationRequired asks the user to confirm, with the
	// warning in Error.Host, that an agent runs on this computer itself.
	CodeHostConfirmationRequired = "host_confirmation_required"
	// CodeHostAgentsOff refuses an agent on this computer while the
	// host_agents setting is off.
	CodeHostAgentsOff = "host_agents_off"
	// CodeNotSandboxed refuses what applies only to a sandbox in a
	// machine, such as a network policy, for an agent on this computer.
	CodeNotSandboxed = "not_sandboxed"
)

// Error is the body of every failed request: {"error": {...}}.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Acceptance is set with the code acceptance_required.
	Acceptance *Acceptance `json:"acceptance,omitempty"`
	// Host is set with the code host_confirmation_required.
	Host *HostConfirmation `json:"host,omitempty"`
	// Status is the HTTP status. It is not part of the body.
	Status int `json:"-"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// ErrorBody wraps an Error the way it travels.
type ErrorBody struct {
	Error *Error `json:"error"`
}

// HostConfirmation is what the user confirms before an agent runs on this
// computer itself (SPEC 14.1): the folder it works in, the warning, and
// the token a request carries to say the user confirmed exactly that.
type HostConfirmation struct {
	Folder  string `json:"folder"`
	Warning string `json:"warning"`
	Token   string `json:"token"`
	// Sandbox is the sandbox being started again, empty for a new one.
	Sandbox string `json:"sandbox,omitempty"`
}

// StartRequest is the body of POST /v1/sandboxes/{id}/start, which may be
// empty.
type StartRequest struct {
	// ConfirmHost is the token of the host_confirmation_required answer,
	// for a sandbox whose agent runs on this computer itself.
	ConfirmHost string `json:"confirm_host,omitempty"`
}

// Acceptance tells the user what a sandbox file asks for beyond the sealed
// default, and the hash that stands for accepting exactly that.
type Acceptance struct {
	// File is the sandbox file, empty when the request carried the file
	// itself. Acceptance is remembered only for a file.
	File   string                      `json:"file,omitempty"`
	Hash   string                      `json:"hash"`
	Fields []sandboxfile.WideningField `json:"fields"`
}
