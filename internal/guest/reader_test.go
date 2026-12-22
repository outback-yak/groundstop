package guest

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/event"
)

// recorder is a Sink that remembers what it was given.
type recorder struct {
	mu      sync.Mutex
	states  []string
	agent   []agentCall
	limits  map[string]uint64
	channel []any // what the channel methods were given, in order
}

func (r *recorder) add(v any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.channel = append(r.channel, v)
}

type deltaCall struct {
	kind, text string
	tokens     int64
}

type activityCall struct{ text string }

type autoCall struct{ enabled bool }

func (r *recorder) Thinking(t ThoughtBlock)               { r.add(t) }
func (r *recorder) ToolResult(t ToolResult)               { r.add(t) }
func (r *recorder) Turn(t Turn)                           { r.add(t) }
func (r *recorder) Usage(u Usage)                         { r.add(u) }
func (r *recorder) Compaction(c Compaction)               { r.add(c) }
func (r *recorder) AutoCompaction(enabled bool)           { r.add(autoCall{enabled}) }
func (r *recorder) Activity(text string)                  { r.add(activityCall{text}) }
func (r *recorder) Delta(kind, text string, tokens int64) { r.add(deltaCall{kind, text, tokens}) }

// noChannel gives a test sink the channel methods, doing nothing.
type noChannel struct{}

func (noChannel) Thinking(ThoughtBlock)       {}
func (noChannel) ToolResult(ToolResult)       {}
func (noChannel) Turn(Turn)                   {}
func (noChannel) Usage(Usage)                 {}
func (noChannel) Compaction(Compaction)       {}
func (noChannel) AutoCompaction(bool)         {}
func (noChannel) Activity(string)             {}
func (noChannel) Delta(string, string, int64) {}

type agentCall struct {
	typ       string
	truncated bool
	guest     map[string]any
}

func (r *recorder) State(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, s)
}

func (r *recorder) Agent(typ string, truncated bool, guest map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.agent = append(r.agent, agentCall{typ, truncated, guest})
}

func (r *recorder) Limit(bound string, count uint64, _ int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.limits == nil {
		r.limits = map[string]uint64{}
	}
	r.limits[bound] += count
}

func (r *recorder) limit(bound string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.limits[bound]
}

// fast are limits that never throttle, for tests about parsing.
func fast() Limits {
	l := DefaultLimits()
	l.EventsPerSecond, l.Burst = 1_000_000, 1_000_000
	l.BytesPerSecond = 1 << 30
	l.ReportMillis = 10
	return l
}

func run(t *testing.T, lim Limits, input string) (*recorder, Stats) {
	t.Helper()
	rec := &recorder{}
	r := NewReader(lim, rec)
	if err := r.Run(context.Background(), strings.NewReader(input)); err != nil {
		t.Fatalf("run: %v", err)
	}
	return rec, r.Stats()
}

func TestEventTypesMatchEventPackage(t *testing.T) {
	if eventAgentMessage != event.TypeAgentMessage || eventAgentTool != event.TypeAgentTool || eventAgentApproval != event.TypeAgentApproval {
		t.Fatal("the event types in package guest and package event differ")
	}
}

func TestValidMessages(t *testing.T) {
	rec, stats := run(t, fast(), strings.Join([]string{
		`{"type":"state","state":"working"}`,
		`{"type":"message","text":"hello"}`,
		`{"type":"tool","name":"bash","input":"ls"}`,
		`{"type":"tool","name":"noinput"}`,
		`{"type":"approval","id":"a1","prompt":"run it?"}`,
		`   `,
		`{"type":"state","state":"idle","extra":"ignored"}`,
	}, "\n")) // the last line has no newline, and still counts
	if got := strings.Join(rec.states, ","); got != "working,idle" {
		t.Fatalf("states: %s", got)
	}
	if len(rec.agent) != 4 {
		t.Fatalf("agent calls: %d, want 4", len(rec.agent))
	}
	if rec.agent[0].typ != "agent.message" || rec.agent[0].guest["text"] != "hello" {
		t.Fatalf("message: %+v", rec.agent[0])
	}
	if rec.agent[3].typ != "agent.approval" || rec.agent[3].guest["id"] != "a1" {
		t.Fatalf("approval: %+v", rec.agent[3])
	}
	if stats.Lines != 6 || stats.Accepted != 6 || stats.Dropped != 0 {
		t.Fatalf("stats: %+v", stats)
	}
	if len(rec.limits) != 0 {
		t.Fatalf("limits were reported for valid input: %v", rec.limits)
	}
}

