package piadapter

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// fakePi stands in for pi: the test writes what pi would print and reads
// what pi would be sent.
type fakePi struct {
	outR *io.PipeReader
	outW *io.PipeWriter
	inR  *io.PipeReader
	inW  *io.PipeWriter
}

func newFakePi() *fakePi {
	f := &fakePi{}
	f.outR, f.outW = io.Pipe()
	f.inR, f.inW = io.Pipe()
	return f
}

func (f *fakePi) Write(p []byte) (int, error) { return f.inW.Write(p) }
func (f *fakePi) CloseStdin() error           { return f.inW.Close() }
func (f *fakePi) Stdout() io.Reader           { return f.outR }

// talk is a test's view of a Bridge over a fake pi.
type talk struct {
	t            *testing.T
	b            *Bridge
	pi           *fakePi
	toSupervisor *bufio.Reader
	toPi         *bufio.Reader
}

func newTalk(t *testing.T) *talk {
	pi := newFakePi()
	b := New(pi, Options{})
	t.Cleanup(func() { b.Close() })
	return &talk{t: t, b: b, pi: pi, toSupervisor: bufio.NewReader(b), toPi: bufio.NewReader(pi.inR)}
}

// line is the next line the bridge wrote for the supervisor.
func (k *talk) line() map[string]any {
	k.t.Helper()
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() { l, err := k.toSupervisor.ReadString('\n'); ch <- result{l, err} }()
	select {
	case r := <-ch:
		var m map[string]any
		if r.err != nil || json.Unmarshal([]byte(r.line), &m) != nil {
			k.t.Fatalf("from the bridge: %q, %v", r.line, r.err)
		}
		return m
	case <-time.After(5 * time.Second):
		k.t.Fatal("the bridge said nothing")
		return nil
	}
}

// passing says a line reports something under way rather than an event.
func passing(m map[string]any) bool {
	return m["type"] == "delta" || m["type"] == "activity" || m["type"] == "usage"
}

// next is the next line that is not a delta, an activity or a report of usage
// so far.
func (k *talk) next() map[string]any {
	k.t.Helper()
	for {
		m := k.line()
		if !passing(m) {
			return m
		}
	}
}

// sent is the next command pi was sent.
func (k *talk) sent() map[string]any {
	k.t.Helper()
	line, err := k.toPi.ReadString('\n')
	var m map[string]any
	if err != nil || json.Unmarshal([]byte(line), &m) != nil {
		k.t.Fatalf("to pi: %q, %v", line, err)
	}
	return m
}

// says makes pi print lines.
func (k *talk) says(lines ...string) {
	go func() { io.WriteString(k.pi.outW, strings.Join(lines, "\n")+"\n") }()
}

// host writes guest-protocol messages from the supervisor.
func (k *talk) host(msgs ...string) {
	go k.b.Write([]byte(strings.Join(msgs, "\n") + "\n"))
}

