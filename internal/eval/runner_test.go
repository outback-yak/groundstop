package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/piadapter"
	"github.com/outback-yak/groundstop/internal/store"
)

// fakeDaemon answers the routes the runner uses, on a Unix socket, the way
// the daemon does. Its "agent" behaves as told: it solves the task with the
// reference solution, never finishes, or the sandbox fails.
type fakeDaemon struct {
	t        *testing.T
	behavior string // "solve", "hang" or "fail"
	solution map[string][]byte

	mu      sync.Mutex
	changed chan struct{} // closed and replaced when events are added
	events  []event.Event
	created api.CreateRequest
	calls   []string
}

func newFakeDaemon(t *testing.T, behavior string, solution map[string][]byte) (*client.Client, *fakeDaemon) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ge")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDaemon{t: t, behavior: behavior, solution: solution, changed: make(chan struct{})}
	srv := &http.Server{Handler: d}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return client.New(socket), d
}

func (d *fakeDaemon) add(typ string, data map[string]any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.events = append(d.events, event.Event{V: 1, Seq: uint64(len(d.events) + 1), T: time.Now().UTC().Format(time.RFC3339Nano), Sandbox: "sb1", Type: typ, Data: data})
	close(d.changed)
	d.changed = make(chan struct{})
}

func (d *fakeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.calls = append(d.calls, r.Method+" "+r.URL.Path)
	d.mu.Unlock()
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	sandbox := api.Sandbox{ID: "sb1", State: "idle", Usage: &store.Usage{InputTokens: 50, OutputTokens: 20, CachedTokens: 150}, Network: &store.NetStatus{ModelCalls: 3}}
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/sandboxes":
		json.NewDecoder(r.Body).Decode(&d.created)
		go d.act()
		w.WriteHeader(http.StatusCreated)
		reply(sandbox)
	case "GET /v1/sandboxes/sb1/events":
		d.stream(w, r)
	case "POST /v1/sandboxes/sb1/abort":
		d.add(typeTurn, map[string]any{"ms": 10, "aborted": true, event.GuestKey: map[string]any{}})
		reply(sandbox)
	case "POST /v1/sandboxes/sb1/stop":
		sandbox.State = "stopped"
		reply(sandbox)
	case "GET /v1/sandboxes/sb1":
		reply(sandbox)
	case "GET /v1/sandboxes/sb1/changes":
		if d.behavior == "solve" {
			reply(api.ChangeSet{N: 1, Files: []api.ChangeFile{{Path: "pager.py", Status: "modified"}}})
		} else {
			reply(api.ChangeSet{})
		}
	case "POST /v1/sandboxes/sb1/changes/1/apply":
		if err := WriteFiles(d.created.BaseDir, d.solution); err != nil {
			d.t.Errorf("apply: %v", err)
		}
		reply(api.ApplyResult{Applied: []string{"pager.py"}, Held: []string{".pi/settings.json"}})
	case "DELETE /v1/sandboxes/sb1":
		reply(api.Removed{ID: "sb1", Removed: true})
	default:
		w.WriteHeader(http.StatusNotFound)
		reply(api.ErrorBody{Error: &api.Error{Code: api.CodeNotFound, Message: "no route " + r.URL.Path}})
	}
}

// act is the agent's side of a sandbox.
func (d *fakeDaemon) act() {
	time.Sleep(20 * time.Millisecond)
	if d.behavior == "fail" {
		d.add(event.TypeSandboxState, map[string]any{"state": "failed", "source": "host", "error": "the machine did not boot"})
		return
	}
	d.add(event.TypeSandboxState, map[string]any{"state": "idle", "source": "agent"})
	d.add(event.TypeUserMessage, map[string]any{"text": d.created.Task})
	if d.behavior == "hang" {
		d.add(event.TypeAgentTool, map[string]any{event.GuestKey: map[string]any{"name": "bash", "input": "{}"}})
		return
	}
	d.add(event.TypeAgentTool, map[string]any{event.GuestKey: map[string]any{"name": "edit", "input": "{}"}})
	d.add(typeToolResult, map[string]any{"ok": true, event.GuestKey: map[string]any{"name": "edit", "output": "done"}})
	d.add(event.TypeAgentMessage, map[string]any{event.GuestKey: map[string]any{"text": "Fixed both."}})
	d.add(event.TypeAgentMessage, map[string]any{event.GuestKey: map[string]any{"text": piadapter.KitNotePrefix + "You have run bash {} 6 times in your last 10 steps and got the same result each time.]"}})
	d.add(typeTurn, map[string]any{"ms": 30, event.GuestKey: map[string]any{}})
}

// stream sends the event log as server-sent events, and with follow=true
// waits for more until the client goes.
func (d *fakeDaemon) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	follow := r.URL.Query().Get("follow") == "true"
	sent := 0
	for {
		d.mu.Lock()
		pending, changed := d.events[sent:], d.changed
		d.mu.Unlock()
		for _, ev := range pending {
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, b)
			sent++
		}
		w.(http.Flusher).Flush()
		if !follow {
			return
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}

func pagination(t *testing.T) Task {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 on this computer")
	}
	tasks, err := Tasks()
	if err != nil {
		t.Fatal(err)
	}
	only, err := Select(tasks, []string{"py-pagination"})
	if err != nil {
		t.Fatal(err)
	}
	return only[0]
}

