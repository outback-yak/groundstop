package modelrunner

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/outback-yak/groundstop/internal/flock"
)

// A download fetches a model's files with a command the user configured,
// such as a script that runs aria2 or curl. Like a model server it is a
// process in a session of its own, so it keeps going when the daemon stops,
// and its folder records how it ended:
//
//	download/lock          held by the download for as long as it runs
//	download/run.json      its process number and when it was started
//	download/download.log  what it printed
//	download/exit          its exit code, once it ended by itself
//
// The exit code is written by a small shell wrapper around the command,
// because a daemon that started a download is not always the one that sees
// it end. A download that was cancelled leaves no exit code.

// Download is one model download the runner can start.
type Download struct {
	// Name tells downloads apart; it is the provider's name. The caller has
	// checked that it is safe in a path.
	Name string
	// Command is the program, by its absolute path, and its arguments.
	Command []string
	// Env is added to the download's environment, as "NAME=value": the
	// token for Hugging Face that the command line sent with the request.
	// It is given to this one process and written nowhere.
	Env []string
}

// DownloadRun is what is known about a model's download at one moment.
type DownloadRun struct {
	// Running says whether the download's process is alive.
	Running bool
	PID     int
	Started string
	// Exit is the exit code of the last run that ended by itself, or nil
	// when none did (never started, cancelled, or still running).
	Exit *int
	// Log is where the download's output goes, when it ever ran.
	Log string
}

const exitFile = "exit"

// exitRecorder runs the command given as its arguments and writes its exit
// code next to its output. Writing to a new name and renaming means a
// reader never sees half a number.
const exitRecorder = `"$@"; code=$?; printf '%s\n' "$code" > exit.tmp && mv -f exit.tmp exit; exit "$code"`

// StartDownload starts a download unless one runs already, and returns at
// once. A download that ran before is started again; the command is
// expected to resume what is there.
func (r *Runner) StartDownload(d Download) (DownloadRun, error) {
	if len(d.Command) == 0 {
		return DownloadRun{}, errors.New("this provider has no download command")
	}
	j := r.download(d.Name)
	if run := r.DownloadStatus(d.Name); run.Running {
		return run, nil
	}
	_ = os.Remove(filepath.Join(j.dir, exitFile))
	argv := append([]string{"/bin/sh", "-c", exitRecorder, "groundstop-download"}, d.Command...)
	_, err := j.start(argv, d.Env...)
	if err != nil && !errors.Is(err, flock.ErrLocked) {
		return DownloadRun{}, err
	}
	return r.DownloadStatus(d.Name), nil
}

// CancelDownload stops a running download and everything it started. What
// it downloaded stays on disk. It reports false when nothing ran.
func (r *Runner) CancelDownload(name string) (bool, error) {
	j := r.download(name)
	stopped, err := j.stop("the download of " + name)
	if err != nil {
		return false, err
	}
	// The wrapper may have written an exit code as it was signalled; a
	// cancelled download did not fail.
	_ = os.Remove(filepath.Join(j.dir, exitFile))
	return stopped, nil
}

// DownloadStatus reports on a download. It changes nothing.
func (r *Runner) DownloadStatus(name string) DownloadRun {
	j := r.download(name)
	var run DownloadRun
	if _, err := os.Stat(j.logPath()); err == nil {
		run.Log = j.logPath()
	}
	if rec, alive := j.running(); alive {
		run.Running, run.PID, run.Started = true, rec.PID, rec.Started
		return run
	}
	if b, err := os.ReadFile(filepath.Join(j.dir, exitFile)); err == nil {
		if code, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			run.Exit = &code
		}
	}
	return run
}

// DownloadTail returns the last lines of a download's output.
func (r *Runner) DownloadTail(name string, lines int) string {
	return r.download(name).tail(lines)
}

// partialSuffixes are the names downloaders give a file they are still
// writing, next to where it will be.
var partialSuffixes = []string{".part", ".partial", ".download", ".tmp", ".incomplete", ".crdownload"}

// OnDisk measures model files: how many bytes of them are on disk, counting
// a partial file next to one that is not there yet, and whether every one
// of them is complete. A file is not complete while a downloader's control
// file (aria2's ".aria2") lies next to it.
//
// Bytes are the blocks a file really occupies, not its apparent size: a
// downloader that fetches ranges in parallel leaves holes that the apparent
// size counts as data.
func OnDisk(files []string) (bytes int64, complete bool) {
	complete = len(files) > 0
	for _, f := range files {
		if n, ok := held(f); ok {
			bytes += n
			if _, err := os.Lstat(f + ".aria2"); err == nil {
				complete = false
			}
			continue
		}
		complete = false
		for _, suffix := range partialSuffixes {
			if n, ok := held(f + suffix); ok {
				bytes += n
				break
			}
		}
	}
	return bytes, complete
}

// held returns the bytes a regular file occupies on disk.
func held(path string) (int64, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return 0, false
	}
	size := fi.Size()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if blocks := int64(st.Blocks) * 512; blocks < size {
			size = blocks
		}
	}
	return size, true
}
