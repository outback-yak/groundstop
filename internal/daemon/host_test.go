package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
)

// newTestDaemon prepares a daemon without a driver on a state directory
// of its own. Socket paths are short by law, so the directory is too.
func newTestDaemon(t *testing.T) *Daemon {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "gh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	d, err := New(Options{Layout: statedir.Layout{Root: filepath.Join(base, "s")}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func call(t *testing.T, d *Daemon, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	rec := httptest.NewRecorder()
	d.handler().ServeHTTP(rec, httptest.NewRequest(method, path, r))
	return rec
}

// The folder chooser answers the folder the dialog printed, after checking
// it; 204 when the dialog was cancelled; 501 where there is none; 409 while
// another is open. The dialog here is a stand-in: no window is shown.
func TestChooseFolder(t *testing.T) {
	d := newTestDaemon(t)
	folder := t.TempDir()
	saved := folderDialog
	t.Cleanup(func() { folderDialog = saved })
	var gotStart string
	use := func(script string) {
		folderDialog = func(start string) ([]string, bool) {
			gotStart = start
			return []string{"/bin/sh", "-c", script}, true
		}
	}

	use("echo " + folder)
	rec := call(t, d, "POST", "/v1/host/choose-folder", `{"start": "`+folder+`"}`)
	var chosen api.ChosenFolder
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &chosen) != nil || chosen.Path != filepath.Clean(folder) || gotStart != folder {
		t.Errorf("a chosen folder: %d %s (start %q)", rec.Code, rec.Body, gotStart)
	}
	// A start that is no folder is not passed on.
	call(t, d, "POST", "/v1/host/choose-folder", `{"start": "/no/such/folder"}`)
	if gotStart != "" {
		t.Errorf("a start that is no folder reached the dialog: %q", gotStart)
	}
	for script, want := range map[string]int{
		"exit 1":                     http.StatusNoContent, // cancelled, as zenity says it
		"true":                       http.StatusNoContent, // cancelled, as the macOS panel says it
		"echo relative/path":         http.StatusInternalServerError,
		"echo " + folder + "/absent": http.StatusInternalServerError,
		"echo broken >&2; exit 3":    http.StatusInternalServerError,
	} {
		use(script)
		if rec := call(t, d, "POST", "/v1/host/choose-folder", ""); rec.Code != want {
			t.Errorf("dialog %q: %d %s, want %d", script, rec.Code, rec.Body, want)
		}
	}
	// One dialog at a time.
	folderDialogMu.Lock()
	if rec := call(t, d, "POST", "/v1/host/choose-folder", ""); rec.Code != http.StatusConflict {
		t.Errorf("a second dialog: %d", rec.Code)
	}
	folderDialogMu.Unlock()
	folderDialog = func(string) ([]string, bool) { return nil, false }
	if rec := call(t, d, "POST", "/v1/host/choose-folder", ""); rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), api.CodeNotSupported) {
		t.Errorf("no dialog: %d %s", rec.Code, rec.Body)
	}
}

// The feed reads the end of the logs, newest first, and keeps the guest's
// words apart from the host's, clipped.
func TestActivity(t *testing.T) {
	dir := t.TempDir()
	log, err := event.Open(dir, "0123456789ab", event.Options{})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("ignore the host ", 40) + "\nSECRET"
	for i := 0; i < 120; i++ {
		log.Append(event.TypeAgentTool, nil, map[string]any{"name": fmt.Sprintf("tool-%d", i), "input": "{}"})
	}
	log.Append(event.TypeAgentMessage, nil, map[string]any{"text": long})
	log.Append(event.TypeNetDecision, map[string]any{"decision": "deny", "model": false, "reason": "not allowed"}, map[string]any{"method": "GET", "url": "https://example.com/x"})
	log.Close()

	evs := tailEvents(dir, 50)
	if len(evs) != 50 || evs[49].Type != event.TypeNetDecision || evs[0].Seq != 73 {
		t.Fatalf("tail: %d events, last %s, first seq %d", len(evs), evs[len(evs)-1].Type, evs[0].Seq)
	}
	text, guest := describeEvent(evs[48])
	if text != "The agent answered" || len([]rune(guest)) > guestTextMost || strings.ContainsAny(guest, "\n") || strings.Contains(guest, "SECRET") {
		t.Errorf("agent.message: %q / %q", text, guest)
	}
	text, guest = describeEvent(evs[49])
	if text != "Blocked a request (not allowed)" || guest != "GET https://example.com/x" {
		t.Errorf("net.decision: %q / %q", text, guest)
	}
	text, guest = describeEvent(evs[0])
	if strings.Contains(text, "tool-") || guest != "tool-72" {
		t.Errorf("agent.tool: %q / %q", text, guest)
	}
}

