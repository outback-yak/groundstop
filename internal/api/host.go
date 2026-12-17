package api

import (
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/recipe"
)

// The shapes of providers and the host (docs/API.md, "Providers and the
// host").

// ProviderRemote is the state of a remote provider: nothing runs on this
// computer for it. A local provider has one of package modelrunner's states.
const ProviderRemote = "remote"

// Provider is a model provider together with what is known about its model
// server (SPEC 8).
type Provider struct {
	provider.Provider
	// State is "remote" for a remote provider. For a local one it is
	// "stopped", "starting", "ready", or "external" when something answers
	// at its address that Groundstop did not start.
	State string `json:"state"`
	// PID and Started describe the model server Groundstop started.
	PID     int    `json:"pid,omitempty"`
	Started string `json:"started,omitempty"`
	// Log is the file the output of the last server Groundstop started for
	// this provider went to, kept after it stops. GET
	// /v1/providers/{name}/log reads it.
	Log string `json:"log,omitempty"`
	// ServedBy names another provider whose model server Groundstop runs
	// at this provider's address. This one is then stopped, and starting
	// it means switching: stopping that one first.
	ServedBy string `json:"served_by,omitempty"`
	// LogTail is the end of the server's output, given for one provider
	// whose server is not running.
	LogTail string `json:"log_tail,omitempty"`

	// Installed says whether every one of the model's files is there. It
	// means something only for a provider that names its files, which is
	// the one that has Download.
	// Downloadable says whether host configuration has a download command.
	Installed    bool `json:"installed"`
	Downloadable bool `json:"downloadable"`
	// Download is the download of the model's files, for a local provider
	// that names them.
	Download *Download `json:"download,omitempty"`
	// Metrics are the model server's own counters, when it offers
	// llama.cpp's /metrics. A remote provider is never asked.
	Metrics *modelrunner.Metrics `json:"metrics,omitempty"`
}

// ProviderLog is the answer to GET /v1/providers/{name}/log: a part of the
// output of the provider's model server. Ask again with after = To for
// what came next.
type ProviderLog struct {
	Path string `json:"path"`
	Text string `json:"text"`
	From int64  `json:"from"`
	To   int64  `json:"to"`
	Size int64  `json:"size"`
	// Running says whether the server that writes it runs now.
	Running bool `json:"running"`
}

// ProviderList is the answer to GET /v1/providers.
type ProviderList struct {
	Providers []Provider `json:"providers"`
}

// Download states.
const (
	DownloadIdle    = "idle"
	DownloadRunning = "running"
	DownloadDone    = "done"
	DownloadFailed  = "failed"
)

// Download is how far a model's download is. Progress is read from the
// files on disk, so it is right whoever started the download.
type Download struct {
	State          string   `json:"state"`
	BytesDone      int64    `json:"bytes_done"`
	BytesTotal     int64    `json:"bytes_total"`
	BytesPerSecond *float64 `json:"bytes_per_second,omitempty"`
	ETASeconds     *int64   `json:"eta_seconds,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// Overview is the answer to GET /v1/overview: everything the web app's
// overview page shows, in one answer.
type Overview struct {
	Host      OverviewHost      `json:"host"`
	Daemon    OverviewDaemon    `json:"daemon"`
	Sandboxes OverviewSandboxes `json:"sandboxes"`
	Totals    OverviewTotals    `json:"totals"`
	Providers []Provider        `json:"providers"`
	Activity  []Activity        `json:"activity"`
}

// OverviewHost is the computer, and the disk that holds the state directory.
type OverviewHost struct {
	hostinfo.Info
	hostinfo.Disk
}

// OverviewDaemon is the daemon that answers.
type OverviewDaemon struct {
	Version       string   `json:"version"`
	API           string   `json:"api"`
	Driver        string   `json:"driver"`
	Isolation     string   `json:"isolation"`
	Warnings      []string `json:"warnings,omitempty"`
	Started       string   `json:"started"`
	UptimeSeconds int64    `json:"uptime_seconds"`
	StateDir      string   `json:"state_dir"`
}

// OverviewSandboxes counts the sandboxes.
type OverviewSandboxes struct {
	Total   int            `json:"total"`
	Running int            `json:"running"`
	ByState map[string]int `json:"by_state"`
}

// OverviewTotals are summed over every sandbox. Tokens, turns and tool
// calls are what the agents claim; the rest is the host's.
type OverviewTotals struct {
	RequestsReached  int64 `json:"requests_reached"`
	RequestsBlocked  int64 `json:"requests_blocked"`
	ModelCalls       int64 `json:"model_calls"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CachedTokens     int64 `json:"cached_tokens"`
	Turns            int64 `json:"turns"`
	ToolCalls        int64 `json:"tool_calls"`
	ChangesPending   int64 `json:"changes_pending"`
	ChangesHeld      int64 `json:"changes_held"`
	ApprovalsWaiting int64 `json:"approvals_waiting"`
}