func TestBridge(t *testing.T) {
	factsWait = 10 * time.Millisecond
	k := newTalk(t)
	b, toPi := k.b, k.toPi
	next, sent, says := k.next, k.sent, k.says

	// pi says nothing until asked, so the sandbox is idle from the start.
	if m := next(); m["type"] != "state" || m["state"] != "idle" {
		t.Fatalf("first: %v", m)
	}
	// The bridge asks pi how it starts.
	if m := sent(); m["type"] != "get_state" {
		t.Fatalf("first command: %v", m)
	}

	// A message from the supervisor becomes a prompt for pi. Messages the
	// bridge does not know, and the start message, are not passed on.
	go b.Write([]byte(`{"type":"start","adapter":"pi"}` + "\n" + `{"type":"message","text":"build a voxel pagoda"}` + "\n"))
	if m := sent(); m["type"] != "prompt" || m["message"] != "build a voxel pagoda" || m["id"] == "" {
		t.Fatalf("prompt: %v", m)
	}

	says(`{"type":"response","id":"g1","success":true}`,
		`{"type":"agent_start"}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"I"}}`,
		`{"type":"tool_execution_start","toolName":"write","args":{"path":"pagoda.html","content":"<html>"}}`,
		`not json at all`,
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"ignored"}]}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"Done: pagoda.html"}]}}`,
		`{"type":"agent_settled"}`)
	if m := next(); m["state"] != "working" {
		t.Fatalf("after agent_start: %v", m)
	}
	if m := next(); m["type"] != "tool" || m["name"] != "write" || !strings.Contains(m["input"].(string), "pagoda.html") {
		t.Fatalf("tool: %v", m)
	}
	if m := next(); m["type"] != "message" || m["text"] != "Done: pagoda.html" {
		t.Fatalf("message: %v", m)
	}
	if m := next(); m["type"] != "turn" || m["tool_calls"] != 1.0 {
		t.Fatalf("after agent_settled: %v", m)
	}
	if m := next(); m["state"] != "idle" {
		t.Fatalf("after agent_settled: %v", m)
	}

	// An approval prompt is passed on; the supervisor answers it.
	says(`{"type":"extension_ui_request","id":"u7","method":"confirm","title":"Run command?","message":"rm -rf build"}`)
	if m := next(); m["type"] != "approval" || m["id"] != "u7" || m["prompt"] != "Run command? rm -rf build" {
		t.Fatalf("approval: %v", m)
	}
	go b.Write([]byte(`{"type":"answer","id":"u7","approve":true}` + "\n"))
	if m := sent(); m["type"] != "extension_ui_response" || m["id"] != "u7" || m["confirmed"] != true {
		t.Fatalf("answer: %v", m)
	}

	// A refused prompt and a failed model call are shown, not swallowed.
	says(`{"type":"response","id":"g2","success":false,"error":"agent is busy"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[],"errorMessage":"connection refused"}}`)
	if m := next(); !strings.Contains(m["text"].(string), "agent is busy") {
		t.Fatalf("refused prompt: %v", m)
	}
	if m := next(); !strings.Contains(m["text"].(string), "connection refused") {
		t.Fatalf("model error: %v", m)
	}

	// A line longer than the bound is skipped whole, and the next one is read.
	says(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"`+strings.Repeat("x", maxLine)+`"}]}}`,
		`{"type":"agent_start"}`)
	if m := next(); m["state"] != "working" {
		t.Fatalf("after an oversized line: %v", m)
	}

	// Stop asks pi to end its turn; closing ends pi.
	go b.Write([]byte(`{"type":"stop"}` + "\n"))
	if m := sent(); m["type"] != "abort" {
		t.Fatalf("stop: %v", m)
	}
	b.Close()
	if _, err := toPi.ReadString('\n'); err != io.EOF {
		t.Errorf("pi's input was not closed: %v", err)
	}
	if _, err := b.Write([]byte("{}\n")); err == nil {
		t.Error("a closed bridge took a message")
	}
}