func TestMalformedLinesAreDroppedAndRecorded(t *testing.T) {
	bad := []string{
		`this is not JSON`,
		`{"type": "message", "text": `,
		`[1, 2, 3]`,
		`null`,
		`"just a string"`,
		`42`,
		`{"type": 7}`,
		`{"no_type": true}`,
		`{"type": "message", "text": {"nested": true}}`,
		`{"type": "message", "text": 5}`,
		`{"type": "message"}`,
		`{"type": "state", "state": "stopped"}`,
		`{"type": "state", "state": "failed"}`,
		`{"type": "state", "state": ["idle"]}`,
		`{"type": "tool", "name": "x", "input": 3}`,
		`{"type": "approval", "id": 12, "prompt": "run it?"}`,
		`{"type": "approval", "id": "x"}`,
		strings.Repeat("[", 20000),
		strings.Repeat(`{"a":`, 12000),
		"\x00\xff\xfe\x1b[2J",
	}
	rec, stats := run(t, fast(), strings.Join(bad, "\n")+"\n"+`{"type":"message","text":"still alive"}`+"\n")
	if len(rec.states) != 0 {
		t.Fatalf("a malformed line set a state: %v", rec.states)
	}
	if len(rec.agent) != 1 || rec.agent[0].guest["text"] != "still alive" {
		t.Fatalf("the valid line after the garbage did not arrive: %+v", rec.agent)
	}
	if got := rec.limit(BoundSchema); got != uint64(len(bad)) {
		t.Fatalf("schema hits: %d, want %d", got, len(bad))
	}
	if stats.Dropped != uint64(len(bad)) || stats.Accepted != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestUnknownTypesAreIgnoredQuietly(t *testing.T) {
	rec, stats := run(t, fast(), `{"type":"from-the-future","x":1}`+"\n"+`{"type":"sandbox.state","state":"failed"}`+"\n")
	if len(rec.agent) != 0 || len(rec.states) != 0 || len(rec.limits) != 0 {
		t.Fatalf("an unknown type had an effect: %+v %v %v", rec.agent, rec.states, rec.limits)
	}
	if stats.Ignored != 2 {
		t.Fatalf("ignored: %d, want 2", stats.Ignored)
	}
}

func TestOversizedLineIsSkippedNotStored(t *testing.T) {
	lim := fast()
	lim.MaxLineBytes = 1024
	input := strings.Repeat("A", 5<<20) + "\n" +
		`{"type":"message","text":"after the long line"}` + "\n" +
		`{"type":"message","text":"` + strings.Repeat("B", 2000) + `"}` + "\n" +
		`{"type":"message","text":"and after the second"}` + "\n"
	rec, stats := run(t, lim, input)
	if len(rec.agent) != 2 || rec.agent[0].guest["text"] != "after the long line" || rec.agent[1].guest["text"] != "and after the second" {
		t.Fatalf("messages around oversized lines: %+v", rec.agent)
	}
	if got := rec.limit(BoundLineLength); got != 2 {
		t.Fatalf("line_length hits: %d, want 2", got)
	}
	if stats.Dropped != 2 {
		t.Fatalf("dropped: %d, want 2", stats.Dropped)
	}
}

// endless yields bytes forever, counting how many were taken.
type endless struct {
	chunk []byte
	taken int64
	until time.Time
}

func (e *endless) Read(p []byte) (int, error) {
	if time.Now().After(e.until) {
		return 0, io.EOF
	}
	n := copy(p, e.chunk)
	e.taken += int64(n)
	return n, nil
}

func heap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// Output without end and without a line break must not grow memory, must
// not be read faster than the byte rate, and must be recorded.
func TestEndlessOutputWithoutNewline(t *testing.T) {
	lim := DefaultLimits()
	lim.BytesPerSecond = 1 << 20
	lim.ReportMillis = 50
	rec := &recorder{}
	r := NewReader(lim, rec)
	src := &endless{chunk: bytes.Repeat([]byte("B"), 64<<10), until: time.Now().Add(1200 * time.Millisecond)}

	before := heap()
	if err := r.Run(context.Background(), src); err != nil {
		t.Fatalf("run: %v", err)
	}
	after := heap()

	if rec.limit(BoundLineLength) != 1 {
		t.Fatalf("line_length hits: %d, want 1 (one endless line)", rec.limit(BoundLineLength))
	}
	if rec.limit(BoundBytes) == 0 {
		t.Fatal("reading was never paused to hold the byte rate")
	}
	// 1.2 seconds at 1 MiB a second, with slack for the first window.
	if src.taken > 2<<20 {
		t.Fatalf("read %d bytes in 1.2 s, above the rate of 1 MiB/s", src.taken)
	}
	if after > before+8<<20 {
		t.Fatalf("heap grew from %d to %d bytes while reading an endless line", before, after)
	}
	if len(rec.agent) != 0 {
		t.Fatal("an endless line produced an event")
	}
}

// Valid messages without end are held to the event rate: the reader pauses,
// which makes the guest wait, and drops nothing for it.
func TestFloodIsHeldToTheRate(t *testing.T) {
	lim := DefaultLimits()
	lim.EventsPerSecond, lim.Burst = 100, 100
	lim.MaxLineBytes = 256 // a small buffer, so little is read ahead
	lim.ReportMillis = 50
	rec := &recorder{}
	r := NewReader(lim, rec)
	line := []byte(`{"type":"message","text":"flood"}` + "\n")
	src := &endless{chunk: bytes.Repeat(line, 500), until: time.Now().Add(time.Second)}
	if err := r.Run(context.Background(), src); err != nil {
		t.Fatalf("run: %v", err)
	}
	// One second at 100 a second, plus the burst of 100, plus slack.
	if n := len(rec.agent); n < 100 || n > 260 {
		t.Fatalf("%d messages were let through in one second at 100/s with a burst of 100", n)
	}
	if rec.limit(BoundRate) == 0 {
		t.Fatal("reading was never paused to hold the event rate")
	}
	// The source restarts its chunk on every read, so a few lines arrive
	// cut in two; the schema check drops those, and nothing else is dropped.
	stats := r.Stats()
	if rec.limit(BoundSchema) != stats.Dropped || stats.Lines != stats.Accepted+stats.Dropped {
		t.Fatalf("schema hits %d, stats %+v: a line was dropped for the rate", rec.limit(BoundSchema), stats)
	}
	if src.taken > 64<<10 {
		t.Fatalf("read %d bytes ahead of the rate", src.taken)
	}
}

// The end of a turn that comes in a burst above the rate still arrives, and
// last. When it was dropped, the sandbox looked busy for ever.
func TestBurstKeepsTheEndOfTheTurn(t *testing.T) {
	lim := DefaultLimits()
	lim.EventsPerSecond, lim.Burst = 500, 20
	lim.ReportMillis = 10
	const n = 100
	rec, stats := run(t, lim, strings.Repeat(`{"type":"message","text":"x"}`+"\n", n)+
		`{"type":"state","state":"idle"}`+"\n")
	if len(rec.agent) != n || stats.Dropped != 0 {
		t.Fatalf("%d of %d messages arrived, %d dropped", len(rec.agent), n, stats.Dropped)
	}
	if len(rec.states) != 1 || rec.states[0] != "idle" {
		t.Fatalf("the end of the turn did not arrive: %v", rec.states)
	}
	if rec.limit(BoundRate) == 0 {
		t.Fatal("the burst was not recorded")
	}
}

// A reader that waits for the rate stops waiting when it is told to end, so a
// flooding guest cannot hold up the stop of its sandbox.
func TestWaitForTheRateEndsWithTheContext(t *testing.T) {
	lim := DefaultLimits()
	lim.EventsPerSecond, lim.Burst = 1, 1
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	r := NewReader(lim, &recorder{})
	start := time.Now()
	err := r.Run(ctx, strings.NewReader(strings.Repeat(`{"type":"message","text":"x"}`+"\n", 60)))
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("run ended with %v after %v", err, time.Since(start))
	}
}

