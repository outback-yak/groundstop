package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/store"
)

// namedEvents returns the sandbox.named events of a sandbox's log as
// name and source.
func namedEvents(h *harness, id string) [][2]string {
	h.t.Helper()
	var out [][2]string
	for _, ev := range h.log(id) {
		if ev.Type == event.TypeSandboxNamed {
			name, _ := ev.Data["name"].(string)
			source, _ := ev.Data["source"].(string)
			out = append(out, [2]string{name, source})
		}
	}
	return out
}

// SPEC 8.1, without a model: a sandbox file's name is kept; a sandbox
// without one is named after the first words of its task, or of the first
// message when it had no task, and else after its folder.
func TestSandboxDefaultNames(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	ctx := context.Background()

	named := h.started(h.project("name = \"from-file\"\n"), "--task", "Fix the flaky login test")
	if named.Name != "from-file" || named.NameSource != store.NameFromFile {
		t.Errorf("a sandbox file's name: %q from %q", named.Name, named.NameSource)
	}

	tasked := h.started(h.project(""), "--task", "Fix the flaky login test, please!")
	if tasked.Name != "fix-the-flaky-login-test-please" || tasked.NameSource != store.NameFromDefault {
		t.Errorf("named after the task: %q from %q", tasked.Name, tasked.NameSource)
	}
	// The task was the first message: a later one renames nothing.
	if _, err := h.cl.Send(ctx, tasked.ID, "Also check the signup test"); err != nil {
		t.Fatal(err)
	}
	if sb := h.get(tasked.ID); sb.Name != "fix-the-flaky-login-test-please" {
		t.Errorf("a message renamed a sandbox that had a task: %q", sb.Name)
	}

	dir := h.project("")
	bare := h.started(dir)
	if bare.Name != filepath.Base(dir) || bare.NameSource != store.NameFromDefault {
		t.Errorf("without a task, the folder's name: %q from %q, want %q", bare.Name, bare.NameSource, filepath.Base(dir))
	}
	sb, err := h.cl.Send(ctx, bare.ID, "Add dark mode to the settings page")
	if err != nil {
		t.Fatal(err)
	}
	if sb.Name != "add-dark-mode-to-the-settings" || sb.NameSource != store.NameFromDefault {
		t.Errorf("named after the first message: %q from %q", sb.Name, sb.NameSource)
	}
	if _, err := h.cl.Send(ctx, bare.ID, "And a light mode"); err != nil {
		t.Fatal(err)
	}
	if sb := h.get(bare.ID); sb.Name != "add-dark-mode-to-the-settings" {
		t.Errorf("a second message renamed the sandbox: %q", sb.Name)
	}
	if got := namedEvents(h, bare.ID); len(got) != 1 || got[0] != [2]string{"add-dark-mode-to-the-settings", store.NameFromDefault} {
		t.Errorf("sandbox.named events: %v", got)
	}
	requireNoGaps(t, h.log(bare.ID))

	// The words of a name made of a task can name the sandbox in commands.
	if _, stderr, code := h.cli("sandbox", "show", "fix-the-flaky-login-test-please"); code != cli.ExitOK {
		t.Errorf("show by a default name: exit %d, %s", code, stderr)
	}
}

// SPEC 8.1: the user can rename a sandbox, running or stopped, and the name
// stays; a name is checked as a sandbox file's name is.
func TestSandboxRename(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	ctx := context.Background()
	sb := h.started(h.project("name = \"from-file\"\n"))

	stdout, stderr, code := h.cli("sandbox", "rename", "from-file", "Login bug")
	if code != cli.ExitOK || !strings.Contains(stdout, "Login bug") || !strings.Contains(stdout, sb.ID) {
		t.Fatalf("rename by name: exit %d, %s%s", code, stdout, stderr)
	}
	if got := h.get(sb.ID); got.Name != "Login bug" || got.NameSource != store.NameFromUser {
		t.Errorf("after a rename: %q from %q", got.Name, got.NameSource)
	}
	// The same name again changes nothing and records nothing.
	if _, err := h.cl.Rename(ctx, sb.ID, "Login bug"); err != nil {
		t.Fatal(err)
	}
	if got := namedEvents(h, sb.ID); len(got) != 1 || got[0] != [2]string{"Login bug", store.NameFromUser} {
		t.Errorf("sandbox.named events while running: %v", got)
	}

	// A stopped sandbox is renamed too; the daemon writes the event.
	if _, stderr, code := h.cli("sandbox", "stop", sb.ID); code != cli.ExitOK {
		t.Fatalf("stop: exit %d, %s", code, stderr)
	}
	stdout, stderr, code = h.cli("sandbox", "rename", sb.ID, "login-bug", "--json")
	if code != cli.ExitOK {
		t.Fatalf("rename a stopped sandbox: exit %d, %s%s", code, stdout, stderr)
	}
	if got := decode[api.Sandbox](t, stdout); got.Name != "login-bug" || got.Machine != store.MachineOff {
		t.Errorf("rename a stopped sandbox: %q, machine %s", got.Name, got.Machine)
	}
	evs := h.log(sb.ID)
	requireNoGaps(t, evs)
	if got := h.get(sb.ID); got.LastSeq != evs[len(evs)-1].Seq {
		t.Errorf("last_seq %d after the daemon wrote event %d", got.LastSeq, evs[len(evs)-1].Seq)
	}

	// It keeps its name when it starts again, and a message renames nothing.
	if _, stderr, code := h.cli("sandbox", "start", "login-bug"); code != cli.ExitOK {
		t.Fatalf("start by the new name: exit %d, %s", code, stderr)
	}
	if _, err := h.cl.Send(ctx, sb.ID, "Write the fix now"); err != nil {
		t.Fatal(err)
	}
	if got := h.get(sb.ID); got.Name != "login-bug" || got.NameSource != store.NameFromUser {
		t.Errorf("after a start and a message: %q from %q", got.Name, got.NameSource)
	}
	if got := namedEvents(h, sb.ID); len(got) != 2 {
		t.Errorf("sandbox.named events: %v", got)
	}
	requireNoGaps(t, h.log(sb.ID))

	// Names a sandbox file could not carry are refused, and nothing changes.
	for _, bad := range []string{"   ", "bad\x1b[2Jname", "zero​width", strings.Repeat("n", 129)} {
		stdout, _, code := h.cli("sandbox", "rename", sb.ID, bad, "--json")
		if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeInvalidName {
			t.Errorf("rename to %q: exit %d, %s", bad, code, stdout)
		}
	}
	if got := h.get(sb.ID); got.Name != "login-bug" {
		t.Errorf("a refused rename changed the name to %q", got.Name)
	}
}