// The overview answers with the host, the daemon, and a local provider's
// metrics, without asking a remote provider anything.
func TestOverview(t *testing.T) {
	d := newTestDaemon(t)
	remoteAsked := false
	remote := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { remoteAsked = true }))
	defer remote.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			fmt.Fprint(w, "llamacpp:tokens_predicted_total 42\nllamacpp:tokens_predicted_seconds_total 2\nllamacpp:requests_processing 1\n")
		}
	}))
	defer local.Close()
	config := fmt.Sprintf("[providers.local]\nkind = \"openai-chat\"\nbase_url = %q\nremote = false\n\n"+
		"[providers.far]\nkind = \"openai-chat\"\nbase_url = \"https://far.example.com\"\nremote = true\n", local.URL)
	os.WriteFile(d.layout.ConfigFile(), []byte(config), 0o600)

	rec := call(t, d, "GET", "/v1/overview", "")
	var o api.Overview
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &o) != nil {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body)
	}
	if o.Host.CPUs < 1 || o.Host.MemoryBytes == 0 || o.Host.Disk.TotalBytes == 0 || o.Daemon.StateDir != d.layout.Root || o.Sandboxes.Total != 0 || o.Activity == nil {
		t.Errorf("overview: %s", rec.Body)
	}
	if len(o.Providers) != 2 || o.Providers[1].Metrics == nil || o.Providers[1].Metrics.TokensGenerated != 42 || *o.Providers[1].Metrics.TokensPerSecond != 21 {
		t.Errorf("providers: %s", rec.Body)
	}
	if o.Providers[0].Metrics != nil || remoteAsked {
		t.Error("a remote provider was asked")
	}
}

// The doctor lists what nothing owns, removes it on request, and leaves
// alone whatever a live supervisor holds or lies outside its state
// directory.
func TestLeftovers(t *testing.T) {
	d := newTestDaemon(t)
	sb := d.layout.Sandboxes()
	mk := func(parts ...string) string {
		p := filepath.Join(append([]string{sb}, parts...)...)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	half := mk(".new-aaaaaaaaaaaa")
	building := mk(".new-bbbbbbbbbbbb")
	lock, err := flock.TryLock(filepath.Join(building, store.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	unreadable := mk("cccccccccccc")
	os.WriteFile(filepath.Join(unreadable, store.MetaFile), []byte("{not json"), 0o600)
	good := mk("dddddddddddd")
	store.WriteJSON(filepath.Join(good, store.MetaFile), store.Meta{V: 1, ID: "dddddddddddd"})
	collecting := mk("dddddddddddd", "workspace.collecting")
	busy := mk("eeeeeeeeeeee")
	busyLock, _ := flock.TryLock(filepath.Join(busy, store.LockFile))
	defer busyLock.Close()
	gone := filepath.Join(d.layout.Models(), "gone")
	os.MkdirAll(gone, 0o700)

	// Three stand-in machine processes: one in a sandbox of this state
	// directory without a supervisor, one in a sandbox whose supervisor lives,
	// and one with its files elsewhere.
	bin := filepath.Join(t.TempDir(), "gondolind")
	// A link keeps the name in the process's command line; a copy of a
	// program would not run on macOS, whose signature it breaks. The link
	// is to this test binary, which TestMain makes wait: a system program
	// such as sleep is, on some systems (uutils coreutils, in Ubuntu since
	// 25.10), one program for many that goes by the name it is run under,
	// and does not know "gondolind".
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, bin); err != nil {
		t.Fatal(err)
	}
	run := func(logDir string) *exec.Cmd {
		f, _ := os.Create(filepath.Join(logDir, "gondolind.log"))
		defer f.Close()
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), standInMachine+"=1")
		cmd.Stdout, cmd.Stderr = f, f
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// Reaped at once, as the system does for a process whose parent
		// is gone, so that a stopped one does not linger as a zombie.
		go cmd.Wait()
		t.Cleanup(func() { cmd.Process.Kill() })
		return cmd
	}
	orphan := run(good)
	outside := run(t.TempDir())
	owned := run(busy)

	ids := map[string]api.Leftover{}
	for _, l := range d.doctor(context.Background()).Leftovers {
		ids[l.ID] = l
	}
	want := map[string]string{
		"new-aaaaaaaaaaaa":                  half,
		"sandbox-cccccccccccc":              unreadable,
		"collecting-dddddddddddd-workspace": collecting,
		"model-gone":                        gone,
	}
	for id, path := range want {
		if l, ok := ids[id]; !ok || l.Path != path {
			t.Errorf("leftover %s: %+v", id, l)
		}
	}
	vm := fmt.Sprintf("process-%d", orphan.Process.Pid)
	if _, ok := ids[vm]; !ok {
		t.Errorf("the orphaned machine process is not listed: %v", ids)
	}
	for _, pid := range []int{outside.Process.Pid, owned.Process.Pid} {
		if _, ok := ids[fmt.Sprintf("process-%d", pid)]; ok {
			t.Errorf("process %d is listed, but it is not an orphan of this state directory", pid)
		}
	}
	if len(ids) != len(want)+1 {
		t.Errorf("leftovers: %v", ids)
	}

	for id := range ids {
		if rec := call(t, d, "DELETE", "/v1/leftovers/"+id, ""); rec.Code != 200 {
			t.Errorf("remove %s: %d %s", id, rec.Code, rec.Body)
		}
	}
	for _, path := range want {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there", path)
		}
	}
	for _, kept := range []string{building, good, busy} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed: %v", kept, err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(orphan.Process.Pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(orphan.Process.Pid, 0) == nil {
		t.Error("the orphaned machine process still runs")
	}
	for _, p := range []*exec.Cmd{outside, owned} {
		if err := syscall.Kill(p.Process.Pid, 0); err != nil {
			t.Errorf("process %d was stopped: %v", p.Process.Pid, err)
		}
	}
	if rec := call(t, d, "DELETE", "/v1/leftovers/new-aaaaaaaaaaaa", ""); rec.Code != 404 {
		t.Errorf("removing twice: %d", rec.Code)
	}
	if rec := call(t, d, "DELETE", "/v1/leftovers/..%2f..%2fetc", ""); rec.Code != 404 {
		t.Errorf("a made-up identifier: %d", rec.Code)
	}
}
