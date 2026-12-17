//go:build vm

package eval

// These tests check kit.ts (internal/piext) in the real product: a scratch
// daemon with the gondolin driver, a real sandbox in a virtual machine, and
// the guest's pi talking to a scripted model on this computer that replies
// with exactly the malformed calls, loops and cut-off replies the kit must
// handle. They need the driver's parts installed and a computer that can
// run virtual machines:
//
//	CGO_ENABLED=0 go test -tags vm -run TestKit -v ./internal/eval/
//
// The tests read what the kit did from two places: the requests the model
// received, and the sandbox's event log, which carries the kit's notes as
// agent messages that start with piadapter.KitNotePrefix.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// kitModel is the model id the scripted model answers to.
const kitModel = "kit-test"

// kitProvider is the scratch daemon's provider for the scripted model. Every
// sandbox names it: the scratch daemon shares this computer's data directory,
// which the driver needs for its engine and images, so any built-in model
// whose weights are downloaded there is a local provider too, and without a
// name the daemon would not know which to use.
const kitProvider = "scripted"

// scriptedReply is one reply of the scripted model.
type scriptedReply struct {
	text, reasoning string
	calls           [][2]string // tool name, arguments as the model writes them
	finish          string
}

// scriptedModel is an OpenAI-style chat endpoint whose replies come from a
// script: reply i answers the i-th chat request.
type scriptedModel struct {
	mu       sync.Mutex
	script   func(i int) scriptedReply
	requests []map[string]any
}

func (m *scriptedModel) reset(script func(i int) scriptedReply) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script, m.requests = script, nil
}

func (m *scriptedModel) seen() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]map[string]any(nil), m.requests...)
}