// The agent channel: settings, questions, compaction, usage and what pi is
// writing, both ways.
func TestBridgeChannel(t *testing.T) {
	factsWait = 5 * time.Second // the note is waited for in this test
	k := newTalk(t)
	if m := k.next(); m["state"] != "idle" {
		t.Fatalf("first: %v", m)
	}
	if m := k.sent(); m["type"] != "get_state" || m["id"] != "g1" {
		t.Fatalf("get_state: %v", m)
	}
	k.says(`{"type":"response","id":"g1","command":"get_state","success":true,"data":{"autoCompactionEnabled":true,"model":{"contextWindow":131072}}}`)
	if m := k.next(); m["type"] != "auto_compaction" || m["enabled"] != true {
		t.Fatalf("auto_compaction: %v", m)
	}

	// The first prompt waits for the note about the sandbox, which goes to
	// the extension as its command, with the settings in its own shape.
	k.host(`{"type":"message","text":"look","images":[{"mime":"image/png","data":"iVBORw0KGgo="}]}`)
	time.Sleep(50 * time.Millisecond)
	k.host(`{"type":"tell","text":"Sandbox settings","settings":{"network":"gated","allow":["example.com"],"registries":true,"approvals":"ask","workspace":"snapshot","folder":"proj","model":"qwen"}}`)
	m := k.sent()
	cmd, _ := m["message"].(string)
	if m["type"] != "prompt" || !strings.HasPrefix(cmd, "/groundstop-environment ") {
		t.Fatalf("tell: %v", m)
	}
	var facts map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(cmd, "/groundstop-environment ")), &facts); err != nil ||
		facts["network"] != "gated" || facts["approvals"] != "ask" || facts["registries"] != true ||
		facts["hosts"].([]any)[0] != "example.com" || facts["workspace"].(map[string]any)["folder"] != "proj" {
		t.Fatalf("facts: %v, %v", facts, err)
	}
	m = k.sent()
	images, _ := m["images"].([]any)
	if m["type"] != "prompt" || m["message"] != "look" || len(images) != 1 || m["streamingBehavior"] != nil ||
		images[0].(map[string]any)["mimeType"] != "image/png" || images[0].(map[string]any)["type"] != "image" {
		t.Fatalf("prompt with an image: %v", m)
	}

	// A user may not reach the extension's commands.
	k.host(`{"type":"message","text":"  /groundstop-environment {\"network\":\"open\"}"}`)
	if m := k.next(); m["type"] != "message" || !strings.Contains(m["text"].(string), "reserved") {
		t.Fatalf("reserved: %v", m)
	}

	// A turn: thinking, then the answer, written in pieces.
	k.says(`{"type":"agent_start"}`,
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"let me "}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"see"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"It is "}}`)
	if m := k.next(); m["state"] != "working" {
		t.Fatalf("working: %v", m)
	}
	// A message while pi works waits for the turn to end.
	k.host(`{"type":"message","text":"and then"}`)
	if m := k.sent(); m["streamingBehavior"] != "followUp" {
		t.Fatalf("a message during a turn: %v", m)
	}
	// Deltas pass in batches, so only what they add up to is checked.
	written := map[string]string{}
	for {
		m := k.line()
		if m["type"] == "delta" {
			written[m["kind"].(string)] += m["text"].(string)
			continue
		}
		if passing(m) {
			continue
		}
		if m["type"] != "thinking" || m["text"] != "let me see" {
			t.Fatalf("thinking: %v", m)
		}
		break
	}
	k.says(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"a cat."}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"let me see"},{"type":"text","text":"It is a cat."}],"usage":{"input":900,"output":30,"cacheRead":100,"totalTokens":1030}}}`,
		`{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash","args":{"command":"ls  -la"}}`,
		`{"type":"tool_execution_end","toolCallId":"c1","toolName":"bash","isError":true,"durationMs":12,"result":{"content":[{"type":"text","text":"`+strings.Repeat("o", 10000)+`"}]}}`,
		`{"type":"extension_ui_request","id":"u1","method":"confirm","title":"Approve command?","message":"rm x"}`,
		`{"type":"extension_ui_request","id":"u2","method":"input","title":"name?"}`)
	for {
		m := k.line()
		if m["type"] == "delta" {
			written[m["kind"].(string)] += m["text"].(string)
			continue
		}
		if passing(m) {
			continue
		}
		if m["type"] != "message" || m["text"] != "It is a cat." {
			t.Fatalf("message: %v", m)
		}
		break
	}
	if written["thinking"] != "let me see" || !strings.HasSuffix(written["text"], "a cat.") {
		t.Errorf("deltas: %q", written)
	}
	if m := k.next(); m["type"] != "tool" || m["name"] != "bash" {
		t.Fatalf("tool: %v", m)
	}
	if m := k.next(); m["type"] != "tool_result" || m["ok"] != false || m["ms"] != 12.0 || m["truncated"] != true || len(m["output"].(string)) > 4096 {
		t.Fatalf("tool_result: %v", m)
	}
	if m := k.next(); m["type"] != "approval" || m["id"] != "u1" {
		t.Fatalf("approval: %v", m)
	}
	// Questions Groundstop does not ask are dismissed at once.
	if m := k.sent(); m["type"] != "extension_ui_response" || m["id"] != "u2" || m["cancelled"] != true {
		t.Fatalf("input dismissed: %v", m)
	}
	// An answer to a question pi does not wait on is not passed on; abort
	// withdraws the question that waits first.
	k.host(`{"type":"answer","id":"nope","approve":true}`, `{"type":"abort"}`)
	if m := k.sent(); m["type"] != "extension_ui_response" || m["id"] != "u1" || m["cancelled"] != true {
		t.Fatalf("withdrawn: %v", m)
	}
	if m := k.sent(); m["type"] != "abort" {
		t.Fatalf("abort: %v", m)
	}
	k.says(`{"type":"agent_settled","aborted":true}`)
	m = k.next()
	if m["type"] != "turn" || m["aborted"] != true || m["input_tokens"] != 900.0 || m["output_tokens"] != 30.0 ||
		m["cached_tokens"] != 100.0 || m["context_tokens"] != 1030.0 || m["context_window"] != 131072.0 || m["tool_calls"] != 1.0 {
		t.Fatalf("turn: %v", m)
	}
	if m := k.next(); m["state"] != "idle" {
		t.Fatalf("idle: %v", m)
	}

	// Settings.
	k.host(`{"type":"thinking","level":"high"}`, `{"type":"auto_compaction","enabled":false}`)
	if m := k.sent(); m["type"] != "set_thinking_level" || m["level"] != "high" {
		t.Fatalf("thinking: %v", m)
	}
	if m := k.sent(); m["type"] != "set_auto_compaction" || m["enabled"] != false {
		t.Fatalf("auto compaction: %v", m)
	}

	// A compaction that ends, and one that pi refuses before it starts.
	k.host(`{"type":"compact","keep":"the file names"}`)
	m = k.sent()
	if m["type"] != "compact" || m["customInstructions"] != "the file names" {
		t.Fatalf("compact: %v", m)
	}
	k.says(`{"type":"compaction_start","reason":"manual"}`,
		`{"type":"compaction_end","reason":"manual","result":{"summary":"we made a cat","tokensBefore":5000,"estimatedTokensAfter":800},"aborted":false}`,
		`{"type":"response","id":"`+m["id"].(string)+`","command":"compact","success":true}`)
	if m := k.next(); m["type"] != "compaction" || m["reason"] != "user" || m["ok"] != true || m["tokens_before"] != 5000.0 || m["tokens_after"] != 800.0 || m["summary"] != "we made a cat" {
		t.Fatalf("compaction: %v", m)
	}
	k.host(`{"type":"compact"}`)
	m = k.sent()
	if _, ok := m["customInstructions"]; ok {
		t.Fatalf("compact without keep: %v", m)
	}
	k.says(`{"type":"response","id":"` + m["id"].(string) + `","command":"compact","success":false,"error":"Nothing to compact"}`)
	if m := k.next(); m["type"] != "compaction" || m["ok"] != false || m["error"] != "Nothing to compact" {
		t.Fatalf("refused compaction: %v", m)
	}
	k.says(`{"type":"compaction_end","reason":"threshold","aborted":true}`)
	if m := k.next(); m["type"] != "compaction" || m["reason"] != "auto" || m["ok"] != false {
		t.Fatalf("auto compaction stopped: %v", m)
	}
}