// A flood of violations must not become a flood of reports.
func TestLimitReportsAreBounded(t *testing.T) {
	lim := fast()
	lim.EventsPerSecond, lim.Burst = 1_000_000_000, 1_000_000_000 // only the schema is hit
	lim.ReportMillis = 100
	counter := &countingSink{}
	r := NewReader(lim, counter)
	src := &endless{chunk: bytes.Repeat([]byte("not json\n"), 1000), until: time.Now().Add(500 * time.Millisecond)}
	if err := r.Run(context.Background(), src); err != nil {
		t.Fatalf("run: %v", err)
	}
	if counter.calls > 12 {
		t.Fatalf("%d limit reports in half a second at one per 100 ms", counter.calls)
	}
	if counter.total != r.Stats().Dropped || counter.total < 10000 {
		t.Fatalf("reports add up to %d, dropped %d", counter.total, r.Stats().Dropped)
	}
}

type countingSink struct {
	noChannel
	mu    sync.Mutex
	calls int
	total uint64
}

func (c *countingSink) State(string)                       {}
func (c *countingSink) Agent(string, bool, map[string]any) {}
func (c *countingSink) Limit(_ string, count uint64, _ int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.total += count
}

func TestLongTextIsCutOnACharacterBoundary(t *testing.T) {
	lim := fast()
	lim.MaxTextBytes = 10
	lim.MaxNameBytes = 4
	rec, _ := run(t, lim, `{"type":"message","text":"ééééééééé"}`+"\n"+ // 18 bytes
		`{"type":"approval","id":"0123456789","prompt":"ok"}`+"\n"+
		`{"type":"message","text":"short"}`+"\n")
	text := rec.agent[0].guest["text"].(string)
	if !rec.agent[0].truncated || len(text) > 10 || !utf8.ValidString(text) || text != "ééééé" {
		t.Fatalf("cut text: %q truncated=%v", text, rec.agent[0].truncated)
	}
	if id := rec.agent[1].guest["id"].(string); id != "0123" || !rec.agent[1].truncated {
		t.Fatalf("cut id: %q", id)
	}
	if rec.agent[2].truncated {
		t.Fatal("a short message is marked truncated")
	}
	if rec.limit(BoundTextSize) != 2 {
		t.Fatalf("message_size hits: %d, want 2", rec.limit(BoundTextSize))
	}
}