func (m *scriptedModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"object": "list", "data": [{"id": %q, "object": "model"}]}`, kitModel)
		return
	}
	var body map[string]any
	if b, _ := io.ReadAll(r.Body); json.Unmarshal(b, &body) != nil {
		http.Error(w, "not JSON", http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	m.requests = append(m.requests, body)
	n := len(m.requests)
	reply := scriptedReply{text: "done"}
	if m.script != nil {
		reply = m.script(n - 1)
	}
	m.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	send := func(delta map[string]any, finish any) {
		b, _ := json.Marshal(map[string]any{"id": "x", "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	send(map[string]any{"role": "assistant"}, nil)
	if reply.reasoning != "" {
		send(map[string]any{"reasoning_content": reply.reasoning}, nil)
	}
	if reply.text != "" {
		send(map[string]any{"content": reply.text}, nil)
	}
	for i, c := range reply.calls {
		send(map[string]any{"tool_calls": []any{map[string]any{"index": i, "id": fmt.Sprintf("call_%d_%d", n, i), "type": "function", "function": map[string]any{"name": c[0], "arguments": c[1]}}}}, nil)
	}
	finish := reply.finish
	if finish == "" {
		finish = "stop"
		if len(reply.calls) > 0 {
			finish = "tool_calls"
		}
	}
	send(map[string]any{}, finish)
	fmt.Fprint(w, `data: {"id":"x","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110}}`+"\n\n")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// kitHarness is a scratch daemon with the gondolin driver whose sandboxes
// use the scripted model (kitProvider).
type kitHarness struct {
	cl    *client.Client
	model *scriptedModel
}

func newKitHarness(t *testing.T) *kitHarness {
	t.Helper()
	bin := buildGroundstop(t)
	model := &scriptedModel{}
	srv := httptest.NewServer(model)
	t.Cleanup(srv.Close)

	// Socket paths are short by law, so the state directory must be too.
	state, err := os.MkdirTemp("/tmp", "gk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	config := fmt.Sprintf("[providers.%s]\nkind = \"openai-chat\"\nbase_url = %q\nremote = false\nmodel = %q\n", kitProvider, srv.URL, kitModel)
	if err := os.WriteFile(filepath.Join(state, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	var daemonLog bytes.Buffer
	daemon := exec.Command(bin, "daemon", "--driver", "gondolin")
	daemon.Env = append(os.Environ(), "GROUNDSTOP_STATE_DIR="+state)
	daemon.Stdout, daemon.Stderr = &daemonLog, &daemonLog
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	cl := client.New(statedir.Layout{Root: state}.Socket())
	t.Cleanup(func() {
		// Sandboxes outlive their daemon, so they go first.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if list, err := cl.List(ctx); err == nil {
			for _, sb := range list {
				cl.Stop(ctx, sb.ID)
				cl.Remove(ctx, sb.ID)
			}
		}
		daemon.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() { daemon.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			daemon.Process.Kill()
			<-done
		}
		if t.Failed() {
			t.Logf("daemon log:\n%s", daemonLog.String())
		}
	})
	deadline := time.Now().Add(30 * time.Second)
	for {
		v, err := cl.Version(context.Background())
		if err == nil {
			if v.Driver != "gondolin" {
				t.Fatalf("the daemon runs the driver %q", v.Driver)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the daemon did not answer: %v\n%s", err, daemonLog.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &kitHarness{cl: cl, model: model}
}

// buildGroundstop builds the groundstop binary of this module.
func buildGroundstop(t *testing.T) string {
	t.Helper()
	gomod, err := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "env", "GOMOD").Output()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "groundstop")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", bin, "./cmd/groundstop")
	cmd.Dir = filepath.Dir(strings.TrimSpace(string(gomod)))
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build groundstop: %v\n%s", err, out)
	}
	return bin
}

// kitRun is what one scenario left behind.
type kitRun struct {
	requests []map[string]any
	events   []event.Event
	files    map[string]string // the workspace's changed files, as the agent left them
}

// run gives a new sandbox the prompt "do the task" with the scripted model
// answering, and waits for the agent's turn to end. kit, when not empty, is
// the sandbox's GROUNDSTOP_KIT.
func (h *kitHarness) run(t *testing.T, kit string, script func(i int) scriptedReply, files map[string]string) kitRun {
	t.Helper()
	ctx := context.Background()
	h.model.reset(script)
	project := t.TempDir()
	for name, text := range files {
		os.WriteFile(filepath.Join(project, name), []byte(text), 0o644)
	}
	file := map[string]any{"spec": 1, "name": "kit " + t.Name(), "model": map[string]any{"provider": kitProvider}}
	if kit != "" {
		file["agent"] = map[string]any{"env": map[string]any{"GROUNDSTOP_KIT": kit}}
	}
	spec, _ := json.Marshal(file)
	task := "do the task"
	sb, err := h.cl.Create(ctx, api.CreateRequest{Spec: spec, BaseDir: project, Task: &task, Thinking: "off", ApprovalMode: "auto"})
	if err != nil {
		t.Fatalf("create: %s", client.Describe(err))
	}
	defer func() {
		h.cl.Stop(ctx, sb.ID)
		h.cl.Remove(ctx, sb.ID)
	}()
	if w := waitTurn(ctx, h.cl, sb.ID, time.Now(), 3*time.Minute); w.err != nil || w.timedOut {
		t.Fatalf("the agent's turn: %v (timed out: %v)", w.err, w.timedOut)
	}
	out := kitRun{requests: h.model.seen(), files: map[string]string{}}
	if _, err := h.cl.Stop(ctx, sb.ID); err != nil {
		t.Fatalf("stop: %s", client.Describe(err))
	}
	if out.events, _, err = readEvents(ctx, h.cl, sb.ID); err != nil {
		t.Fatal(err)
	}
	changes, err := h.cl.Changes(ctx, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range changes.Files {
		if d, err := h.cl.Diff(ctx, sb.ID, changes.N, f.Path); err == nil && d.New != nil {
			out.files[f.Path] = *d.New
		}
	}
	return out
}

// lastTool is the text of the last tool result in a request.
func lastTool(body map[string]any) string {
	msgs, _ := body["messages"].([]any)
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m["role"] == "tool" {
			return contentText(m["content"])
		}
	}
	return ""
}

// userTexts are the texts of a request's user messages, the kit's notes
// among them.
func userTexts(body map[string]any) []string {
	var out []string
	msgs, _ := body["messages"].([]any)
	for _, raw := range msgs {
		if m, _ := raw.(map[string]any); m["role"] == "user" {
			out = append(out, contentText(m["content"]))
		}
	}
	return out
}

func contentText(c any) string {
	if s, ok := c.(string); ok {
		return s
	}
	var parts []string
	list, _ := c.([]any)
	for _, p := range list {
		if part, _ := p.(map[string]any); part != nil {
			if text, ok := part["text"].(string); ok {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "")
}

// firstWith is the index of the first request with a user message that
// matches re, or -1.
func firstWith(requests []map[string]any, re string) int {
	pattern := regexp.MustCompile(re)
	for i, body := range requests {
		for _, text := range userTexts(body) {
			if pattern.MatchString(text) {
				return i
			}
		}
	}
	return -1
}

// kitNotes are the kit's notes in the event log, without their prefix.
func kitNotes(events []event.Event) []string { return Tally(events).KitNotes }

// toolNames are the tools the event log says ran, in order.
func toolNames(events []event.Event) []string {
	var out []string
	for _, ev := range events {
		if ev.Type == event.TypeAgentTool {
			g, _ := ev.Data[event.GuestKey].(map[string]any)
			name, _ := g["name"].(string)
			out = append(out, name)
		}
	}
	return out
}

// abortedTurns counts the turns that ended aborted. The tests never abort a
// turn themselves, so these are the kit's stops.
func abortedTurns(events []event.Event) int {
	n := 0
	for _, ev := range events {
		if ev.Type == typeTurn && ev.Data["aborted"] == true {
			n++
		}
	}
	return n
}

func calls(name, args string) scriptedReply { return scriptedReply{calls: [][2]string{{name, args}}} }

func jsonArgs(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func script(replies ...scriptedReply) func(int) scriptedReply {
	return func(i int) scriptedReply {
		if i < len(replies) {
			return replies[i]
		}
		return scriptedReply{text: "done"}
	}
}

func TestKit(t *testing.T) {
	h := newKitHarness(t)

	t.Run("repair-names", func(t *testing.T) {
		edits, _ := json.Marshal([]any{map[string]any{"oldText": "beta", "newText": "gamma"}})
		run := h.run(t, "", script(
			calls("shell", jsonArgs(map[string]any{"cmd": "echo hi-from-shell"})),
			calls("functions.read_file", jsonArgs(map[string]any{"file_path": "a.txt", "offset": "None", "limit": "null"})),
			calls("edit_file", jsonArgs(map[string]any{"file_path": "a.txt", "old_string": "alpha", "new_string": "beta"})),
			calls("edit", jsonArgs(map[string]any{"path": "a.txt", "edits": string(edits)})),
			calls("bash", "```json\n{\"command\": \"echo fenced-ok\",}\n```"),
			calls("bash", jsonArgs(map[string]any{"name": "bash", "arguments": map[string]any{"command": "echo unwrapped-ok"}})),
			scriptedReply{text: "done"},
		), map[string]string{"a.txt": "alpha\n"})
		if len(run.requests) != 7 {
			t.Fatalf("%d requests, want 7", len(run.requests))
		}
		r := run.requests
		check := func(ok bool, what, detail string) {
			t.Helper()
			if !ok {
				t.Errorf("%s\n    %s", what, clip(detail, 400))
			}
		}
		check(strings.Contains(lastTool(r[1]), "hi-from-shell"), "shell + cmd ran as bash + command", lastTool(r[1]))
		check(strings.Contains(lastTool(r[1]), `the tool is "bash", not "shell"`), "the model is told the tool's real name", lastTool(r[1]))
		check(strings.Contains(lastTool(r[2]), "alpha") && !strings.Contains(lastTool(r[2]), "Validation failed"), "read_file with None placeholders read the file", lastTool(r[2]))
		check(!strings.Contains(lastTool(r[2]), "dropped the placeholder"), "dropped placeholders are not mentioned to the model", lastTool(r[2]))
		check(regexp.MustCompile(`(?i)Successfully|edit`).MatchString(lastTool(r[3])) && !regexp.MustCompile(`Validation failed|not found`).MatchString(lastTool(r[3])), "edit_file with old_string/new_string applied", lastTool(r[3]))
		check(!strings.Contains(lastTool(r[4]), "Validation failed"), "edits sent as a JSON string applied", lastTool(r[4]))
		check(strings.Contains(lastTool(r[5]), "fenced-ok"), "fenced arguments with a trailing comma ran", lastTool(r[5]))
		check(strings.Contains(lastTool(r[6]), "unwrapped-ok"), "a {name, arguments} wrapper was unwrapped", lastTool(r[6]))
		var first string
		for _, m := range r[1]["messages"].([]any) {
			if msg := m.(map[string]any); msg["role"] == "assistant" && msg["tool_calls"] != nil {
				first = jsonArgs(msg["tool_calls"].([]any)[0])
				break
			}
		}
		check(strings.Contains(first, `"name":"bash"`), "the transcript keeps the corrected call, so the model sees the right shape", first)
		check(run.files["a.txt"] == "gamma\n", "the file went alpha -> beta -> gamma", run.files["a.txt"])
		// The event log shows every repaired call under its real name.
		got := strings.Join(toolNames(run.events), ",")
		check(got == "bash,read,edit,edit,bash,bash", "the event log names the tools as repaired", got)
		check(Tally(run.events).Kit.Repairs >= 1, "a tool result carries the kit's note", got)
		// A repair is told in the tool result, never as a note of its own.
		check(len(kitNotes(run.events)) == 0, "a clean repaired run leaves no kit notes", strings.Join(kitNotes(run.events), " | "))
	})

	t.Run("repair-off", func(t *testing.T) {
		run := h.run(t, `{"repair":false}`, script(calls("shell", jsonArgs(map[string]any{"cmd": "echo hi"})), scriptedReply{text: "done"}), nil)
		if len(run.requests) != 2 || !strings.Contains(lastTool(run.requests[1]), "not found") {
			t.Errorf("with repair off, pi reports the unknown tool as before: %d requests, %q", len(run.requests), lastTool(run.requests[1%len(run.requests)]))
		}
		s := Tally(run.events)
		if s.Kit.Repairs != 0 || s.Kit.FormatErrors != 1 || strings.Join(toolNames(run.events), ",") != "shell" {
			t.Errorf("nothing repaired: %+v, tools %v", s.Kit, toolNames(run.events))
		}
	})

	t.Run("format-guard", func(t *testing.T) {
		run := h.run(t, "", func(int) scriptedReply { return calls("frobnicate", jsonArgs(map[string]any{"x": 1})) }, nil)
		nudge := firstWith(run.requests, `malformed and did not run`)
		if nudge != 3 {
			t.Errorf("after three malformed calls the next request carries the tool list: request %d", nudge)
		}
		if len(run.requests) > 3 && firstWith(run.requests[3:4], `bash\(command: string`) != 0 {
			t.Errorf("the list shows exact argument names: %q", userTexts(run.requests[3]))
		}
		if len(run.requests) != 5 {
			t.Errorf("the run stops after five malformed calls: %d requests", len(run.requests))
		}
		if n := abortedTurns(run.events); n != 1 {
			t.Errorf("the stop ends the turn aborted: %d aborted turns", n)
		}
		s := Tally(run.events)
		if s.Kit.FormatErrors != 5 || s.Kit.FormatNudges != 1 || s.Kit.Stops != 1 || s.Kit.Notes != 2 {
			t.Errorf("the runner's counts: %+v; notes %q", s.Kit, s.KitNotes)
		}
		if notes := strings.Join(s.KitNotes, " | "); !strings.Contains(notes, "Stopped the run: 5 tool calls in a row were malformed.") {
			t.Errorf("the stop is in the event log as a kit note: %q", notes)
		}
		if s.FinalText != "" {
			t.Errorf("a kit note was taken for the agent's answer: %q", s.FinalText)
		}
	})

	t.Run("loop-guard", func(t *testing.T) {
		run := h.run(t, "", func(i int) scriptedReply {
			if i < 40 {
				return calls("bash", jsonArgs(map[string]any{"command": "echo same-thing"}))
			}
			return scriptedReply{text: "giving up"}
		}, nil)
		if hint := firstWith(run.requests, `times in your last 10 steps`); hint != 6 {
			t.Errorf("the sixth identical call with the same result gets a hint: request %d", hint)
		}
		if replan := firstWith(run.requests, `write a short plan`); replan != 12 {
			t.Errorf("six more get the replan request: request %d", replan)
		}
		if len(run.requests) != 18 {
			t.Errorf("the third trip stops the run: %d requests", len(run.requests))
		}
		if n := abortedTurns(run.events); n != 1 {
			t.Errorf("the stop ends the turn aborted: %d aborted turns", n)
		}
		s := Tally(run.events)
		if s.Kit.LoopHints != 1 || s.Kit.Replans != 1 || s.Kit.Stops != 1 || s.Kit.Notes != 3 {
			t.Errorf("hint, replan and stop in the event log: %+v; notes %q", s.Kit, s.KitNotes)
		}
		if notes := strings.Join(s.KitNotes, " | "); !strings.Contains(notes, "kept repeating bash") {
			t.Errorf("the stop names the repeated tool: %q", notes)
		}
	})

	t.Run("loop-guard-changing-output", func(t *testing.T) {
		// Polling something whose output changes is not a loop.
		run := h.run(t, "", func(i int) scriptedReply {
			if i < 12 {
				return calls("bash", jsonArgs(map[string]any{"command": "cat /proc/sys/kernel/random/uuid"}))
			}
			return scriptedReply{text: "done"}
		}, nil)
		if hint := firstWith(run.requests, `times in your last 10 steps`); hint >= 0 {
			t.Errorf("the same command with different output tripped the guard at request %d", hint)
		}
		if len(run.requests) != 13 || abortedTurns(run.events) != 0 || len(kitNotes(run.events)) != 0 {
			t.Errorf("the run finishes on its own: %d requests, %d aborted turns, notes %q", len(run.requests), abortedTurns(run.events), kitNotes(run.events))
		}
		// /proc is Linux's: the command ran in the guest, not on this computer.
		if len(run.requests) > 1 && !regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-`).MatchString(lastTool(run.requests[1])) {
			t.Errorf("the command did not run in the guest: %q", lastTool(run.requests[1]))
		}
	})

	t.Run("length-guard", func(t *testing.T) {
		cut := scriptedReply{reasoning: strings.Repeat("thinking ", 50), finish: "length"}
		run := h.run(t, "", script(cut, cut, scriptedReply{text: "short answer"}), nil)
		if firstWith(run.requests, `hit the output limit`) != 1 {
			t.Errorf("a cut-off reply is answered with a request to be brief")
		}
		if len(run.requests) != 3 || abortedTurns(run.events) != 0 {
			t.Errorf("two nudges, then the model answers: %d requests, %d aborted turns", len(run.requests), abortedTurns(run.events))
		}
		if s := Tally(run.events); s.Kit.LengthNudges != 2 || s.Kit.Stops != 0 || s.FinalText != "short answer" {
			t.Errorf("two nudges in the event log, and the answer is the model's: %+v, %q, notes %q", s.Kit, s.FinalText, s.KitNotes)
		}
		stopped := h.run(t, "", func(int) scriptedReply { return cut }, nil)
		if len(stopped.requests) != 3 || abortedTurns(stopped.events) != 1 {
			t.Errorf("three cut-off replies in a row stop the run: %d requests, %d aborted turns", len(stopped.requests), abortedTurns(stopped.events))
		}
		s := Tally(stopped.events)
		if s.Kit.LengthNudges != 2 || s.Kit.Stops != 1 || !strings.Contains(strings.Join(s.KitNotes, " | "), "ran out of output room") {
			t.Errorf("two nudges and the stop in the event log: %+v; notes %q", s.Kit, s.KitNotes)
		}
	})

	t.Run("kit-off", func(t *testing.T) {
		run := h.run(t, "off", func(i int) scriptedReply {
			if i < 8 {
				return calls("bash", jsonArgs(map[string]any{"command": "echo same"}))
			}
			return scriptedReply{text: "done"}
		}, nil)
		if len(run.requests) != 9 || abortedTurns(run.events) != 0 || len(kitNotes(run.events)) != 0 {
			t.Errorf("with the kit off nothing intervenes: %d requests, %d aborted turns, notes %q", len(run.requests), abortedTurns(run.events), kitNotes(run.events))
		}
		if firstWith(run.requests, `times in your last 10 steps`) >= 0 {
			t.Error("the loop guard spoke with the kit off")
		}
	})
}
