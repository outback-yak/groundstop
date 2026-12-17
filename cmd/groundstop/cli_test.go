package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/driver/fake"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
)

// decode reads the JSON a command printed.
func decode[T any](t *testing.T, stdout string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Fatalf("output is not the expected JSON: %v\n%s", err, stdout)
	}
	return v
}

// refusal runs "groundstop run" expecting it to wait on the user (exit 4) and
// returns what the sandbox file asks for.
func (h *harness) refusal(args ...string) *api.Acceptance {
	h.t.Helper()
	stdout, stderr, code := h.cli(append([]string{"run", "--json"}, args...)...)
	if code != cli.ExitWaiting {
		h.t.Fatalf("groundstop run %v exited %d, want 4 (waiting on the user)\n%s%s", args, code, stdout, stderr)
	}
	body := decode[api.ErrorBody](h.t, stdout)
	if body.Error == nil || body.Error.Code != api.CodeAcceptanceRequired || body.Error.Acceptance == nil {
		h.t.Fatalf("refusal is not an acceptance request: %s", stdout)
	}
	if len(body.Error.Acceptance.Hash) != 64 {
		h.t.Fatalf("acceptance hash %q", body.Error.Acceptance.Hash)
	}
	return body.Error.Acceptance
}

// started runs "groundstop run" expecting a sandbox.
func (h *harness) started(args ...string) api.Sandbox {
	h.t.Helper()
	stdout, stderr, code := h.cli(append([]string{"run", "--json"}, args...)...)
	if code != cli.ExitOK {
		h.t.Fatalf("groundstop run %v exited %d, want 0\n%s%s", args, code, stdout, stderr)
	}
	return decode[api.Sandbox](h.t, stdout)
}