// fakeModel is a model server for naming: it answers /health, says whether
// it has slots, and answers every chat call with the same title.
type fakeModel struct {
	mu     sync.Mutex
	answer string
	props  string // /props, or "" for a server without slots
	slots  string
	calls  []map[string]any
}

func (m *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case r.URL.Path == "/health":
		io.WriteString(w, `{"status":"ok"}`)
	case r.URL.Path == "/props" && m.props != "":
		io.WriteString(w, m.props)
	case r.URL.Path == "/slots" && m.slots != "":
		io.WriteString(w, m.slots)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		m.calls = append(m.calls, body)
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": m.answer}, "finish_reason": "stop"}}})
		w.Write(out)
	default:
		http.NotFound(w, r)
	}
}

func (m *fakeModel) set(answer, props, slots string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answer, m.props, m.slots = answer, props, slots
}

func (m *fakeModel) made() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]map[string]any(nil), m.calls...)
}

// SPEC 8.1, with a model: the sandbox's own model names it once, from the
// user's text only, without thinking and without displacing a cached
// conversation; the default name stays when the answer is no name, and
// [naming] mode turns the call off.
func TestSandboxModelNames(t *testing.T) {
	t.Parallel()
	model := &fakeModel{}
	srv := httptest.NewServer(model)
	defer srv.Close()
	h := newHarness(t)
	h.config("[providers.local]\nkind = \"openai-chat\"\nbase_url = \"" + srv.URL + "/v1\"\nmodel = \"qwen4-35b-a3b\"\n")
	h.startDaemon("--driver", "fake")
	ctx := context.Background()
	generated := func(id string) api.Sandbox {
		t.Helper()
		var sb api.Sandbox
		h.eventually("a generated name", func() bool { sb = h.get(id); return sb.NameSource == store.NameFromGenerated })
		return sb
	}

	// Started with a task: the first words at once, then the model's title
	// (which this fast a model may give before the start is answered).
	model.set("\"Title: Flaky login test fix.\"\nThe test fails because…", "", "")
	dir := h.project("")
	tasked := h.started(dir, "--task", "Fix the flaky login test")
	if tasked.Name != "fix-the-flaky-login-test" && tasked.NameSource != store.NameFromGenerated {
		t.Errorf("before the model answers: %q from %q", tasked.Name, tasked.NameSource)
	}
	if sb := generated(tasked.ID); sb.Name != "Flaky login test fix" {
		t.Errorf("generated name %q", sb.Name)
	}
	calls := model.made()
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	call := calls[0]
	msgs, _ := call["messages"].([]any)
	user, _ := msgs[len(msgs)-1].(map[string]any)
	kwargs, _ := call["chat_template_kwargs"].(map[string]any)
	if call["max_tokens"] != float64(32) || kwargs["enable_thinking"] != false || call["id_slot"] != nil || call["model"] != "qwen4-35b-a3b" ||
		user["content"] != "Project folder: "+filepath.Base(dir)+"\n\nTask:\nFix the flaky login test" {
		t.Errorf("the call: %v", call)
	}
	// name.json is written first and is what counts; the events follow it,
	// through the supervisor, so they may not be in the log yet.
	var sawCall bool
	var got [][2]string
	h.eventually("the naming events in the log", func() bool {
		sawCall = false
		for _, ev := range h.log(tasked.ID) {
			if ev.Type == event.TypeModelCall {
				sawCall = ev.Data["by"] == "host" && ev.Data["purpose"] == "naming" && ev.Data["provider"] == "local" && strings.Contains(ev.Data["sent"].(string), "flaky login")
			}
		}
		got = namedEvents(h, tasked.ID)
		return sawCall && len(got) >= 1
	})
	if len(got) != 1 || got[0] != [2]string{"Flaky login test fix", store.NameFromGenerated} {
		t.Errorf("model.call recorded %v; sandbox.named events %v", sawCall, got)
	}

	// The same title for another sandbox gets a number; a message renames neither.
	again := h.started(h.project(""), "--task", "Fix the flaky login test again")
	if sb := generated(again.ID); sb.Name != "Flaky login test fix 2" {
		t.Errorf("a second sandbox with the title: %q", sb.Name)
	}
	if _, err := h.cl.Send(ctx, again.ID, "And the signup test"); err != nil {
		t.Fatal(err)
	}

	// Started without a task: named after the first message.
	bare := h.started(h.project(""))
	model.set("Dark mode settings", "", "")
	if _, err := h.cl.Send(ctx, bare.ID, "Add dark mode to the settings page"); err != nil {
		t.Fatal(err)
	}
	if sb := generated(bare.ID); sb.Name != "Dark mode settings" {
		t.Errorf("named after the first message: %q", sb.Name)
	}
	if n := len(model.made()); n != 3 {
		t.Errorf("%d calls after three sandboxes and two later messages, want 3", n)
	}

	// An answer that is no name leaves the default, and says why.
	model.set("c0ffee", "", "")
	hexed := h.started(h.project(""), "--task", "Tidy the readme")
	h.eventually("the call recorded", func() bool {
		for _, ev := range h.log(hexed.ID) {
			if ev.Type == event.TypeModelCall && ev.Data["error"] == "the answer is not a name" {
				return true
			}
		}
		return false
	})
	if sb := h.get(hexed.ID); sb.Name != "tidy-the-readme" || sb.NameSource != store.NameFromDefault {
		t.Errorf("after an unusable answer: %q from %q", sb.Name, sb.NameSource)
	}

	// On a server with slots, only while two hold nothing, and in the last of them.
	model.set("Slot test", `{"total_slots":3}`, `[{"id":0,"is_processing":false,"n_prompt_tokens":40000},{"id":1,"is_processing":false},{"id":2,"is_processing":true}]`)
	before := len(model.made())
	full := h.started(h.project(""), "--task", "Use the slots")
	time.Sleep(500 * time.Millisecond)
	if sb := h.get(full.ID); len(model.made()) != before || sb.NameSource != store.NameFromDefault {
		t.Errorf("a call was made with one free slot: %q from %q", sb.Name, sb.NameSource)
	}
	model.set("Slot test", `{"total_slots":3}`, `[{"id":0,"is_processing":false,"n_prompt_tokens":40000},{"id":1,"is_processing":false},{"id":2,"is_processing":false}]`)
	free := h.started(h.project(""), "--task", "Use the slots")
	if sb := generated(free.ID); sb.Name != "Slot test" {
		t.Errorf("with two free slots: %q", sb.Name)
	}
	if calls := model.made(); calls[len(calls)-1]["id_slot"] != float64(2) {
		t.Errorf("id_slot %v, want 2", calls[len(calls)-1]["id_slot"])
	}

	// The web app's setting: first words only, and no call.
	settings, err := h.cl.SetHostSettings(ctx, api.HostSettings{Naming: "task"})
	if err != nil || settings.Naming != "task" {
		t.Fatalf("set naming: %+v, %v", settings, err)
	}
	if data, _ := os.ReadFile(h.layout.ConfigFile()); !strings.HasSuffix(string(data), "\n\n[naming]\nmode = \"task\"\n") {
		t.Errorf("config.toml after the setting:\n%s", data)
	}
	if _, err := h.cl.SetHostSettings(ctx, api.HostSettings{Naming: "sometimes"}); !isCode(err, api.CodeInvalidConfig) {
		t.Errorf("an unknown mode: %v", err)
	}
	model.set("Never asked", "", "")
	before = len(model.made())
	off := h.started(h.project(""), "--task", "Write the changelog")
	time.Sleep(500 * time.Millisecond)
	if sb := h.get(off.ID); len(model.made()) != before || sb.Name != "write-the-changelog" {
		t.Errorf("with naming = task: %d calls, name %q", len(model.made())-before, sb.Name)
	}
	// Folder: the folder's name, even with a task.
	if _, err := h.cl.SetHostSettings(ctx, api.HostSettings{Naming: "folder"}); err != nil {
		t.Fatal(err)
	}
	dir = h.project("")
	if sb := h.started(dir, "--task", "Write the changelog"); sb.Name != filepath.Base(dir) {
		t.Errorf("with naming = folder: %q", sb.Name)
	}
	if got, err := h.cl.HostSettings(ctx); err != nil || got.Naming != "folder" {
		t.Errorf("read back: %+v, %v", got, err)
	}
}
