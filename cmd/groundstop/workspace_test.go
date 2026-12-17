package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/workspace"
)

func putFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func apiCode(err error) string {
	var e *api.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// TestWorkspaceOfAStoppedSandbox runs the workspace's routes and commands
// against a sandbox whose machine is off: the daemon does the work itself,
// holding the sandbox's lock. The fake driver cannot copy a workspace out,
// so the change set is made here from a folder that plays the guest's copy.
func TestWorkspaceOfAStoppedSandbox(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	project := h.project("")
	project, _ = filepath.EvalSymlinks(project)
	putFile(t, filepath.Join(project, "README.md"), "hello\n")
	putFile(t, filepath.Join(project, "old.txt"), "old\n")
	putFile(t, filepath.Join(project, ".git", "config"), "[core]\n")

	sb := h.start(project)
	id := sb.ID
	ctx := context.Background()
	dir := h.layout.Sandbox(id)
	if _, err := os.Stat(filepath.Join(dir, workspace.BaselineFile)); err != nil {
		t.Fatalf("no baseline after the start: %v", err)
	}
	// A running sandbox whose driver cannot copy out says so.
	if _, err := h.cl.Collect(ctx, id); apiCode(err) != api.CodeNotImplemented {
		t.Fatalf("collect from the fake driver: %v", err)
	}
	if _, err := h.cl.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := h.cl.Collect(ctx, id); apiCode(err) != api.CodeSandboxStopped {
		t.Fatalf("collect from a stopped sandbox: %v", err)
	}
	if set, err := h.cl.Changes(ctx, id); err != nil || set.N != 0 || set.Files == nil {
		t.Fatalf("changes before any collection: %+v %v", set, err)
	}

	// What the guest's copy holds now.
	guest := filepath.Join(dir, store.WorkspaceDir)
	putFile(t, filepath.Join(guest, "README.md"), "hello\nworld\n")
	putFile(t, filepath.Join(guest, "notes.md"), "one line\n")
	putFile(t, filepath.Join(guest, ".envrc"), "echo hi\n")
	putFile(t, filepath.Join(guest, ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/x\n")
	putFile(t, filepath.Join(guest, "pic.png"), "\x89PNG\r\n\x1a\nxxxx")
	putFile(t, filepath.Join(guest, "evil\x1b[2J.txt"), "x")
	spec, _ := store.ReadSpec(dir)
	ws := workspace.New(dir, project, workspace.RulesFor(project, spec.Workspace.Exclude))
	c, err := ws.Collect(guest, "user")
	if err != nil || c.N != 1 {
		t.Fatalf("collect: %+v %v", c, err)
	}

	stdout, stderr, code := h.cli("sandbox", "diff", id, "--json")
	set := decode[api.ChangeSet](t, stdout)
	if code != cli.ExitOK || set.N != 1 || set.Counts.Added != 3 || set.Counts.Modified != 2 || set.Counts.Deleted != 1 || set.Counts.Held != 2 {
		t.Fatalf("diff --json: exit %d %+v %s", code, set, stderr)
	}
	stdout, _, code = h.cli("sandbox", "diff", id)
	if code != cli.ExitOK || !strings.Contains(stdout, "M README.md") || !strings.Contains(stdout, "A .envrc  held") || strings.Contains(stdout, "\x1b") {
		t.Fatalf("diff:\n%s", stdout)
	}
	stdout, _, code = h.cli("sandbox", "diff", id, "README.md")
	if code != cli.ExitOK || !strings.Contains(stdout, "--- a/README.md\n+++ b/README.md\n@@ -1 +1,2 @@\n hello\n+world\n") {
		t.Fatalf("diff of a file:\n%s", stdout)
	}

	// The image, served as what it is and with no rights in a browser.
	raw := &http.Client{Transport: client.Transport(h.layout.Socket())}
	resp, err := raw.Get("http://groundstop/v1/sandboxes/" + id + "/changes/1/file?path=pic.png")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("Content-Security-Policy") != "sandbox" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(string(body), "\x89PNG") {
		t.Fatalf("file: %d %v", resp.StatusCode, resp.Header)
	}
	if _, err := h.cl.Apply(ctx, id, 2, api.ApplyRequest{}); apiCode(err) != api.CodeStaleChangeSet {
		t.Fatalf("apply of a stale change set: %v", err)
	}
	if _, err := h.cl.Diff(ctx, id, 1, "../../etc/passwd"); apiCode(err) != api.CodeNotFound {
		t.Fatalf("diff of a path not in the change set: %v", err)
	}

	// Apply: held files wait, and the command says so with exit code 4.
	stdout, _, code = h.cli("sandbox", "apply", id, "--json")
	res := decode[api.ApplyResult](t, stdout)
	if code != cli.ExitWaiting || len(res.Applied) != 4 || len(res.Held) != 2 || res.Backup == "" {
		t.Fatalf("apply: exit %d %+v", code, res)
	}
	for p, want := range map[string]string{"README.md": "hello\nworld\n", "notes.md": "one line\n", ".git/config": "[core]\n"} {
		if b, _ := os.ReadFile(filepath.Join(project, p)); string(b) != want {
			t.Errorf("%s is %q", p, b)
		}
	}
	for _, p := range []string{"old.txt", ".envrc"} {
		if _, err := os.Lstat(filepath.Join(project, p)); err == nil {
			t.Errorf("%s is in the project folder", p)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(res.Backup, "old.txt")); string(b) != "old\n" {
		t.Errorf("the backup of old.txt is %q", b)
	}
	// Releasing .git does nothing; releasing .envrc writes it.
	stdout, _, code = h.cli("sandbox", "apply", id, "--release", ".envrc", "--release", ".git", "--json")
	res = decode[api.ApplyResult](t, stdout)
	if code != cli.ExitWaiting || len(res.Applied) != 1 || res.Applied[0] != ".envrc" || len(res.Held) != 1 {
		t.Fatalf("release: exit %d %+v", code, res)
	}
	sb = h.get(id)
	if sb.Changes == nil || sb.Changes.N != 1 || sb.Changes.Pending != 1 || sb.Changes.Held != 1 || sb.Changes.Applied != 5 || sb.PendingChanges != 1 {
		t.Fatalf("changes state: %+v", sb.Changes)
	}

	_, _, code = h.cli("sandbox", "discard", id)
	if code != cli.ExitOK {
		t.Fatalf("discard: exit %d", code)
	}
	sb = h.get(id)
	if sb.Changes == nil || sb.Changes.N != 0 || sb.Changes.Pending != 0 {
		t.Fatalf("changes state after discard: %+v", sb.Changes)
	}
	stdout, _, _ = h.cli("sandbox", "diff", id)
	if !strings.Contains(stdout, "Nothing is pending") {
		t.Fatalf("diff after discard: %s", stdout)
	}

	// Each of it is in the event log, in order and without gaps.
	evs := h.log(id)
	requireNoGaps(t, evs)
	var types []string
	for _, ev := range evs {
		if strings.HasPrefix(ev.Type, "workspace.") {
			types = append(types, ev.Type)
		}
	}
	if strings.Join(types, " ") != "workspace.baseline workspace.applied workspace.applied workspace.discarded" {
		t.Fatalf("workspace events: %v", types)
	}
	if last := evs[len(evs)-1]; last.Type != "workspace.discarded" || last.Data["n"] != float64(1) {
		t.Fatalf("last event: %+v", last)
	}
	st, _ := store.ReadState(dir)
	if st.LastSeq != evs[len(evs)-1].Seq {
		t.Fatalf("state's last_seq %d, log's %d", st.LastSeq, evs[len(evs)-1].Seq)
	}
}