func (h *harness) count() int {
	h.t.Helper()
	list, err := h.cl.List(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return len(list)
}

func fieldNames(acc *api.Acceptance) string {
	var names []string
	for _, f := range acc.Fields {
		names = append(names, f.Field)
	}
	return strings.Join(names, " ")
}

// SPEC 4.1 and threat model B7: a sandbox file is a request, not a grant.
// A widening field is refused without acceptance, accepted with the right
// hash, remembered for that file and hash, and asked about again after the
// field changes.
func TestSandboxFileNeedsAcceptance(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")

	// A file that widens nothing starts without any question.
	plain := h.project("name = \"plain\"\n[resources]\ncpus = 2\n")
	if sb := h.started(plain); sb.NetworkMode != "sealed" || sb.AcceptedHash != "" {
		t.Fatalf("plain sandbox: %+v", sb)
	}
	if h.count() != 1 {
		t.Fatal("expected one sandbox")
	}

	// A file that opens the network is refused, and nothing is started.
	dir := h.project("name = \"cloned-repo\"\n[network]\nmode = \"open\"\n")
	file, _ := filepath.EvalSymlinks(filepath.Join(dir, "groundstop.toml"))
	acc := h.refusal(dir)
	if acc.File != file || fieldNames(acc) != "network.mode" || acc.Fields[0].Value != "open" || acc.Fields[0].Why == "" {
		t.Fatalf("what the user is shown: %+v", acc)
	}
	if h.count() != 1 {
		t.Fatal("an unaccepted sandbox file started a sandbox")
	}
	// Asking again changes nothing: the refusal is not remembered as consent.
	if again := h.refusal(dir); again.Hash != acc.Hash {
		t.Fatal("the hash of an unchanged file changed")
	}
	// The path of the file itself works like the path of its folder.
	if byFile := h.refusal(file); byFile.Hash != acc.Hash {
		t.Fatal("the file and its folder give different hashes")
	}

	// A wrong hash is refused. There is no flag that accepts whatever the
	// file says.
	wrong := strings.Repeat("0", 64)
	if got := h.refusal(dir, "--accept", wrong); got.Hash != acc.Hash {
		t.Fatal("a wrong hash changed the answer")
	}
	for _, flag := range []string{"--accept-all", "--yes", "--force"} {
		if _, _, code := h.cli("run", dir, flag); code != cli.ExitUsage {
			t.Fatalf("run %s exited %d, want a usage error", flag, code)
		}
	}
	if h.count() != 1 {
		t.Fatal("a refused run started a sandbox")
	}

	// The right hash is accepted.
	sb := h.started(dir, "--accept", acc.Hash)
	if sb.NetworkMode != "open" || sb.AcceptedHash != acc.Hash || sb.Name != "cloned-repo" {
		t.Fatalf("accepted sandbox: %+v", sb)
	}
	// The answer is remembered for that file path and hash: no question now.
	if sb := h.started(dir); sb.AcceptedHash != acc.Hash {
		t.Fatalf("remembered acceptance: %+v", sb)
	}
	// A daemon restart does not forget it either.
	h.stopDaemon()
	h.startDaemon("--driver", "fake")
	h.started(dir)

	// A field that does not widen access can change freely.
	h.writeFile(dir, "name = \"renamed\"\n[network]\nmode = \"open\"\n[resources]\ncpus = 8\n[agent]\ntask = \"other\"\n")
	if sb := h.started(dir); sb.Name != "renamed" {
		t.Fatalf("after a harmless change: %+v", sb)
	}

	// A widening field changes: the hash changes, and Groundstop asks again.
	h.writeFile(dir, "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"registry.npmjs.org\"\nmethods = [\"GET\"]\n")
	acc2 := h.refusal(dir)
	if acc2.Hash == acc.Hash || fieldNames(acc2) != "network.mode network.allow[0]" {
		t.Fatalf("after the field changed: %+v", acc2)
	}
	if !strings.Contains(acc2.Fields[1].Value, "registry.npmjs.org") || !strings.Contains(acc2.Fields[1].Value, "GET") {
		t.Fatalf("the rule is not shown: %+v", acc2.Fields[1])
	}
	// The old acceptance does not cover the new request.
	if got := h.refusal(dir, "--accept", acc.Hash); got.Hash != acc2.Hash {
		t.Fatal("the old hash was taken for the changed file")
	}
	h.started(dir, "--accept", acc2.Hash)

	// One more rule is one more change.
	h.writeFile(dir, "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"registry.npmjs.org\"\nmethods = [\"GET\"]\n[[network.allow]]\nhost = \"*.evil.example\"\n")
	acc3 := h.refusal(dir)
	if acc3.Hash == acc2.Hash || !strings.Contains(fieldNames(acc3), "network.allow[1]") {
		t.Fatalf("after a rule was added: %+v", acc3)
	}

	// Going back to a version that was accepted earlier does not ask again:
	// the answer was for that file path and that hash.
	h.writeFile(dir, "[network]\nmode = \"open\"\n")
	h.started(dir)

	// The same file somewhere else is another request.
	copyDir := h.project("[network]\nmode = \"open\"\n")
	if other := h.refusal(copyDir); other.Hash == acc.Hash {
		t.Fatal("a file in another folder has the same hash")
	}

	// A source outside the file's folder needs acceptance, and the user is
	// shown where it really is, also when a link inside the project hides it.
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	escape := h.project("[workspace]\nsource = \"..\"\n")
	if acc := h.refusal(escape); fieldNames(acc) != "workspace.source" {
		t.Fatalf("source ..: %+v", acc)
	}
	linked := h.project("[workspace]\nsource = \"vendor\"\n")
	if err := os.Symlink(outside, filepath.Join(linked, "vendor")); err != nil {
		t.Fatal(err)
	}
	if acc := h.refusal(linked); fieldNames(acc) != "workspace.source" || acc.Fields[0].Value != outside {
		t.Fatalf("source through a link: %+v", acc)
	}

	// Every other widening field asks too.
	for content, want := range map[string]string{
		"[workspace]\napply = \"auto\"\n":  "workspace.apply",
		"[model]\nprovider = \"hosted\"\n": "model.provider",
	} {
		if acc := h.refusal(h.project(content)); fieldNames(acc) != want {
			t.Errorf("%q asks about %q, want %q", content, fieldNames(acc), want)
		}
	}

	// The human form shows the same and exits the same way.
	_, stderr, code := h.cli("run", copyDir)
	if code != cli.ExitWaiting || !strings.Contains(stderr, "network.mode") || !strings.Contains(stderr, "--accept ") {
		t.Fatalf("human refusal: exit %d\n%s", code, stderr)
	}
}

// At a terminal the command line shows the fields and asks once.
func TestInteractiveAcceptance(t *testing.T) {
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	t.Setenv(statedir.EnvVar, h.layout.Root)
	dir := h.project("[network]\nmode = \"open\"\n")

	ask := func(answer string) (int, string) {
		var out, errb bytes.Buffer
		app := &cli.App{Stdin: strings.NewReader(answer), Stdout: &out, Stderr: &errb, Interactive: true}
		return app.Run([]string{"run", dir}), errb.String()
	}
	for _, no := range []string{"n\n", "\n", "", "maybe\n"} {
		code, shown := ask(no)
		if code != cli.ExitWaiting || !strings.Contains(shown, "network.mode") || !strings.Contains(shown, "[y/N]") {
			t.Fatalf("answer %q: exit %d\n%s", no, code, shown)
		}
	}
	if h.count() != 0 {
		t.Fatal("a sandbox started without a yes")
	}
	if code, shown := ask("y\n"); code != cli.ExitOK {
		t.Fatalf("answer y: exit %d\n%s", code, shown)
	}
	// Asked once: the second run has no question to answer.
	if code, shown := ask(""); code != cli.ExitOK || strings.Contains(shown, "[y/N]") {
		t.Fatalf("second run: exit %d\n%s", code, shown)
	}
	if h.count() != 2 {
		t.Fatalf("%d sandboxes, want 2", h.count())
	}
}

// A sandbox file cannot open what this version does not understand.
func TestInvalidSandboxFilesAreRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	for name, content := range map[string]string{
		"a newer spec version": "spec = 2\n",
		"an unknown field":     "[network]\nmode = \"open\"\nbypass = true\n",
		"mount mode":           "[workspace]\nmode = \"mount\"\n", // the fake driver does not offer it
		"an image by tag":      "[image]\nref = \"example.com/base:latest\"\n",
	} {
		stdout, _, code := h.cli("run", "--json", h.project(content))
		body := decode[api.ErrorBody](t, stdout)
		if code != cli.ExitFailure || body.Error == nil || body.Error.Code != api.CodeInvalidSandboxFile {
			t.Errorf("%s: exit %d, %s", name, code, stdout)
		}
	}
	if h.count() != 0 {
		t.Fatal("an invalid sandbox file started a sandbox")
	}
}