func runWith(t *testing.T, behavior string, timeout time.Duration, configs ...Config) ([]Record, *fakeDaemon, string) {
	t.Helper()
	task := pagination(t)
	cl, d := newFakeDaemon(t, behavior, task.Solution)
	out := t.TempDir()
	var log strings.Builder
	records, err := Run(context.Background(), []Task{task}, Options{
		Client: cl, Provider: "local", Configs: configs, Runs: 1, Parallel: 2,
		Timeout: timeout, Out: out, Checker: Checker{Unconfined: !Confinable()}, Log: &log,
	})
	if err != nil {
		t.Fatal(err)
	}
	return records, d, out
}

func TestRunSolvedTask(t *testing.T) {
	records, d, out := runWith(t, "solve", time.Minute, Configs[0])
	if len(records) != 1 {
		t.Fatalf("%d records", len(records))
	}
	rec := records[0]
	if !rec.Pass || rec.Reason != "PASS: passed" || rec.Error != "" || rec.TimedOut {
		t.Fatalf("the solved task: %+v", rec)
	}
	if rec.Sandbox != "sb1" || rec.ToolCalls != 1 || rec.ToolsByName["edit"] != 1 || rec.FinalText != "Fixed both." || rec.Applied != 1 || rec.Held != 1 {
		t.Errorf("what the run recorded: %+v", rec)
	}
	if rec.ModelCalls != 3 || rec.InputTokens != 50 || rec.CachedTokens != 150 || rec.Thinking != "medium" {
		t.Errorf("the sandbox's counts: %+v", rec)
	}
	if rec.Kit != (KitCounts{Notes: 1, LoopHints: 1}) {
		t.Errorf("the kit's note: %+v", rec.Kit)
	}

	// The sandbox was asked for as a sealed default with the task, and
	// removed after.
	c := d.created
	var spec map[string]any
	json.Unmarshal(c.Spec, &spec)
	if c.Task == nil || *c.Task != pagination(t).Prompt || c.Thinking != "medium" || c.ApprovalMode != "auto" || c.Path != "" {
		t.Errorf("create request: %+v", c)
	}
	if spec["model"].(map[string]any)["provider"] != "local" || spec["network"] != nil || spec["workspace"] != nil || spec["agent"] != nil {
		t.Errorf("spec: %v", spec)
	}
	if want := filepath.Join(out, "runs", "kit", "py-pagination", "1", "project"); c.BaseDir != want {
		t.Errorf("project folder %s, want %s", c.BaseDir, want)
	}
	calls := strings.Join(d.calls, "\n")
	for _, want := range []string{"POST /v1/sandboxes/sb1/stop", "POST /v1/sandboxes/sb1/changes/1/apply", "DELETE /v1/sandboxes/sb1"} {
		if !strings.Contains(calls, want) {
			t.Errorf("the runner never called %s:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "abort") {
		t.Error("a turn that ended by itself was aborted")
	}

	saved, err := ReadResults(out)
	if err != nil || len(saved) != 1 {
		t.Fatalf("results file: %v %v", saved, err)
	}
	if b, err := os.ReadFile(filepath.Join(out, "runs", "kit", "py-pagination", "1", "events.jsonl")); err != nil || strings.Count(string(b), "\n") != 7 {
		t.Errorf("the event log was not saved whole: %v\n%s", err, b)
	}
}

// no-kit turns the kit off through the sandbox file's agent.env.
func TestRunWithoutTheKit(t *testing.T) {
	records, d, _ := runWith(t, "solve", time.Minute, Configs[1])
	if rec := records[0]; rec.Config != "no-kit" || !rec.Pass || rec.Skipped != "" {
		t.Errorf("%+v", rec)
	}
	var spec struct {
		Agent struct {
			Env map[string]string `json:"env"`
		} `json:"agent"`
	}
	json.Unmarshal(d.created.Spec, &spec)
	if len(spec.Agent.Env) != 1 || spec.Agent.Env["GROUNDSTOP_KIT"] != "off" {
		t.Errorf("agent.env: %v", spec.Agent.Env)
	}
}

func TestRunAbortsATurnThatRunsTooLong(t *testing.T) {
	records, d, _ := runWith(t, "hang", 300*time.Millisecond, Configs[0])
	rec := records[0]
	if rec.Pass || !rec.TimedOut || !strings.HasPrefix(rec.Reason, "timed out after 300ms; check: FAIL") || rec.Error != "" {
		t.Errorf("%+v", rec)
	}
	if rec.Kit.Stops != 0 {
		t.Error("the runner's own abort was counted as the kit's stop")
	}
	if !strings.Contains(strings.Join(d.calls, "\n"), "POST /v1/sandboxes/sb1/abort") {
		t.Error("the turn was not aborted")
	}
}

func TestRunReportsAFailedSandbox(t *testing.T) {
	records, d, _ := runWith(t, "fail", time.Minute, Configs[0])
	rec := records[0]
	if rec.Pass || !strings.Contains(rec.Error, "the sandbox failed: the machine did not boot") || !strings.HasPrefix(rec.Reason, "harness: ") {
		t.Errorf("%+v", rec)
	}
	if !strings.Contains(strings.Join(d.calls, "\n"), "DELETE /v1/sandboxes/sb1") {
		t.Error("the failed sandbox was left behind")
	}
}