func TestFit(t *testing.T) {
	// Text that JSON must escape six times over still fits a line.
	s, cut := fit(strings.Repeat("\x01", 16<<10), 16<<10)
	enc, _ := json.Marshal(s)
	if !cut || len(enc) > lineBudget {
		t.Fatalf("fit: cut %v, %d bytes as JSON", cut, len(enc))
	}
	if s, cut := fit("héllo", 2); cut != true || s != "h" {
		t.Fatalf("fit split a character: %q", s)
	}
}

// What the kit did is passed on as a note; pi's other entries are not.
func TestKitNotes(t *testing.T) {
	k := newTalk(t)
	if m := k.next(); m["type"] != "state" {
		t.Fatalf("first: %v", m)
	}
	if m := k.sent(); m["type"] != "get_state" {
		t.Fatalf("first command: %v", m)
	}
	k.says(
		`{"type":"entry_appended","entry":{"type":"message","content":"bookkeeping"}}`,
		`{"type":"entry_appended","entry":{"type":"custom_message","customType":"something-else","content":"not ours"}}`,
		`{"type":"entry_appended","entry":{"type":"custom_message","customType":"groundstop-kit","content":"[Groundstop] Repaired a tool call: shell is bash here.","display":true}}`,
	)
	if m := k.next(); m["type"] != "message" || m["text"] != "[Groundstop kit: Repaired a tool call: shell is bash here.]" {
		t.Fatalf("kit note: %v", m)
	}
}

