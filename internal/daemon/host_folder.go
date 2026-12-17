package daemon

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
)

// The folder chooser: POST /v1/host/choose-folder shows the system's own
// folder dialog on this computer, so the web app can offer "Choose a
// folder…" where a browser could only upload files. The path comes from
// the user's own dialog, and is still checked before it is answered.

// folderDialogTimeout is how long a dialog may stay open. One left open
// and forgotten would otherwise block the next for ever.
const folderDialogTimeout = 5 * time.Minute

// folderPrompt is what the dialog asks.
const folderPrompt = "Choose the folder a sandbox starts from"

// folderChooserJXA is the macOS dialog, run by osascript. A plain
// AppleScript "choose folder" opens behind the browser, because a process
// started in the background cannot take the front; this panel floats above
// ordinary windows instead, and needs no Automation or Accessibility
// permission. It prints the chosen path, or nothing when the user cancels.
const folderChooserJXA = `ObjC.import("AppKit");
function run(argv) {
  const app = $.NSApplication.sharedApplication;
  app.setActivationPolicy($.NSApplicationActivationPolicyAccessory);
  const panel = $.NSOpenPanel.openPanel;
  panel.canChooseDirectories = true;
  panel.canChooseFiles = false;
  panel.allowsMultipleSelection = false;
  panel.canCreateDirectories = true;
  panel.message = $(argv[0] || "Choose a folder");
  panel.prompt = $("Choose");
  if (argv[1]) panel.directoryURL = $.NSURL.fileURLWithPath($(argv[1]));
  panel.level = $.NSFloatingWindowLevel;
  app.activateIgnoringOtherApps(true);
  return panel.runModal() == $.NSModalResponseOK ? ObjC.unwrap(panel.URL.path) : "";
}`

// folderDialog returns the program that shows the dialog, opened at start
// when start is not empty, or false where there is none. A dialog program
// prints the chosen path; one that prints nothing, or exits with 1, was
// cancelled. Tests replace it with a stand-in.
var folderDialog = func(start string) ([]string, bool) {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/usr/bin/osascript", "-l", "JavaScript", "-e", folderChooserJXA, folderPrompt, start}, true
	case "linux":
		// A daemon run by the service manager may have no display to show
		// a dialog on.
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return nil, false
		}
		if path, err := exec.LookPath("zenity"); err == nil {
			argv := []string{path, "--file-selection", "--directory", "--title=" + folderPrompt}
			if start != "" {
				argv = append(argv, "--filename="+strings.TrimSuffix(start, "/")+"/")
			}
			return argv, true
		}
		if path, err := exec.LookPath("kdialog"); err == nil {
			if start == "" {
				start = "."
			}
			return []string{path, "--title", folderPrompt, "--getexistingdirectory", start}, true
		}
	}
	return nil, false
}

// folderDialogMu keeps to one dialog at a time: a second one would open on
// top of the first and leave the user guessing which is which.
var folderDialogMu sync.Mutex

func (d *Daemon) handleChooseFolder(w http.ResponseWriter, r *http.Request) {
	var req api.ChooseFolderRequest
	if !decodeBody(w, r, &req, true) {
		return
	}
	// A start that is not an existing folder is not passed on: the dialog
	// simply opens where it likes.
	start := ""
	if req.Start != "" && filepath.IsAbs(req.Start) {
		if fi, err := os.Stat(req.Start); err == nil && fi.IsDir() {
			start = filepath.Clean(req.Start)
		}
	}
	argv, ok := folderDialog(start)
	if !ok {
		writeError(w, http.StatusNotImplemented, api.CodeNotSupported, "this computer has no folder dialog Groundstop can show; type the folder's path instead")
		return
	}
	if !folderDialogMu.TryLock() {
		writeError(w, http.StatusConflict, api.CodeBusy, "a folder dialog is already open on this computer; answer it first")
		return
	}
	defer folderDialogMu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), folderDialogTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() != nil:
		// Timed out, or the caller went away: the dialog is closed and
		// counts as cancelled.
		w.WriteHeader(http.StatusNoContent)
		return
	case errors.As(err, &exitErr) && exitErr.ExitCode() == 1:
		w.WriteHeader(http.StatusNoContent) // zenity and kdialog say "cancelled" so
		return
	case err != nil:
		d.log.Warn("folder dialog", "err", err, "stderr", clip(stderr.String(), 400))
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "the folder dialog failed: "+clip(stderr.String()+" "+err.Error(), 400))
		return
	}
	path := strings.TrimRight(out.String(), "\r\n")
	if path == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	fi, err := os.Stat(path)
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\n") || err != nil || !fi.IsDir() {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "the folder dialog answered something that is not an existing folder")
		return
	}
	writeJSON(w, http.StatusOK, api.ChosenFolder{Path: filepath.Clean(path)})
}
