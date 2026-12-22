// Package onboard works out what a new computer still needs before its
// first sandbox, and which model suits it. It reads figures and returns
// advice; it starts, downloads and changes nothing. The command line's
// "groundstop setup" and the web app's welcome page both show what it says.
package onboard

import (
	"fmt"
	"sort"
)

const (
	// SharePercent is the part of the computer's memory that models may
	// use: the daemon's rule when a model starts. The rest is the system's.
	SharePercent = 85

	// What one sandbox takes from the computer, measured with the gondolin
	// driver (docs/REQUIREMENTS.md, "Memory"): idle, with its browser open on a page, and
	// at the most with the default memory setting of 2G (2,448 MiB).
	SandboxIdle    = 400_000_000
	SandboxBrowser = 1_600_000_000
	SandboxMost    = 2448 << 20

	// ComfortableSandboxes is how many sandboxes at their most must fit
	// beside a model for it to be called comfortable. Two, so that the
	// better model wins as soon as a second sandbox fits beside it: the
	// built-in models are one model at several sizes, and the smallest
	// leaves the most room on every computer.
	ComfortableSandboxes = 2

	// DiskMargin is the free space that must remain after a download: the
	// base disk, sandboxes' disks and change sets need room.
	DiskMargin = 10_000_000_000
)

// Model is a model as the advice needs it.
type Model struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	// Bytes is the size of its files; Have how much of them is here.
	Bytes int64 `json:"bytes"`
	Have  int64 `json:"have_bytes"`
	// MemoryBytes is what serving it takes.
	MemoryBytes int64 `json:"memory_bytes"`
	// Builtin says the project ships and tunes it; Default that it is the
	// one sandboxes use when nothing says otherwise.
	Builtin bool `json:"builtin"`
	Default bool `json:"default"`
	// Prefer says which of two models that suit equally is the better one:
	// the higher. The built-in recipes carry it.
	Prefer int `json:"prefer,omitempty"`
	// Installed says every file is here; Ready that its server answers.
	Installed bool `json:"installed"`
	Ready     bool `json:"ready"`
	// Problem is why it cannot start, other than files not downloaded yet.
	Problem string `json:"problem,omitempty"`
}

// Fit is how one model sits on this computer.
type Fit struct {
	Model
	// Starts says the daemon would start it: it fits in the models' share.
	Starts bool `json:"starts"`
	// RoomBytes is what is left of that share for sandboxes, and Sandboxes
	// how many fit in it at their most.
	RoomBytes int64 `json:"room_bytes"`
	Sandboxes int   `json:"sandboxes"`
	// Comfortable says two sandboxes or more fit beside it.
	Comfortable bool `json:"comfortable"`
	// DownloadBytes is what is still to download; DiskShortBytes how much
	// space is missing for that, zero when there is enough.
	DownloadBytes  int64 `json:"download_bytes"`
	DiskShortBytes int64 `json:"disk_short_bytes"`
	// Why says it in a sentence.
	Why string `json:"why"`
}

// Advice is which model to use on this computer.
type Advice struct {
	MemoryBytes   int64 `json:"memory_bytes"`
	ShareBytes    int64 `json:"share_bytes"`
	DiskFreeBytes int64 `json:"disk_free_bytes"`
	// Pick is the model to use, or empty when none fits. Reason says why,
	// and what to do when none does.
	Pick   string `json:"pick"`
	Reason string `json:"reason"`
	// Have says a model is already here and ready or installed, so nothing
	// needs downloading.
	Have bool `json:"have"`
	// Fits has every model looked at, the best first.
	Fits []Fit `json:"fits"`
}

// GB writes a size in billions of bytes, as models' sizes are given.
func GB(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 9_950_000_000:
		return fmt.Sprintf("%.0f GB", float64(n)/1e9)
	case n >= 100_000_000:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	default:
		return fmt.Sprintf("%d MB", n/1_000_000)
	}
}

// Sold writes a computer's memory as it is sold: in units of 2^30 bytes,
// which makers call GB. Models' sizes, and every other figure here, are in
// billions of bytes, so a computer sold with 96 GB has 103 GB of them.
func Sold(n int64) string {
	return fmt.Sprintf("%.0f GB", float64(n)/(1<<30))
}

