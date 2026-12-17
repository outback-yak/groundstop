package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/store"
)

// hostID is the shape of the host's identifiers for the agent's questions.
var hostID = regexp.MustCompile(`^[0-9a-f]{8}$`)

// events returns the events of one type in a sandbox's log.
func (h *harness) events(id, typ string) []event.Event {
	h.t.Helper()
	var out []event.Event
	for _, ev := range h.log(id) {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

// lastOf returns the last event of a type, waiting until there are n.
func (h *harness) lastOf(id, typ string, n int) event.Event {
	h.t.Helper()
	var evs []event.Event
	h.eventually(typ+" events", func() bool { evs = h.events(id, typ); return len(evs) >= n })
	return evs[len(evs)-1]
}

func guestOf(ev event.Event) map[string]any {
	g, _ := ev.Data[event.GuestKey].(map[string]any)
	return g
}

// The agent channel through the command line and the API, with the stand-in
// agent: settings, questions, usage, compaction, images and the live view.
func TestAgentChannel(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))
	id := sb.ID
	h.eventually("the agent to report", func() bool { return h.get(id).State == store.StateIdle })

	// Before its first turn the agent is told where it runs, by the host.
	told := h.lastOf(id, "agent.told", 1)
	if text, _ := told.Data["text"].(string); !strings.Contains(text, "network sealed") || guestOf(told) != nil {
		t.Errorf("agent.told: %v", told.Data)
	}
	stdout, _, code := h.cli("sandbox", "send", id, "settings?")
	if code != cli.ExitOK || !strings.Contains(stdout, "network sealed, approvals auto") {
		t.Errorf("the agent was not given the settings: exit %d\n%s", code, stdout)
	}
	// What the agent says about compacting by itself is kept as its claim.
	h.eventually("auto_compaction", func() bool { a := h.get(id).AutoCompaction; return a != nil && *a })

	// Thinking: shown, set, kept, and passed to the agent.
	stdout, _, code = h.cli("sandbox", "thinking", id, "high", "--json")
	if sb := decode[api.Sandbox](t, stdout); code != cli.ExitOK || sb.Thinking != "high" {
		t.Fatalf("thinking high: exit %d\n%s", code, stdout)
	}
	if ev := h.lastOf(id, "agent.settings", 1); ev.Data["thinking"] != "high" {
		t.Errorf("agent.settings: %v", ev.Data)
	}
	if stdout, _, _ := h.cli("sandbox", "thinking", id); !strings.Contains(stdout, "Thinking: high") {
		t.Errorf("thinking: %s", stdout)
	}
	if stdout, _, _ := h.cli("sandbox", "send", id, "level?"); !strings.Contains(stdout, "thinking high") {
		t.Errorf("the agent did not get the level: %s", stdout)
	}
	if _, _, code := h.cli("sandbox", "thinking", id, "galaxy-brain"); code != cli.ExitUsage {
		t.Errorf("a level that does not exist: exit %d", code)
	}

	// Usage, turns, thinking and tool results from the agent.
	got := h.get(id)
	if u := got.Usage; u == nil || u.Turns != 2 || u.InputTokens != 200 || u.OutputTokens != 40 || u.CachedTokens != 100 ||
		u.ContextTokens != 170 || u.ContextWindow != 8192 || u.ToolCalls != 2 || u.ThinkingMS != 10 || u.OutputPerSecond != 42.5 {
		t.Errorf("usage: %+v", got.Usage)
	}
	turn := h.lastOf(id, "agent.turn", 2)
	if g := guestOf(turn); g["input_tokens"] != 100.0 || g["context_window"] != 8192.0 || turn.Data["ms"] == nil {
		t.Errorf("agent.turn: %v", turn.Data)
	}
	if ev := h.lastOf(id, "agent.thinking", 2); guestOf(ev)["text"] != "considering the message" || ev.Data["ms"] != 5.0 {
		t.Errorf("agent.thinking: %v", ev.Data)
	}
	if ev := h.lastOf(id, "agent.tool.result", 2); ev.Data["ok"] != true || guestOf(ev)["name"] != "echo" || guestOf(ev)["output"] != "level?" {
		t.Errorf("agent.tool.result: %v", ev.Data)
	}

	// In auto mode a question is answered yes at once, and it is recorded
	// under an identifier of the host's.
	if stdout, _, _ := h.cli("sandbox", "send", id, "ask once"); !strings.Contains(stdout, "the user approved it") {
		t.Errorf("auto approval: %s", stdout)
	}
	asked := h.lastOf(id, event.TypeAgentApproval, 1)
	answered := h.lastOf(id, "approval.answered", 1)
	if q, _ := asked.Data["approval"].(string); !hostID.MatchString(q) || guestOf(asked)["id"] != "q/1" ||
		answered.Data["approval"] != q || answered.Data["approve"] != true || answered.Data["by"] != "auto" || guestOf(answered)["id"] != "q/1" {
		t.Errorf("auto approval: %v / %v", asked.Data, answered.Data)
	}

	// In ask mode it waits for the user; the agent is told about the switch.
	stdout, _, code = h.cli("sandbox", "approvals", id, "ask", "--json")
	if sb := decode[api.Sandbox](t, stdout); code != cli.ExitOK || sb.ApprovalMode != store.ApprovalAsk {
		t.Fatalf("approvals ask: exit %d\n%s", code, stdout)
	}
	if ev := h.lastOf(id, "agent.told", 2); !strings.Contains(ev.Data["text"].(string), "ask") {
		t.Errorf("the switch was not told: %v", ev.Data)
	}
	waitQuestion := func() store.Approval {
		t.Helper()
		var sb api.Sandbox
		h.eventually("a question to wait", func() bool { sb = h.get(id); return len(sb.Approvals) == 1 && sb.State == "waiting" })
		if q := sb.Approvals[0]; !hostID.MatchString(q.ID) || !strings.HasPrefix(q.Prompt, "may I ask") || sb.StateSource != store.SourceAgent {
			t.Fatalf("waiting question: %+v", sb)
		}
		return sb.Approvals[0]
	}
	if _, _, code := h.cli("sandbox", "send", id, "ask twice", "--no-wait"); code != cli.ExitOK {
		t.Fatal("send")
	}
	q := waitQuestion()
	if stdout, _, _ := h.cli("sandbox", "approvals", id); !strings.Contains(stdout, q.ID) || !strings.Contains(stdout, "may I ask twice?") {
		t.Errorf("approvals: %s", stdout)
	}
	if stdout, _, code := h.cli("sandbox", "deny", id); code != cli.ExitOK || !strings.Contains(stdout, "Denied") {
		t.Errorf("deny: exit %d, %s", code, stdout)
	}
	h.eventually("the denial to reach the agent", func() bool {
		evs := h.events(id, event.TypeAgentMessage)
		return guestOf(evs[len(evs)-1])["text"] == "the user denied it" && h.get(id).State == store.StateIdle
	})
	if ev := h.lastOf(id, "approval.answered", 2); ev.Data["approve"] != false || ev.Data["by"] != "user" || ev.Data["approval"] != q.ID {
		t.Errorf("denied: %v", ev.Data)
	}
	if _, _, code := h.cli("sandbox", "approve", id); code != cli.ExitFailure {
		t.Errorf("approve with nothing waiting: exit %d", code)
	}

	// No such question; abort answers no and ends the turn.
	h.cli("sandbox", "send", id, "ask thrice", "--no-wait")
	q = waitQuestion()
	if _, err := h.cl.Answer(context.Background(), id, "q/3", true); !isCode(err, api.CodeNotFound) {
		t.Errorf("a guest's identifier is not the host's: %v", err)
	}
	if _, _, code := h.cli("sandbox", "abort", id); code != cli.ExitOK {
		t.Errorf("abort: exit %d", code)
	}
	h.eventually("the turn to end", func() bool { return h.get(id).State == store.StateIdle })
	if ev := h.lastOf(id, "agent.turn", 4); ev.Data["aborted"] != true {
		t.Errorf("aborted turn: %v", ev.Data)
	}
	if ev := h.lastOf(id, "approval.answered", 3); ev.Data["approve"] != false || ev.Data["approval"] != q.ID {
		t.Errorf("abort's answer: %v", ev.Data)
	}

	// Switching to auto answers yes to what waits.
	h.cli("sandbox", "send", id, "ask four times", "--no-wait")
	q = waitQuestion()
	if _, _, code := h.cli("sandbox", "approvals", id, "auto"); code != cli.ExitOK {
		t.Fatal("approvals auto")
	}
	if ev := h.lastOf(id, "approval.answered", 4); ev.Data["approve"] != true || ev.Data["by"] != "auto" || ev.Data["approval"] != q.ID {
		t.Errorf("switch to auto: %v", ev.Data)
	}
	h.eventually("the turn to end", func() bool { return h.get(id).State == store.StateIdle && len(h.get(id).Approvals) == 0 })

	// Several questions at once: switching to auto answers every one of them,
	// and so does abort.
	answeredSoFar := len(h.events(id, "approval.answered"))
	h.cli("sandbox", "approvals", id, "ask")
	h.cli("sandbox", "send", id, "ask all of it", "--no-wait")
	h.eventually("three questions to wait", func() bool { return len(h.get(id).Approvals) == 3 })
	if _, _, code := h.cli("sandbox", "approvals", id, "auto"); code != cli.ExitOK {
		t.Fatal("approvals auto")
	}
	h.eventually("the turn to end", func() bool { return h.get(id).State == store.StateIdle })
	if sb, n := h.get(id), len(h.events(id, "approval.answered")); len(sb.Approvals) != 0 || n != answeredSoFar+3 {
		t.Errorf("switch to auto with three questions: %d wait, %d answered", len(sb.Approvals), n-answeredSoFar)
	}
	h.cli("sandbox", "approvals", id, "ask")
	h.cli("sandbox", "send", id, "ask all again", "--no-wait")
	h.eventually("three questions to wait", func() bool { return len(h.get(id).Approvals) == 3 })
	if _, _, code := h.cli("sandbox", "abort", id); code != cli.ExitOK {
		t.Fatal("abort")
	}
	h.eventually("the turn to end", func() bool { return h.get(id).State == store.StateIdle })
	if sb, n := h.get(id), len(h.events(id, "approval.answered")); len(sb.Approvals) != 0 || n != answeredSoFar+6 {
		t.Errorf("abort with three questions: %d wait, %d answered", len(sb.Approvals), n-answeredSoFar-3)
	}
	h.cli("sandbox", "approvals", id, "auto")
	// These turns come faster than an agent's: the guest's budget of lines a
	// second (100, with as many saved up) fills again before the test goes on.
	time.Sleep(time.Second)

	// Compaction, by the user, and turned off.
	if _, _, code := h.cli("sandbox", "compact", id, "--keep", "the names"); code != cli.ExitOK {
		t.Fatal("compact")
	}
	ev := h.lastOf(id, "agent.compaction", 1)
	if ev.Data["reason"] != "user" || ev.Data["ok"] != true || guestOf(ev)["summary"] != "summary keeping: the names" || guestOf(ev)["tokens_after"] != 200.0 {
		t.Errorf("agent.compaction: %v", ev.Data)
	}
	h.cli("sandbox", "compact", id, "--keep", "fail")
	if ev := h.lastOf(id, "agent.compaction", 2); ev.Data["ok"] != false || guestOf(ev)["error"] != "nothing to compact yet" {
		t.Errorf("refused compaction: %v", ev.Data)
	}
	if u := h.get(id).Usage; u.Compactions != 1 || u.ContextTokens != 200 {
		t.Errorf("usage after compaction: %+v", u)
	}
	stdout, _, code = h.cli("sandbox", "compact", id, "--auto", "off", "--json")
	if sb := decode[api.Sandbox](t, stdout); code != cli.ExitOK || sb.AutoCompaction == nil || *sb.AutoCompaction {
		t.Errorf("auto off: exit %d\n%s", code, stdout)
	}
	if _, _, code := h.cli("sandbox", "compact", id, "--auto", "sometimes"); code != cli.ExitUsage {
		t.Errorf("--auto sometimes: exit %d", code)
	}

	// Images.
	dir := t.TempDir()
	png := filepath.Join(dir, "dot.png")
	os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n0000"), 0o600)
	stdout, _, code = h.cli("sandbox", "send", id, "look", "--image", png)
	if code != cli.ExitOK || !strings.Contains(stdout, "(+1 images, first image/png)") {
		t.Errorf("send --image: exit %d\n%s", code, stdout)
	}
	if ev := h.lastOf(id, event.TypeUserMessage, 1); ev.Data["images"] != 1.0 {
		t.Errorf("user.message: %v", ev.Data)
	}
	notImage := filepath.Join(dir, "notes.txt")
	os.WriteFile(notImage, []byte("just text"), 0o600)
	if _, _, code := h.cli("sandbox", "send", id, "look", "--image", notImage); code != cli.ExitUsage {
		t.Errorf("a text file as an image: exit %d", code)
	}
	data := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))
	many := make([]api.Image, 9)
	for i := range many {
		many[i] = api.Image{Mime: "image/png", Data: data}
	}
	if _, err := h.cl.SendMessage(context.Background(), id, api.ChannelMessageRequest{Text: "look", Images: many}); !isCode(err, api.CodeTooLarge) {
		t.Errorf("nine images: %v", err)
	}
	if _, err := h.cl.SendMessage(context.Background(), id, api.ChannelMessageRequest{Text: "look", Images: []api.Image{{Mime: "image/gif", Data: data}}}); !isCode(err, api.CodeBadRequest) {
		t.Errorf("a PNG that says it is a GIF: %v", err)
	}
	// The host's channel to the model is not the user's.
	stdout, _, code = h.cli("sandbox", "send", id, "/groundstop-environment {}", "--json")
	if body := decode[api.ErrorBody](t, stdout); code != cli.ExitFailure || body.Error.Code != api.CodeBadRequest {
		t.Errorf("reserved command: exit %d\n%s", code, stdout)
	}

	// The live view: a snapshot first, then the answer as it is written,
	// then a reset once it is in the log.
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var live []client.LiveEvent
	liveDone := make(chan error, 1)
	go func() {
		liveDone <- h.cl.Live(ctx, id, func(ev client.LiveEvent) error {
			mu.Lock()
			defer mu.Unlock()
			live = append(live, ev)
			return nil
		})
	}()
	h.eventually("the snapshot", func() bool { mu.Lock(); defer mu.Unlock(); return len(live) > 0 })
	h.cli("sandbox", "send", id, "slow and steady")
	h.eventually("the reset", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(live) > 0 && live[len(live)-1].Name == "activity" && strings.Contains(string(live[len(live)-1].Data), `""`)
	})
	cancel()
	<-liveDone
	var text strings.Builder
	var names []string
	for _, ev := range live {
		names = append(names, ev.Name)
		if ev.Name == "text" {
			var d api.LiveDelta
			json.Unmarshal(ev.Data, &d)
			text.WriteString(d.Delta)
		}
	}
	if names[0] != "snapshot" || text.String() != "fake agent received: slow and steady" || !strings.Contains(strings.Join(names, " "), "reset") {
		t.Errorf("live: %v %q", names, text.String())
	}
	// The usage grows live: during the turn the context is the last count
	// plus the agent's estimate, and at its end the count again.
	type liveUsage struct {
		Context   int64 `json:"context_tokens"`
		Output    int64 `json:"output_tokens"`
		Estimated bool  `json:"estimated"`
	}
	var usages []liveUsage
	for _, ev := range live {
		if ev.Name == "usage" {
			var u liveUsage
			json.Unmarshal(ev.Data, &u)
			usages = append(usages, u)
		}
	}
	// The report said 12 tokens out and 4 being written; the turn's end, 20.
	if n := len(usages); n < 2 || usages[n-2].Context != 150 || !usages[n-2].Estimated ||
		usages[n-1].Context != 170 || usages[n-1].Estimated || usages[n-1].Output-usages[n-2].Output != 20-12-4 {
		t.Errorf("live usage: %+v", usages)
	}
	// Nothing of it is in the log.
	for _, ev := range h.log(id) {
		if strings.HasPrefix(ev.Type, "text") || ev.Type == "delta" {
			t.Errorf("a live event in the log: %v", ev)
		}
	}

	// A stopped sandbox takes none of it.
	if _, _, code := h.cli("sandbox", "stop", id); code != cli.ExitOK {
		t.Fatal("stop")
	}
	for _, args := range [][]string{{"abort", id}, {"thinking", id, "low"}, {"compact", id}, {"approvals", id, "ask"}, {"approve", id, "abcd1234"}} {
		stdout, _, code := h.cli(append(append([]string{"sandbox"}, args...), "--json")...)
		if body := decode[api.ErrorBody](t, stdout); code != cli.ExitFailure || body.Error.Code != api.CodeSandboxStopped {
			t.Errorf("%v on a stopped sandbox: exit %d, %s", args, code, stdout)
		}
	}
	if err := h.cl.Live(context.Background(), id, func(client.LiveEvent) error { return nil }); !isCode(err, api.CodeSandboxStopped) {
		t.Errorf("live on a stopped sandbox: %v", err)
	}
	// The thinking level was kept for the next start.
	if sb := h.get(id); sb.Thinking != "high" || sb.ApprovalMode != store.ApprovalAuto {
		t.Errorf("kept settings: %s %s", sb.Thinking, sb.ApprovalMode)
	}
	requireNoGaps(t, h.log(id))
}

// A guest that floods the live view cannot grow the host's memory: a slow
// reader loses deltas and is sent a snapshot again, and the supervisor
// keeps answering.
func TestLiveViewSurvivesAFlood(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))
	id := sb.ID
	h.eventually("the agent to report", func() bool { return h.get(id).State == store.StateIdle })
	// Many live views at once, none of them reading.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < 20; i++ {
		go func() {
			_ = h.cl.Live(ctx, id, func(client.LiveEvent) error { <-ctx.Done(); return errors.New("done") })
		}()
	}
	for i := 0; i < 5; i++ {
		if _, _, code := h.cli("sandbox", "send", id, "slow flood of words"); code != cli.ExitOK {
			t.Fatalf("send %d: exit %d", i, code)
		}
	}
	start := time.Now()
	if sb := h.get(id); sb.State != store.StateIdle || time.Since(start) > 2*time.Second {
		t.Errorf("the supervisor is slow to answer: %v", sb.State)
	}
}

func isCode(err error, code string) bool {
	var e *api.Error
	return errors.As(err, &e) && e.Code == code
}