// A sandbox file that came with a project cannot make git's own folder, or
// a folder of tool configuration, the workspace: from inside it the files
// would lose the names that protect them, and an apply would write git's
// configuration and hooks (SPEC 6.4). No acceptance opens this.
func TestSandboxFileCannotNameAProtectedSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	for _, source := range []string{".git", ".git/hooks", ".vscode", ".claude"} {
		dir := h.project("[workspace]\nsource = \"" + source + "\"\n\n[agent]\ntask = \"tidy up\"\n")
		if err := os.MkdirAll(filepath.Join(dir, source), 0o755); err != nil {
			t.Fatal(err)
		}
		stdout, _, code := h.cli("run", "--json", dir)
		body := decode[api.ErrorBody](t, stdout)
		if code != cli.ExitFailure || body.Error == nil || body.Error.Code != api.CodeInvalidSandboxFile {
			t.Errorf("source %s: exit %d, %s", source, code, stdout)
		}
	}
	if h.count() != 0 {
		t.Fatal("a sandbox file started a sandbox in a protected folder")
	}
}

// SPEC 12: every command accepts --json, and the exit codes are 0 success,
// 1 failure, 2 usage error, 3 the daemon is not running, 4 waiting on the
// user.
func TestCommandLineContract(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	missing := "000000000000"

	// 3: the daemon is not running. Every command that needs it says so.
	for _, args := range [][]string{
		{"ls"}, {"run"}, {"sandbox", "show", missing}, {"sandbox", "stop", missing}, {"sandbox", "rm", missing, "--yes"}, {"sandbox", "events", missing},
		{"sandbox", "rename", missing, "new-name"},
	} {
		stdout, _, code := h.cli(append(args, "--json")...)
		if code != cli.ExitNoDaemon || decode[api.ErrorBody](t, stdout).Error.Code != "daemon_not_running" {
			t.Errorf("%v without a daemon: exit %d, %s", args, code, stdout)
		}
	}
	// version works without a daemon and says there is none.
	stdout, _, code := h.cli("version", "--json")
	if v := decode[map[string]any](t, stdout); code != cli.ExitOK || v["daemon"] != nil || v["api"] != "v1" || v["sandbox_file"] != float64(1) {
		t.Errorf("version without a daemon: exit %d, %s", code, stdout)
	}

	// 2: usage errors, before anything is asked of the daemon.
	for _, args := range [][]string{
		{}, {"frobnicate"}, {"ls", "extra"}, {"ls", "--nope"}, {"sandbox", "show"}, {"sandbox", "show", "not a sandbox!"},
		{"sandbox", "stop", "../../etc"}, {"sandbox", "rm"}, {"sandbox", "events"}, {"run", "a", "b"}, {"daemon", "extra"},
		{"sandbox", "rename"}, {"sandbox", "rename", missing}, {"sandbox", "rename", missing, "a", "b"},
	} {
		if _, _, code := h.cli(args...); code != cli.ExitUsage {
			t.Errorf("groundstop %v exited %d, want 2", args, code)
		}
	}
	// The hidden commands are not for users.
	if _, _, code := h.cli("supervisor"); code != cli.ExitUsage {
		t.Errorf("supervisor without arguments exited %d", code)
	}

	// 1: a daemon whose driver cannot work cannot start a sandbox, and says
	// why. Without --driver it has its platform's driver, whose parts are not
	// in the harness's empty data directory, or, on a platform without one,
	// no driver at all.
	h.startDaemon()
	stdout, _, code = h.cli("run", "--json", h.project(""))
	if body := decode[api.ErrorBody](t, stdout); code != cli.ExitFailure || body.Error.Code != api.CodeDriverUnavailable {
		t.Errorf("run without a working driver: exit %d, %s", code, stdout)
	}
	_, stderr, _ := h.cli("run", h.project(""))
	want := []string{"--driver fake", "isolation"}
	if drivers.Default() != "" {
		want = []string{"not set up", "groundstop start"}
	}
	for _, w := range want {
		if !strings.Contains(stderr, w) {
			t.Errorf("the refusal does not explain itself (no %q): %s", w, stderr)
		}
	}
	if h.count() != 0 {
		t.Fatal("a daemon without a working driver started a sandbox")
	}
	// A second daemon on the same state directory refuses to start.
	if _, stderr, code := h.cli("daemon"); code != cli.ExitFailure || !strings.Contains(stderr, "already running") {
		t.Errorf("second daemon: exit %d, %s", code, stderr)
	}
	h.stopDaemon()

	// The fake driver only by an explicit flag, and never without a warning.
	h.startDaemon("--driver", "fake")
	if !strings.Contains(h.daemonLog.String(), "NO isolation") {
		t.Errorf("the daemon started the fake driver without a warning:\n%s", h.daemonLog.String())
	}
	if _, _, code := h.cli("run", h.project(""), "--driver", "vz"); code != cli.ExitFailure {
		t.Errorf("run with a driver the daemon does not use exited %d", code)
	}

	// 0: the ordinary life of a sandbox, in both output forms.
	dir := h.project(behave(fake.Polite))
	stdout, stderr, code = h.cli("run", dir, "--task", "say hello")
	if code != cli.ExitOK || !strings.Contains(stdout, "Started sandbox") || !strings.Contains(stderr, "NO isolation") {
		t.Fatalf("run: exit %d\n%s%s", code, stdout, stderr)
	}
	sb := h.started(dir, "--task", "say hello", "--driver", "fake")
	if sb.Isolation != "none" || len(sb.Warnings) == 0 || sb.Driver != "fake" || sb.Spec == nil || sb.Spec.Agent.Task != "say hello" {
		t.Fatalf("run --json: %+v", sb)
	}
	h.eventually("the agent to answer the task", func() bool {
		g := h.get(sb.ID)
		return g.State == store.StateIdle && g.LastSeq >= 6
	})

	stdout, stderr, code = h.cli("ls")
	if code != cli.ExitOK || !strings.Contains(stdout, sb.ID) || !strings.Contains(stdout, "idle (agent says)") || !strings.Contains(stderr, "NO isolation") {
		t.Errorf("ls: exit %d\n%s%s", code, stdout, stderr)
	}
	stdout, _, code = h.cli("ls", "--json")
	if list := decode[api.SandboxList](t, stdout); code != cli.ExitOK || len(list.Sandboxes) != 2 || list.Sandboxes[1].ID != sb.ID ||
		list.Sandboxes[1].StateSource != store.SourceAgent || list.Sandboxes[1].NetworkMode != "sealed" {
		t.Errorf("ls --json: exit %d\n%s", code, stdout)
	}
	stdout, _, code = h.cli("sandbox", "show", sb.ID, "--json")
	if got := decode[api.Sandbox](t, stdout); code != cli.ExitOK || got.ID != sb.ID || got.Supervisor != "running" || got.GuestInput == nil {
		t.Errorf("show --json: exit %d\n%s", code, stdout)
	}
	if stdout, _, code = h.cli("sandbox", "show", sb.ID); code != cli.ExitOK || !strings.Contains(stdout, "isolation: none") {
		t.Errorf("show: exit %d\n%s", code, stdout)
	}
	if _, _, code = h.cli("sandbox", "show", missing); code != cli.ExitFailure {
		t.Errorf("show of a sandbox that does not exist exited %d, want 1", code)
	}

	// events --json prints the log as it is, one event per line. Flags may
	// follow the identifier, as SPEC 12 writes them.
	stdout, _, code = h.cli("sandbox", "events", sb.ID, "--json")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if code != cli.ExitOK || len(lines) < 6 {
		t.Fatalf("events --json: exit %d\n%s", code, stdout)
	}
	var sawTask bool
	for i, line := range lines {
		ev := decode[event.Event](t, line)
		if ev.Seq != uint64(i+1) || ev.Sandbox != sb.ID {
			t.Fatalf("events --json line %d: %s", i+1, line)
		}
		if g, _ := ev.Data[event.GuestKey].(map[string]any); g != nil && g["text"] == "fake agent received: say hello" {
			sawTask = true
		}
	}
	if !sawTask {
		t.Errorf("the task did not reach the agent:\n%s", stdout)
	}
	stdout, _, code = h.cli("sandbox", "events", sb.ID, "--after", "5", "--json")
	if first := decode[event.Event](t, strings.SplitN(stdout, "\n", 2)[0]); code != cli.ExitOK || first.Seq != 6 {
		t.Errorf("events --after 5 starts at %d", first.Seq)
	}
	// The human form labels what the agent said and prints it quoted.
	stdout, _, _ = h.cli("sandbox", "events", sb.ID)
	if !strings.Contains(stdout, `guest.text="fake agent received: say hello"`) || !strings.Contains(stdout, "source=host state=starting") {
		t.Errorf("events:\n%s", stdout)
	}

	// 4: removing needs the user's word. 1: a running sandbox is not removed.
	stdout, _, code = h.cli("sandbox", "rm", sb.ID, "--json")
	if code != cli.ExitWaiting || !strings.Contains(stdout, "change sets") {
		t.Errorf("rm without --yes: exit %d\n%s", code, stdout)
	}
	stdout, _, code = h.cli("sandbox", "rm", sb.ID, "--yes", "--json")
	if body := decode[api.ErrorBody](t, stdout); code != cli.ExitFailure || body.Error.Code != api.CodeSandboxRunning {
		t.Errorf("rm of a running sandbox: exit %d\n%s", code, stdout)
	}
	stdout, _, code = h.cli("sandbox", "stop", sb.ID, "--json")
	if got := decode[api.Sandbox](t, stdout); code != cli.ExitOK || got.State != store.StateStopped || got.Machine != store.MachineOff {
		t.Errorf("stop --json: exit %d\n%s", code, stdout)
	}
	stdout, _, code = h.cli("sandbox", "rm", sb.ID, "--yes", "--json")
	if got := decode[api.Removed](t, stdout); code != cli.ExitOK || !got.Removed {
		t.Errorf("rm --yes: exit %d\n%s", code, stdout)
	}
	if _, err := os.Stat(h.layout.Sandbox(sb.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the removed sandbox's directory is still there")
	}
	if h.count() != 1 {
		t.Errorf("%d sandboxes after rm, want 1", h.count())
	}
}

// Text from a sandbox file or a guest must not reach the terminal raw.
func TestHostileTextIsPrintedAsText(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")

	// An escape sequence in a name is refused outright.
	stdout, _, code := h.cli("run", "--json", h.project("name = \"x\\u001b[2Jy\"\n"))
	if code != cli.ExitFailure || !strings.Contains(stdout, api.CodeInvalidSandboxFile) {
		t.Errorf("a name with an escape sequence: exit %d\n%s", code, stdout)
	}
	// The garbage guest sends escape sequences and broken bytes in a
	// message. The human form of events shows them escaped.
	sb := h.start(h.project(behave(fake.Garbage)))
	h.eventually("a message with broken bytes", func() bool {
		out, _, _ := h.cli("sandbox", "events", sb.ID)
		return strings.Contains(out, "broken bytes")
	})
	out, _, _ := h.cli("sandbox", "events", sb.ID)
	if strings.ContainsAny(out, "\x1b\x00") {
		t.Errorf("a control character from the guest reached the terminal:\n%q", out)
	}
	if !strings.Contains(out, `\x1b[2J`) {
		t.Errorf("the escape sequence is not shown escaped:\n%s", out)
	}
}

// SPEC 13: HTTP and JSON under /v1 on the Unix socket; errors are
// {"error": {"code", "message"}} with a matching status.
func TestAPIRoutes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))

	httpc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", h.layout.Socket())
		},
	}}
	call := func(method, path, body string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(method, "http://groundstop"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := httpc.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	wantError := func(method, path, body string, status int, code string) {
		t.Helper()
		got, text, header := call(method, path, body)
		var eb api.ErrorBody
		if err := json.Unmarshal([]byte(text), &eb); err != nil || eb.Error == nil {
			t.Errorf("%s %s: answer is not an error body: %d %s", method, path, got, text)
			return
		}
		if got != status || eb.Error.Code != code || eb.Error.Message == "" || header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s: %d %s, want %d %s", method, path, got, text, status, code)
		}
	}

	for _, path := range []string{"/version", "/v1/version"} {
		status, text, _ := call("GET", path, "")
		var v api.Version
		if json.Unmarshal([]byte(text), &v); status != 200 || v.API != "v1" || v.SandboxFile != 1 || v.Daemon == "" || v.Driver != "fake" || v.Isolation != "none" {
			t.Errorf("GET %s: %d %s", path, status, text)
		}
	}
	if status, text, _ := call("GET", "/v1/sandboxes/"+sb.ID, ""); status != 200 || !strings.Contains(text, sb.ID) {
		t.Errorf("GET sandbox: %d %s", status, text)
	}

	wantError("POST", "/version", "", 405, api.CodeMethodNotAllowed)
	wantError("PUT", "/v1/sandboxes", "", 405, api.CodeMethodNotAllowed)
	wantError("GET", "/", "", 404, api.CodeNotFound)
	wantError("GET", "/v2/sandboxes", "", 404, api.CodeNotFound)
	wantError("GET", "/v1/nothing", "", 404, api.CodeNotFound)
	wantError("GET", "/v1/sandboxes/000000000000", "", 404, api.CodeNotFound)
	wantError("GET", "/v1/sandboxes/000000000000/events", "", 404, api.CodeNotFound)
	wantError("POST", "/v1/sandboxes/000000000000/stop", "", 404, api.CodeNotFound)
	wantError("DELETE", "/v1/sandboxes/000000000000", "", 404, api.CodeNotFound)
	wantError("GET", "/v1/sandboxes/"+sb.ID+"/events?after=minus-one", "", 400, api.CodeBadRequest)
	wantError("POST", "/v1/sandboxes", "{not json", 400, api.CodeBadRequest)
	wantError("POST", "/v1/sandboxes", `{"path": "/tmp", "surprise": true}`, 400, api.CodeBadRequest)
	wantError("POST", "/v1/sandboxes", `{}`, 400, api.CodeInvalidSandboxFile)
	wantError("POST", "/v1/sandboxes", `{"path": "relative/path"}`, 400, api.CodeInvalidSandboxFile)
	wantError("DELETE", "/v1/sandboxes/"+sb.ID, "", 409, api.CodeSandboxRunning)

	// An identifier is used in a path on disk only if it has exactly the
	// shape of one. Nothing else reaches the file system.
	for _, id := range []string{"..", "%2e%2e", "..%2f..%2fetc", "A6E776F0C1D2", sb.ID + "x", ".new-" + sb.ID} {
		wantError("GET", "/v1/sandboxes/"+id, "", 404, api.CodeNotFound)
		wantError("DELETE", "/v1/sandboxes/"+id, "", 404, api.CodeNotFound)
	}

	// A route of SPEC 13 that is not built yet says so, as distinct from a
	// route that does not exist.
	wantError("GET", "/v1/images", "", 501, api.CodeNotImplemented)

	// The same structure as the sandbox file is accepted as JSON, and goes
	// through the same acceptance: there is no file to remember it for, so
	// the hash is needed every time.
	base := t.TempDir()
	reqBody := func(accept string) string {
		b, _ := json.Marshal(api.CreateRequest{
			Spec: json.RawMessage(`{"spec": 1, "name": "from-json", "network": {"mode": "open"}}`), BaseDir: base, Accept: accept,
		})
		return string(b)
	}
	status, text, _ := call("POST", "/v1/sandboxes", reqBody(""))
	var refused api.ErrorBody
	json.Unmarshal([]byte(text), &refused)
	if status != 409 || refused.Error == nil || refused.Error.Code != api.CodeAcceptanceRequired || refused.Error.Acceptance.File != "" {
		t.Fatalf("JSON spec without acceptance: %d %s", status, text)
	}
	status, text, _ = call("POST", "/v1/sandboxes", reqBody(refused.Error.Acceptance.Hash))
	var created api.Sandbox
	json.Unmarshal([]byte(text), &created)
	if status != 201 || created.Name != "from-json" || created.NetworkMode != "open" {
		t.Fatalf("JSON spec with acceptance: %d %s", status, text)
	}
	if status, _, _ = call("POST", "/v1/sandboxes", reqBody("")); status != 409 {
		t.Fatalf("a JSON spec was remembered as accepted: %d", status)
	}

	// The event stream is server-sent events.
	status, text, header := call("GET", "/v1/sandboxes/"+sb.ID+"/events?after=0&follow=false", "")
	if status != 200 || header.Get("Content-Type") != "text/event-stream" || !strings.HasPrefix(text, "id: 1\nevent: sandbox.state\ndata: {") {
		t.Errorf("event stream: %d %q\n%s", status, header.Get("Content-Type"), text)
	}
}