// Advise says which of the models suits a computer with this much memory
// and free disk space. The order of preference: a model that is ready, then
// one whose files are here, then the default when two sandboxes fit
// beside it, then the best that leaves room for two, then the best that
// leaves room for one. The best is the one its recipe prefers most, else
// the one that takes more memory. A model that does not start, or leaves
// no room for a sandbox, is never picked.
func Advise(memory, diskFree int64, models []Model) Advice {
	a := Advice{MemoryBytes: memory, ShareBytes: memory * SharePercent / 100, DiskFreeBytes: diskFree}
	for _, m := range models {
		a.Fits = append(a.Fits, fit(m, a.ShareBytes, diskFree))
	}
	sort.SliceStable(a.Fits, func(i, j int) bool {
		if ri, rj := rank(a.Fits[i]), rank(a.Fits[j]); ri != rj {
			return ri > rj
		}
		if pi, pj := a.Fits[i].Prefer, a.Fits[j].Prefer; pi != pj {
			return pi > pj
		}
		return a.Fits[i].MemoryBytes > a.Fits[j].MemoryBytes
	})
	if len(a.Fits) > 0 && rank(a.Fits[0]) > 0 {
		best := a.Fits[0]
		a.Pick, a.Have = best.ID, best.Ready || best.Installed
		a.Reason = best.Why
		return a
	}
	switch {
	case memory <= 0:
		a.Reason = "this computer does not say how much memory it has, so no model is suggested; pick one with: groundstop model ls"
	case len(models) == 0:
		a.Reason = "there are no models to choose from; add one with: groundstop model add <owner/repo>"
	default:
		a.Reason = fmt.Sprintf("no built-in model fits in %s, which is %d%% of this computer's memory, with room for a sandbox. "+
			"Use a smaller model: add one with \"groundstop model add <owner/repo>\", or point Groundstop at a server you run with \"groundstop provider add\"",
			GB(a.ShareBytes), SharePercent)
	}
	return a
}

func fit(m Model, share, diskFree int64) Fit {
	f := Fit{Model: m}
	f.DownloadBytes = max(m.Bytes-m.Have, 0)
	if m.Installed {
		f.DownloadBytes = 0
	}
	if need := f.DownloadBytes + DiskMargin; f.DownloadBytes > 0 && diskFree < need {
		f.DiskShortBytes = need - diskFree
	}
	// A model that says nothing of its memory (a server the user runs) is
	// taken to fit: Groundstop does not start it.
	f.Starts = m.Problem == "" && (m.MemoryBytes <= 0 || m.MemoryBytes <= share)
	if f.Starts && share > 0 {
		f.RoomBytes = share - max(m.MemoryBytes, 0)
		f.Sandboxes = int(f.RoomBytes / SandboxMost)
		f.Comfortable = f.Sandboxes >= ComfortableSandboxes
	}
	name := m.ID
	switch {
	case m.Problem != "":
		f.Why = fmt.Sprintf("%s cannot start: %s", name, m.Problem)
	case !f.Starts:
		f.Why = fmt.Sprintf("%s needs about %s of memory and models may use %s here", name, GB(m.MemoryBytes), GB(share))
	case f.Sandboxes == 0:
		f.Why = fmt.Sprintf("%s starts, but leaves %s, which is not enough for a sandbox", name, GB(f.RoomBytes))
	default:
		how := "it starts and leaves about %s for sandboxes: room for %d at their most"
		if f.Sandboxes == 1 {
			how = "it starts and leaves about %s for sandboxes: room for %d, so run one at a time"
		}
		f.Why = name + ": " + fmt.Sprintf(how, GB(f.RoomBytes), f.Sandboxes)
		switch {
		case m.Ready:
			f.Why += "; it is running"
		case m.Installed:
			f.Why += "; its files are here"
		case f.DiskShortBytes > 0:
			f.Why += fmt.Sprintf("; its download of %s needs %s more free disk space", GB(f.DownloadBytes), GB(f.DiskShortBytes))
		default:
			f.Why += fmt.Sprintf("; %s to download", GB(f.DownloadBytes))
		}
	}
	return f
}

// rank orders fits; zero and below is never picked.
func rank(f Fit) int {
	if !f.Starts || f.Sandboxes == 0 {
		return 0
	}
	n := 1
	if f.Comfortable {
		n += 8
	}
	if f.Comfortable && f.Default {
		n += 4
	}
	if f.Builtin {
		n += 2
	}
	// What is here already beats what would have to be downloaded, and a
	// download that does not fit on the disk comes last of what is usable.
	switch {
	case f.Ready:
		n += 64
	case f.Installed:
		n += 32
	case f.DiskShortBytes == 0:
		n += 16
	}
	return n
}