func TestInvalidBytesBecomeValidText(t *testing.T) {
	rec, _ := run(t, fast(), "{\"type\":\"message\",\"text\":\"a\xff\xfeb\"}\n")
	if len(rec.agent) != 1 {
		t.Fatalf("message with invalid bytes: %+v", rec.agent)
	}
	if text := rec.agent[0].guest["text"].(string); !utf8.ValidString(text) {
		t.Fatalf("text is not valid UTF-8: %q", text)
	}
}

// No guest message can raise an error outside its own handler: a handler
// that panics loses that message and nothing else.
func TestHandlerFailureStaysInTheHandler(t *testing.T) {
	rec := &recorder{}
	r := NewReader(fast(), rec)
	inner := r.handle
	r.handle = func(line []byte) {
		if bytes.Contains(line, []byte("boom")) {
			panic("handler failed on purpose")
		}
		inner(line)
	}
	input := `{"type":"message","text":"one"}` + "\n" +
		`{"type":"message","text":"boom"}` + "\n" +
		`{"type":"message","text":"two"}` + "\n"
	if err := r.Run(context.Background(), strings.NewReader(input)); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rec.agent) != 2 || rec.agent[1].guest["text"] != "two" {
		t.Fatalf("messages around a failing handler: %+v", rec.agent)
	}
	if rec.limit(BoundHandler) != 1 {
		t.Fatalf("handler hits: %d, want 1", rec.limit(BoundHandler))
	}
}

