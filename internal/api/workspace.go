package api

// The workspace: change sets, their review and their application (SPEC 6,
// docs/API.md "The workspace").

// Error codes of the workspace's routes.
const (
	// CodeStaleChangeSet means the change set named is not the pending one.
	CodeStaleChangeSet = "stale_change_set"
	// CodeChangeTooLarge means a file is larger than the route hands out.
	CodeChangeTooLarge = "too_large"
	// CodeNoBaseline means the sandbox has no baseline to compare with: its
	// workspace was never copied in, or it shares the folder live.
	CodeNoBaseline = "no_baseline"
)

// ChangeFile is one changed path of a change set. Path is the guest's word:
// a relative path that stays inside the workspace.
type ChangeFile struct {
	Path   string `json:"path"`
	Status string `json:"status"` // "added", "modified" or "deleted"
	Size   int64  `json:"size"`
	Binary bool   `json:"binary"`
	// Held files are on a protected path and wait for the user's release.
	Held    bool   `json:"held"`
	HeldWhy string `json:"held_why,omitempty"`
	// Conflict means the project folder changed at this path since it was
	// copied in.
	Conflict bool `json:"conflict"`
	// Executable says the agent's file can be run; it is false for a
	// deletion. ModeChanged says the file that was copied in could not, or
	// the other way round: a file can be "modified" in nothing but that.
	Executable  bool `json:"executable"`
	ModeChanged bool `json:"mode_changed"`
}

// ChangeCounts counts the files of a change set, listed or not.
type ChangeCounts struct {
	Added     int `json:"added"`
	Modified  int `json:"modified"`
	Deleted   int `json:"deleted"`
	Held      int `json:"held"`
	Conflicts int `json:"conflicts"`
}

// ChangeSet is the answer to GET changes and POST collect. N is 0 and Files
// empty when nothing is pending.
type ChangeSet struct {
	N         int          `json:"n"`
	Collected string       `json:"collected"`
	Files     []ChangeFile `json:"files"`
	Counts    ChangeCounts `json:"counts"`
	// Truncated says that more files changed than are listed.
	Truncated bool `json:"truncated"`
}

// FileDiff is the answer to GET changes/{n}/diff. Old and New are the text
// of each side, absent where there is no such side or the file is binary.
type FileDiff struct {
	Path      string  `json:"path"`
	Status    string  `json:"status"`
	Binary    bool    `json:"binary"`
	Old       *string `json:"old,omitempty"`
	New       *string `json:"new,omitempty"`
	Truncated bool    `json:"truncated"`
	// Executable and ModeChanged are as in ChangeFile.
	Executable  bool `json:"executable"`
	ModeChanged bool `json:"mode_changed"`
}

// ApplyRequest is the body of POST changes/{n}/apply.
type ApplyRequest struct {
	// Release lets these held paths through (never anything under .git).
	Release []string `json:"release,omitempty"`
	// Only limits the apply to these paths. A folder means what is in it.
	Only []string `json:"only,omitempty"`
}

// ApplyResult is the answer to POST changes/{n}/apply.
type ApplyResult struct {
	Applied   []string `json:"applied"`
	Held      []string `json:"held"`
	Conflicts []string `json:"conflicts"`
	// Backup is the folder that keeps what the apply replaced or deleted.
	Backup string `json:"backup,omitempty"`
}

// Discarded is the answer to POST changes/{n}/discard.
type Discarded struct {
	Discarded bool `json:"discarded"`
}