// Activity is one event of the overview's feed. Text is made by the host
// and never holds the guest's words; GuestText is the guest's, clipped.
type Activity struct {
	T         string `json:"t"`
	Sandbox   string `json:"sandbox"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	GuestText string `json:"guest_text,omitempty"`
	// Decision is "allow" or "deny" for a net.decision event, else empty.
	Decision string `json:"decision,omitempty"`
}

// ChooseFolderRequest is the body of POST /v1/host/choose-folder.
type ChooseFolderRequest struct {
	// Start is the folder the dialog opens at, if any.
	Start string `json:"start,omitempty"`
}

// ChosenFolder is the answer when the user chose a folder.
type ChosenFolder struct {
	Path string `json:"path"`
}

// Doctor is the answer to GET /v1/doctor.
type Doctor struct {
	Checks    []Check    `json:"checks"`
	Leftovers []Leftover `json:"leftovers"`
}

// Check is one thing the doctor looked at. Fix says what to do when it is
// not OK.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Leftover is something an earlier run left behind that nothing owns.
type Leftover struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Path   string `json:"path,omitempty"`
	PID    int    `json:"pid,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
}

// Error codes of the host's routes.
const (
	CodeNotDownloadable = "not_downloadable"
	CodeNotSupported    = "not_supported"
	CodeBusy            = "busy"
	CodeNotEnoughSpace  = "not_enough_space"
	CodeNotEnoughMemory = "not_enough_memory"
)

// Model is a model recipe and what is known about it (docs/MODELS.md):
// GET /v1/models lists them.
type Model struct {
	Recipe *recipe.Recipe `json:"recipe"`
	// Provider is the provider the recipe is served as, described as GET
	// /v1/providers describes it.
	Provider Provider `json:"provider"`
	// Bytes is the size of the recipe's files; Memory is what serving it
	// takes, measured or estimated.
	Bytes  int64 `json:"bytes"`
	Memory int64 `json:"memory_bytes"`
	// Verified says every file was checked against its checksum as it is
	// now.
	Verified bool `json:"verified"`
	// Problem says why the model cannot start, when it cannot.
	Problem string `json:"problem,omitempty"`
}

// Runtime is a program that serves models and its versions on this computer.
type Runtime struct {
	Name     string   `json:"name"`
	About    string   `json:"about"`
	Kind     string   `json:"kind"` // builtin, user or external
	Versions []string `json:"versions,omitempty"`
	// Installed versions, newest first; InUse is the one recipes use.
	Installed []string `json:"installed,omitempty"`
	InUse     string   `json:"in_use,omitempty"`
	// Newest is the newest version this binary knows, when it is not
	// installed: an update is available.
	Update  string `json:"update,omitempty"`
	Program string `json:"program,omitempty"`
	Trusted bool   `json:"trusted"`
	File    string `json:"file,omitempty"`
}

// DownloadRequest is the optional body of POST /v1/models/<id>/pull and
// POST /v1/providers/<name>/download.
type DownloadRequest struct {
	// HFToken is a token for Hugging Face, for a repository that asks for
	// one and against the Hub's limits on downloads without one. The
	// command line sends the one of its own environment (HF_TOKEN, or the
	// file HF_TOKEN_FILE names): the daemon is started by the system and
	// has no such environment. The daemon gives it to the download it
	// starts and keeps it nowhere.
	HFToken string `json:"hf_token,omitempty"`
}

// ModelList is the answer to GET /v1/models.
type ModelList struct {
	Models []Model `json:"models"`
	// Invalid are recipe files that could not be used, with why.
	Invalid map[string]string `json:"invalid,omitempty"`
	// InvalidRuntimes are the user's runtime files that could not be used,
	// by file name without ".toml", with why. The other runtimes and their
	// models are not affected.
	InvalidRuntimes map[string]string `json:"invalid_runtimes,omitempty"`
	Runtimes        []Runtime         `json:"runtimes"`
	MemoryBytes     int64             `json:"memory_bytes"`
	RecipeDir       string            `json:"recipe_dir"`
}