// A turn says how fast the model read the prompt, thought and wrote, and a
// stretch of thinking how many tokens it was, as it is written and at its end.
func TestTurnSpeedsAndThinkingTokens(t *testing.T) {
	k := newTalk(t)
	if m := k.next(); m["type"] != "state" {
		t.Fatalf("first: %v", m)
	}
	if m := k.sent(); m["type"] != "get_state" {
		t.Fatalf("first command: %v", m)
	}
	// What the bridge writes is read as it comes, so that the bridge never
	// waits on the test and the times it measures are the ones below.
	lines := make(chan map[string]any, 100)
	go func() {
		for {
			l, err := k.toSupervisor.ReadString('\n')
			if err != nil {
				close(lines)
				return
			}
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil {
				lines <- m
			}
		}
	}()
	k.says(`{"type":"agent_start"}`, `{"type":"turn_start"}`)
	time.Sleep(100 * time.Millisecond) // the server reads the prompt
	k.says(`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"a"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"b"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"c"}}`)
	time.Sleep(300 * time.Millisecond) // it thinks
	k.says(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"done"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"usage":{"input":900,"output":40,"cacheRead":100,"totalTokens":1040,"reasoning":38}}}`,
		`{"type":"agent_settled"}`)

	var live, thinking, turn map[string]any
	timeout := time.After(5 * time.Second)
	for turn == nil {
		var m map[string]any
		select {
		case m = <-lines:
		case <-timeout:
			t.Fatal("no turn")
		}
		switch {
		case m["type"] == "delta" && m["kind"] == "thinking":
			live = m
		case m["type"] == "thinking":
			thinking = m
		case m["type"] == "turn":
			turn = m
		}
	}
	if live == nil || live["tokens"] != 3.0 {
		t.Errorf("live thinking: %v", live)
	}
	if thinking == nil || thinking["tokens"] != 3.0 || thinking["text"] != "abc" {
		t.Errorf("thinking: %v", thinking)
	}
	// The server's own count of thinking tokens wins over the adapter's.
	if turn["reasoning_tokens"] != 38.0 {
		t.Errorf("reasoning tokens: %v", turn)
	}
	// 900 tokens read in about 0.1 s; 40 written in about 0.3 s; 3 thought
	// in about 0.3 s.
	read, _ := turn["prompt_per_second"].(float64)
	written, _ := turn["output_per_second"].(float64)
	thought, _ := turn["reasoning_per_second"].(float64)
	if read < 900 || read > 9000*1.2 {
		t.Errorf("prompt speed %v, want about 9000: %v", read, turn)
	}
	if written < 40 || written > 40/0.3*1.2 {
		t.Errorf("output speed %v, want about 133: %v", written, turn)
	}
	if thought < 3 || thought > 3/0.3*1.2 {
		t.Errorf("thinking speed %v, want about 10: %v", thought, turn)
	}
}

func TestPerSecond(t *testing.T) {
	for _, c := range []struct {
		n    int64
		d    time.Duration
		want float64
	}{{100, time.Second, 100}, {1, 3 * time.Second, 0.3}, {0, time.Second, 0}, {5, 0, 0}, {1 << 40, time.Nanosecond, 0}} {
		if got := perSecond(c.n, c.d); got != c.want {
			t.Errorf("perSecond(%d, %v) = %v, want %v", c.n, c.d, got, c.want)
		}
	}
}

// While a turn runs the bridge says what it used so far: the model server's
// count after each model call, and between counts an estimate of what joined
// the context and of the reply being written.
func TestBridgeUsage(t *testing.T) {
	was := usageEvery
	usageEvery = 0
	t.Cleanup(func() { usageEvery = was })
	k := newTalk(t)
	if m := k.next(); m["state"] != "idle" {
		t.Fatalf("first: %v", m)
	}
	if m := k.sent(); m["type"] != "get_state" {
		t.Fatalf("first command: %v", m)
	}
	usage := func(what string, want map[string]float64) {
		t.Helper()
		for {
			m := k.line()
			if m["type"] != "usage" {
				continue
			}
			for key, v := range want {
				if m[key] != v {
					t.Fatalf("%s: %s is %v, want %v: %v", what, key, m[key], v, m)
				}
			}
			return
		}
	}
	k.says(`{"type":"response","id":"g1","command":"get_state","success":true,"data":{"model":{"contextWindow":1000}}}`,
		`{"type":"agent_start"}`,
		`{"type":"message_end","message":{"role":"user","content":"`+strings.Repeat("x", 398)+`"}}`)
	usage("the user's message", map[string]float64{"context_added": 100, "writing": 0, "context_tokens": 0, "context_window": 1000})
	k.says(`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"a"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"b"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","contentIndex":1,"delta":"{"}}`)
	usage("one token written", map[string]float64{"context_added": 101, "writing": 1})
	usage("two", map[string]float64{"writing": 2})
	usage("three", map[string]float64{"context_added": 103, "writing": 3})
	k.says(`{"type":"message_end","message":{"role":"assistant","content":[],"usage":{"input":600,"output":100,"totalTokens":700}}}`)
	usage("the count", map[string]float64{"context_tokens": 700, "context_added": 0, "writing": 0, "input_tokens": 600, "output_tokens": 100})
	k.says(`{"type":"tool_execution_start","toolName":"read","args":{"path":"a.png"}}`,
		`{"type":"message_end","message":{"role":"toolResult","content":[{"type":"image","data":"AAAA","mimeType":"image/png"},{"type":"text","text":"ünïcödé"}]}}`)
	usage("a tool's result", map[string]float64{"context_tokens": 700, "context_added": imageTokens + 2, "tool_calls": 1})
	// After a compaction the last count is out of date until the next one.
	k.says(`{"type":"compaction_end","reason":"threshold","result":{"summary":"s","tokensBefore":900,"estimatedTokensAfter":200}}`,
		`{"type":"message_end","message":{"role":"user","content":"abcd"}}`)
	usage("after the compaction", map[string]float64{"context_tokens": 0, "context_added": 1})
	k.says(`{"type":"agent_settled"}`)
	for {
		m := k.next()
		if m["type"] == "turn" {
			if m["context_tokens"] != 0.0 || m["input_tokens"] != 600.0 || m["tool_calls"] != 1.0 {
				t.Fatalf("turn: %v", m)
			}
			break
		}
	}
}
