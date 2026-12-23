// Package store reads and writes the files of one sandbox directory
// (SPEC section 3). Everything Groundstop knows about a sandbox is in these
// files or in the sandbox's supervisor; the daemon keeps nothing else.
package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// File names inside sandboxes/<id>/.
const (
	SpecFile      = "spec.json"      // the resolved sandbox file
	MetaFile      = "sandbox.json"   // what the host decided when it created the sandbox
	StateFile     = "state.json"     // the latest state, written by the supervisor
	LockFile      = "lock"           // held by the supervisor for as long as it lives
	ControlSocket = "ctl.sock"       // the supervisor's control socket
	SupervisorLog = "supervisor.log" // the supervisor's own stderr; never guest text
	WorkspaceDir  = "workspace"      // the guest's workspace as last copied out; written by the guest
)

// States of a sandbox (SPEC section 5).
const (
	StateStarting = "starting"
	StateIdle     = "idle"
	StateWorking  = "working"
	StateWaiting  = "waiting"
	StateStopped  = "stopped"
	StateFailed   = "failed"
)

// Who a state comes from. The host sets starting, stopped and failed. The
// agent claims idle, working and waiting, and a claim is only a claim.
const (
	SourceHost  = "host"
	SourceAgent = "agent"
)

// Whether the machine is on, as the host knows it.
const (
	MachineRunning = "running"
	MachineOff     = "off"
)

// Terminal reports whether a state means the machine is off.
func Terminal(state string) bool { return state == StateStopped || state == StateFailed }

// Meta is the host's record of how a sandbox was created.
type Meta struct {
	V       int    `json:"v"`
	ID      string `json:"id"`
	Created string `json:"created"`
	// Driver is the name of the driver the daemon chose. The sandbox file
	// cannot choose it.
	Driver string `json:"driver"`
	// File is the sandbox file this sandbox was started from, if any.
	File string `json:"file,omitempty"`
	// AcceptedHash is the hash of the widening fields the user accepted,
	// empty if the sandbox file widened nothing.
	AcceptedHash string `json:"accepted_hash,omitempty"`
	// Limits bound what the supervisor reads from the guest (SPEC 9, 11).
	Limits guest.Limits `json:"limits"`
	// EventLogBytes is the size at which the event log rotates.
	EventLogBytes int64 `json:"event_log_bytes"`
	// Thinking and ApprovalMode are what the sandbox starts with, as the
	// request that made it asked; empty means the defaults.
	Thinking     string `json:"thinking,omitempty"`
	ApprovalMode string `json:"approval_mode,omitempty"`
}

// State is the latest state of a sandbox.
type State struct {
	State       string `json:"state"`
	StateSource string `json:"state_source"`
	Error       string `json:"error,omitempty"`
	Machine     string `json:"machine"`
	Updated     string `json:"updated"`
	// SupervisorPID and SupervisorStarted describe the supervisor that wrote
	// this file. It may no longer be running.
	SupervisorPID     int    `json:"supervisor_pid,omitempty"`
	SupervisorStarted string `json:"supervisor_started,omitempty"`
	LastSeq           uint64 `json:"last_seq"`
	// LastUsed is the time of the latest message, tool call or turn
	// (event.IsUse). It is empty before the first, and in a record written
	// before Groundstop kept it: the event log knows then.
	LastUsed string `json:"last_used,omitempty"`

	// What the sandbox's features keep (status.go). These outlive a stop
	// and a start: a new supervisor takes them over from the file.
	Thinking       string         `json:"thinking,omitempty"`
	ApprovalMode   string         `json:"approval_mode,omitempty"`
	Approvals      []Approval     `json:"approvals,omitempty"`
	AutoCompaction *bool          `json:"auto_compaction,omitempty"`
	Activity       string         `json:"activity,omitempty"` // what the agent says it is doing; guest text
	Usage          *Usage         `json:"usage,omitempty"`
	Net            *NetStatus     `json:"net,omitempty"`
	Changes        *ChangesStatus `json:"changes,omitempty"`
	// TaskSent says the sandbox file's agent.task went to the agent. It
	// goes once, on the first boot: a sandbox started again does not get
	// it a second time.
	TaskSent bool `json:"task_sent,omitempty"`
	// Provider is the model provider the sandbox's model calls go to, as
	// its supervisor chose it at the last boot (SPEC 8). ModelProblem says
	// why there is none.
	Provider     string `json:"provider,omitempty"`
	ModelProblem string `json:"model_problem,omitempty"`
}

// Now formats the current time the way every Groundstop record does.
func Now() string { return FormatTime(time.Now()) }

// FormatTime formats t in UTC with millisecond precision.
func FormatTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// WriteJSON writes v to path so that a reader sees either the old content or
// the new, never a part of it.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

const maxRecordBytes = 4 << 20

func readJSON(path string, v any) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Size() > maxRecordBytes {
		return errors.New(path + " is too large")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// ReadMeta reads sandbox.json from a sandbox directory.
func ReadMeta(dir string) (Meta, error) {
	var m Meta
	err := readJSON(filepath.Join(dir, MetaFile), &m)
	return m, err
}

// ReadState reads state.json from a sandbox directory.
func ReadState(dir string) (State, error) {
	var s State
	err := readJSON(filepath.Join(dir, StateFile), &s)
	return s, err
}

// WriteState writes state.json.
func WriteState(dir string, s State) error {
	return WriteJSON(filepath.Join(dir, StateFile), s)
}

// ReadSpec reads the resolved sandbox file a sandbox was started with.
func ReadSpec(dir string) (*sandboxfile.File, error) {
	var f sandboxfile.File
	if err := readJSON(filepath.Join(dir, SpecFile), &f); err != nil {
		return nil, err
	}
	return &f, nil
}