// A sink that panics must not stop the reader either.
type panickingSink struct {
	noChannel
	calls int
}

func (p *panickingSink) State(string)                       { p.calls++; panic("sink") }
func (p *panickingSink) Agent(string, bool, map[string]any) { p.calls++; panic("sink") }
func (p *panickingSink) Limit(string, uint64, int)          { p.calls++; panic("sink") }

func TestSinkFailureDoesNotStopTheReader(t *testing.T) {
	sink := &panickingSink{}
	r := NewReader(fast(), sink)
	input := `{"type":"state","state":"idle"}` + "\nnot json\n" + `{"type":"message","text":"x"}` + "\n"
	if err := r.Run(context.Background(), strings.NewReader(input)); err != nil {
		t.Fatalf("run: %v", err)
	}
	if r.Stats().Lines != 3 {
		t.Fatalf("lines: %d, want 3", r.Stats().Lines)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("the channel broke") }

func TestReadErrorIsReturned(t *testing.T) {
	r := NewReader(fast(), &recorder{})
	if err := r.Run(context.Background(), failingReader{}); err == nil {
		t.Fatal("a read error was swallowed")
	}
}

// FuzzReader feeds arbitrary bytes to the reader. Whatever they are, the
// reader must return normally, and everything it delivers must be bounded
// and valid text. Run it with: go test -fuzz FuzzReader ./internal/guest
func FuzzReader(f *testing.F) {
	seeds := []string{
		`{"type":"message","text":"hello"}` + "\n",
		`{"type":"state","state":"idle"}` + "\n",
		`{"type":"approval","id":"../../x","prompt":"p"}` + "\n",
		"not json\n\n\n",
		strings.Repeat("[", 300),
		"{\"type\":\"message\",\"text\":\"\xff\xfe\"}\n",
		`{"type":"message","text":"` + strings.Repeat("a", 3000) + `"}`,
		`{"type":"tool","name":1,"input":{}}` + "\n" + `{"type":`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	lim := fast()
	lim.MaxLineBytes, lim.MaxTextBytes, lim.MaxNameBytes = 2048, 256, 32
	f.Fuzz(func(t *testing.T, data []byte) {
		rec := &recorder{}
		r := NewReader(lim, rec)
		if err := r.Run(context.Background(), bytes.NewReader(data)); err != nil {
			t.Fatalf("run returned %v", err)
		}
		for _, s := range rec.states {
			if s != "idle" && s != "working" && s != "waiting" {
				t.Fatalf("state %q got through", s)
			}
		}
		for _, call := range rec.agent {
			for k, v := range call.guest {
				s, ok := v.(string)
				if !ok {
					t.Fatalf("%s.%s is not a string", call.typ, k)
				}
				if len(s) > lim.MaxTextBytes || !utf8.ValidString(s) {
					t.Fatalf("%s.%s is %d bytes or not valid text", call.typ, k, len(s))
				}
			}
		}
	})
}

// ---- Writer ----

// blocked is a destination that never accepts a byte until it is closed,
// like the input of a guest that does not read.
type blocked struct {
	closed chan struct{}
	once   sync.Once
}

func (b *blocked) Write([]byte) (int, error) {
	<-b.closed
	return 0, io.ErrClosedPipe
}

func (b *blocked) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

func TestWriterNeverWaitsForTheGuest(t *testing.T) {
	dst := &blocked{closed: make(chan struct{})}
	w := NewWriter(dst, 4)
	start := time.Now()
	var dropped int
	for i := 0; i < 100; i++ {
		if err := w.Send(Message{Type: "message", Text: "x"}); errors.Is(err, ErrNotReading) {
			dropped++
		}
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("sending to a guest that does not read took %v", elapsed)
	}
	if dropped < 94 {
		t.Fatalf("%d of 100 messages were dropped; the queue holds 4", dropped)
	}
	done := make(chan struct{})
	go func() { w.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("closing the writer waited for the guest")
	}
	if err := w.Send(Stop{Type: "stop"}); err == nil {
		t.Fatal("a send after close succeeded")
	}
}

func TestWriterDeliversInOrder(t *testing.T) {
	pr, pw := io.Pipe()
	w := NewWriter(pw, 8)
	go func() {
		w.Send(Start{Type: "start", Adapter: "pi", Env: map[string]string{"A": "b"}})
		w.Send(Message{Type: "message", Text: "task"})
	}()
	buf := make([]byte, 4096)
	var got string
	for strings.Count(got, "\n") < 2 {
		n, err := pr.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += string(buf[:n])
	}
	want := `{"type":"start","adapter":"pi","env":{"A":"b"}}` + "\n" + `{"type":"message","text":"task"}` + "\n"
	if got != want {
		t.Fatalf("got %q", got)
	}
	w.Close()
}

// The agent channel's messages are checked like the others: right types,
// bounded text, sane numbers, and anything else dropped.
func TestChannelMessages(t *testing.T) {
	long := strings.Repeat("é", 20000) // 40 000 bytes
	input := strings.Join([]string{
		`{"type":"thinking","text":"hmm","ms":12,"tokens":3}`,
		`{"type":"thinking","text":"` + long + `"}`,
		`{"type":"thinking","text":"x","ms":-1}`,
		`{"type":"thinking","text":"x","ms":1.5}`,
		`{"type":"thinking","text":"x","tokens":-2}`,
		`{"type":"tool_result","name":"bash","ok":false,"ms":3,"output":"` + strings.Repeat("o", 5000) + `"}`,
		`{"type":"tool_result","name":"bash","output":"no ok"}`,
		`{"type":"turn","ms":10,"input_tokens":100,"output_tokens":20,"cached_tokens":5,"context_tokens":125,"context_window":8192,"tool_calls":2,"thinking_ms":7,"output_per_second":41.5,"reasoning_tokens":9,"reasoning_per_second":60.25,"prompt_per_second":812,"aborted":true}`,
		`{"type":"turn","input_tokens":"many"}`,
		`{"type":"turn","output_per_second":1e9}`,
		`{"type":"turn","prompt_per_second":-1}`,
		`{"type":"turn","input_tokens":1e300}`,
		`{"type":"compaction","reason":"user","ok":true,"tokens_before":900,"tokens_after":100,"summary":"short"}`,
		`{"type":"compaction","reason":"whim","ok":true}`,
		`{"type":"compaction","reason":"auto","ok":false,"error":"nothing to compact"}`,
		`{"type":"auto_compaction","enabled":false}`,
		`{"type":"auto_compaction"}`,
		`{"type":"activity","text":"` + strings.Repeat("a", 1000) + `"}`,
		`{"type":"activity"}`,
		`{"type":"delta","kind":"text","text":"Hel"}`,
		`{"type":"delta","kind":"thinking","text":"so","tokens":41}`,
		`{"type":"delta","kind":"thinking","text":"so","tokens":"many"}`,
		`{"type":"delta","kind":"shout","text":"x"}`,
		`{"type":"message","text":"cut by the adapter","truncated":true}`,
		`{"type":"message","text":"x","truncated":"yes"}`,
	}, "\n") + "\n"
	rec, stats := run(t, fast(), input)
	if stats.Dropped != 13 {
		t.Errorf("dropped %d lines, want 13", stats.Dropped)
	}
	want := 11
	if len(rec.channel) != want {
		t.Fatalf("channel calls: %d, want %d: %#v", len(rec.channel), want, rec.channel)
	}
	if c := rec.channel[0].(ThoughtBlock); c.Text != "hmm" || c.MS != 12 || c.Tokens != 3 || c.Truncated {
		t.Errorf("thinking: %+v", c)
	}
	if c := rec.channel[1].(ThoughtBlock); !c.Truncated || len(c.Text) > MaxThinkingBytes || !utf8.ValidString(c.Text) {
		t.Errorf("long thinking: %d bytes, truncated %v", len(c.Text), c.Truncated)
	}
	if c := rec.channel[2].(ToolResult); c.OK || c.MS != 3 || !c.Truncated || len(c.Output) != MaxToolOutputBytes {
		t.Errorf("tool result: %+v", c)
	}
	if c := rec.channel[3].(Turn); c != (Turn{MS: 10, Aborted: true, InputTokens: 100, OutputTokens: 20, CachedTokens: 5,
		ContextTokens: 125, ContextWindow: 8192, ToolCalls: 2, ThinkingMS: 7, OutputPerSecond: 41.5,
		ReasoningTokens: 9, ReasoningPerSecond: 60.25, PromptPerSecond: 812}) {
		t.Errorf("turn: %+v", c)
	}
	if c := rec.channel[4].(Compaction); c.Reason != "user" || !c.OK || c.TokensBefore != 900 || c.TokensAfter != 100 || c.Summary != "short" {
		t.Errorf("compaction: %+v", c)
	}
	if c := rec.channel[5].(Compaction); c.OK || c.Error != "nothing to compact" {
		t.Errorf("failed compaction: %+v", c)
	}
	if c := rec.channel[6].(autoCall); c.enabled {
		t.Errorf("auto compaction: %+v", c)
	}
	if c := rec.channel[7].(activityCall); len(c.text) != maxActivityBytes {
		t.Errorf("activity: %d bytes", len(c.text))
	}
	if c := rec.channel[8].(activityCall); c.text != "" {
		t.Errorf("empty activity: %+v", c)
	}
	if c := rec.channel[9].(deltaCall); c.kind != "text" || c.text != "Hel" || c.tokens != 0 {
		t.Errorf("delta: %+v", c)
	}
	if c := rec.channel[10].(deltaCall); c.kind != "thinking" || c.tokens != 41 {
		t.Errorf("thinking delta: %+v", c)
	}
	if len(rec.agent) != 1 || !rec.agent[0].truncated {
		t.Errorf("a message the adapter cut is marked: %+v", rec.agent)
	}
}

func TestCheckImages(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))
	if err := CheckImages([]Image{{Mime: "image/png", Data: png}}); err != nil {
		t.Errorf("a PNG: %v", err)
	}
	for name, images := range map[string][]Image{
		"wrong type":   {{Mime: "image/jpeg", Data: png}},
		"not an image": {{Mime: "text/html", Data: png}},
		"not base64":   {{Mime: "image/png", Data: "%%%"}},
		"empty":        {{Mime: "image/png", Data: ""}},
	} {
		if err := CheckImages(images); err == nil || errors.Is(err, ErrImageTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	big := base64.StdEncoding.EncodeToString(make([]byte, MaxImageBytes+1))
	if err := CheckImages([]Image{{Mime: "image/png", Data: big}}); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if err := CheckImages(make([]Image, MaxImages+1)); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("too many: %v", err)
	}
}

// A report of a turn's usage so far is checked as the end of a turn is, and
// carries the agent's estimate of the context beyond its last count.
func TestUsageMessages(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"usage","input_tokens":100,"output_tokens":20,"context_tokens":125,"context_window":8192,"tool_calls":2,"output_per_second":41.5,"context_added":300,"writing":40}`,
		`{"type":"usage","context_added":-1}`,
		`{"type":"usage","writing":"lots"}`,
		`{"type":"usage","input_tokens":1e300}`,
		`{"type":"usage","prompt_per_second":1e9}`,
	}, "\n") + "\n"
	rec, stats := run(t, fast(), input)
	if stats.Dropped != 4 {
		t.Errorf("dropped %d lines, want 4", stats.Dropped)
	}
	if len(rec.channel) != 1 {
		t.Fatalf("channel calls: %#v", rec.channel)
	}
	want := Usage{Turn: Turn{InputTokens: 100, OutputTokens: 20, ContextTokens: 125, ContextWindow: 8192, ToolCalls: 2, OutputPerSecond: 41.5}, ContextAdded: 300, Writing: 40}
	if c := rec.channel[0].(Usage); c != want {
		t.Errorf("usage: %+v, want %+v", c, want)
	}
}
