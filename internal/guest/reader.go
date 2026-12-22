package guest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Sink receives what survives the checks. Every value passed to it has been
// bounded and type-checked, but it is still something the guest said.
type Sink interface {
	// State is the agent's claim about itself: idle, working or waiting.
	State(state string)
	// Agent is something the agent reported. eventType is a host constant
	// (agent.message, agent.tool or agent.approval). guest holds the guest's
	// values and must be stored only under the "guest" key of an event.
	Agent(eventType string, truncated bool, guest map[string]any)
	// Limit reports that a bound was reached count times since the last
	// report for that bound. limit is the configured value of the bound.
	Limit(bound string, count uint64, limit int)

	// The agent channel (docs/API.md). Every text is bounded and every
	// number checked, and all of it is still the agent's claim.

	// Thinking is a finished stretch of the agent's thinking, with how long
	// the agent says it took and how many tokens it was.
	Thinking(t ThoughtBlock)
	// ToolResult is how a tool call ended.
	ToolResult(r ToolResult)
	// Turn is the end of a turn, with what the agent says it used.
	Turn(t Turn)
	// Usage is what the turn under way has used so far, reported again and
	// again while it runs; each report holds all of the turn so far.
	Usage(u Usage)
	// Compaction is a compaction of the agent's context that ended.
	Compaction(c Compaction)
	// AutoCompaction is whether the agent says it compacts by itself.
	AutoCompaction(enabled bool)
	// Activity is what the agent says it is doing now, empty when nothing.
	Activity(text string)
	// Delta is more of the answer (kind "text") or of the thinking (kind
	// "thinking") the agent is writing. It is for showing live only. tokens
	// is how many tokens the stretch of thinking has so far, or 0.
	Delta(kind, text string, tokens int64)
}

// ThoughtBlock is a finished stretch of thinking, as the agent reports it.
type ThoughtBlock struct {
	Text      string
	MS        int64
	Tokens    int64
	Truncated bool
}

// ToolResult is how one tool call ended, as the agent reports it.
type ToolResult struct {
	Name      string
	Output    string
	OK        bool
	MS        int64
	Truncated bool
}

// Turn is what the agent reports at the end of a turn: the tokens of that
// turn, the context as it stands, and the turn's tool calls, thinking time
// and speed.
type Turn struct {
	MS            int64
	Aborted       bool
	InputTokens   int64
	OutputTokens  int64
	CachedTokens  int64
	ContextTokens int64
	ContextWindow int64
	ToolCalls     int64
	ThinkingMS    int64
	// ReasoningTokens are the tokens of thinking. The speeds are tokens a
	// second: of the whole output, of the thinking, and of reading the
	// prompt; 0 when the agent does not say.
	ReasoningTokens    int64
	OutputPerSecond    float64
	ReasoningPerSecond float64
	PromptPerSecond    float64
}

// Usage is what a turn under way has used so far, as the agent reports it:
// the counts a Turn has at its end, without its length, and an estimate of
// what the context holds beyond its last count.
type Usage struct {
	Turn
	// ContextAdded is the agent's guess of the tokens that joined the
	// context since the model server last counted it: messages, tools'
	// results, and the reply being written. Writing is the tokens of that
	// reply so far.
	ContextAdded int64
	Writing      int64
}

// Compaction is a compaction that ended. Reason is "user" or "auto".
type Compaction struct {
	Reason       string
	OK           bool
	TokensBefore int64
	TokensAfter  int64
	Summary      string
	Error        string
	Truncated    bool
}

// Bounds of the agent channel that docs/API.md fixes, whatever the limits
// allow for other text.
const (
	MaxThinkingBytes   = 16 << 10
	MaxToolOutputBytes = 4 << 10
	maxActivityBytes   = 200
	maxCount           = 1 << 50 // a token count or a time beyond this is a lie
)

// Stats counts what a Reader has seen. All counters only grow.
type Stats struct {
	Lines    uint64 `json:"lines"`
	Accepted uint64 `json:"accepted"`
	Dropped  uint64 `json:"dropped"`
	Ignored  uint64 `json:"ignored"`
}

// Reader reads one guest's output.
type Reader struct {
	lim  Limits
	sink Sink
	rep  *reporter

	lines, accepted, dropped, ignored atomic.Uint64

	// handle is the message handler. Tests replace it to prove that a
	// failing handler does not stop the reader.
	handle func(line []byte)
}

// NewReader returns a Reader that applies lim and delivers to sink.
func NewReader(lim Limits, sink Sink) *Reader {
	lim = lim.withDefaults()
	r := &Reader{lim: lim, sink: sink}
	r.rep = newReporter(sink, time.Duration(lim.ReportMillis)*time.Millisecond, map[string]int{
		BoundLineLength: lim.MaxLineBytes,
		BoundRate:       lim.EventsPerSecond,
		BoundBytes:      lim.BytesPerSecond,
		BoundTextSize:   lim.MaxTextBytes,
	})
	r.handle = r.handleLine
	return r
}

// Stats returns the counters so far.
func (r *Reader) Stats() Stats {
	return Stats{
		Lines:    r.lines.Load(),
		Accepted: r.accepted.Load(),
		Dropped:  r.dropped.Load(),
		Ignored:  r.ignored.Load(),
	}
}

// Run reads src until it ends. It returns nil at the end of the stream and
// the read error otherwise. Nothing in the stream can make it panic or
// return early, and it holds at most one line of MaxLineBytes in memory.
func (r *Reader) Run(ctx context.Context, src io.Reader) error {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // report counted hits even when the guest goes quiet
		defer wg.Done()
		t := time.NewTicker(r.rep.every)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				r.rep.flush(false)
			}
		}
	}()
	defer func() {
		close(stop)
		wg.Wait()
		r.rep.flush(true)
	}()

	th := &throttle{src: src, perSecond: r.lim.BytesPerSecond, ctx: ctx, onPause: func() { r.rep.hit(BoundBytes) }}
	br := bufio.NewReaderSize(th, r.lim.MaxLineBytes)
	bucket := newBucket(r.lim.EventsPerSecond, r.lim.Burst)
	skipping := false
	for {
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// The line does not fit. Count it once and drop bytes until its
			// newline, however far away that is.
			if !skipping {
				skipping = true
				r.lines.Add(1)
				r.dropped.Add(1)
				r.rep.hit(BoundLineLength)
			}
			continue
		}
		if skipping {
			skipping = false
			if err != nil {
				return endOf(err)
			}
			continue // the tail of an oversized line
		}
		if len(bytes.TrimSpace(line)) > 0 {
			r.lines.Add(1)
			// Above the rate the guest waits; the line is not dropped. A
			// dropped line may be the one that says a turn has ended, and
			// the sandbox would then look busy for ever.
			if err := bucket.wait(ctx, func() { r.rep.hit(BoundRate) }); err != nil {
				r.dropped.Add(1)
				return err
			}
			r.safeHandle(line)
		}
		if err != nil {
			return endOf(err)
		}
	}
}

func endOf(err error) error {
	if err == io.EOF {
		return nil
	}
	return err
}

// safeHandle runs the handler for one line. Whatever goes wrong in it stays
// in it: the line is dropped, the fact is recorded, and reading goes on.
func (r *Reader) safeHandle(line []byte) {
	defer func() {
		if recover() != nil {
			r.dropped.Add(1)
			r.rep.hit(BoundHandler)
		}
	}()
	r.handle(line)
}

// The messages a guest may send, protocol version 0.
const (
	msgState    = "state"
	msgMessage  = "message"
	msgTool     = "tool"
	msgApproval = "approval"

	// The agent channel.
	msgThinking       = "thinking"
	msgToolResult     = "tool_result"
	msgTurn           = "turn"
	msgUsage          = "usage"
	msgCompaction     = "compaction"
	msgAutoCompaction = "auto_compaction"
	msgActivity       = "activity"
	msgDelta          = "delta"
)

// Event types a guest message may become. They mirror the constants in
// package event; the test in this package keeps them in step.
const (
	eventAgentMessage  = "agent.message"
	eventAgentTool     = "agent.tool"
	eventAgentApproval = "agent.approval"
)

func (r *Reader) handleLine(line []byte) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil || fields == nil {
		r.reject()
		return
	}
	typ, ok := stringField(fields, "type")
	if !ok {
		r.reject()
		return
	}
	switch typ {
	case msgState:
		state, ok := stringField(fields, "state")
		if !ok || !(state == "idle" || state == "working" || state == "waiting") {
			r.reject()
			return
		}
		r.accepted.Add(1)
		r.sink.State(state)
	case msgMessage:
		text, ok1 := stringField(fields, "text")
		cutBefore, ok2 := boolField(fields, "truncated", false)
		if !ok1 || !ok2 {
			r.reject()
			return
		}
		text, cut := r.clip(text, r.lim.MaxTextBytes)
		r.deliver(eventAgentMessage, cut || cutBefore, map[string]any{"text": text})
	case msgTool:
		name, ok1 := stringField(fields, "name")
		input, ok2 := optionalStringField(fields, "input")
		if !ok1 || !ok2 {
			r.reject()
			return
		}
		name, cut1 := r.clip(name, r.lim.MaxNameBytes)
		input, cut2 := r.clip(input, r.lim.MaxTextBytes)
		r.deliver(eventAgentTool, cut1 || cut2, map[string]any{"name": name, "input": input})
	case msgApproval:
		id, ok1 := stringField(fields, "id")
		prompt, ok2 := stringField(fields, "prompt")
		if !ok1 || !ok2 {
			r.reject()
			return
		}
		// The identifier is data. It is stored and shown; it is never used
		// to build a path, a URL or a command.
		id, cut1 := r.clip(id, r.lim.MaxNameBytes)
		prompt, cut2 := r.clip(prompt, r.lim.MaxTextBytes)
		r.deliver(eventAgentApproval, cut1 || cut2, map[string]any{"id": id, "prompt": prompt})
	default:
		if !r.handleChannel(typ, fields) {
			// Unknown types are ignored, so a newer guest does not look broken.
			r.ignored.Add(1)
		}
	}
}

// handleChannel checks the messages of the agent channel. It reports false
// for a type it does not know.
func (r *Reader) handleChannel(typ string, fields map[string]json.RawMessage) bool {
	switch typ {
	case msgThinking:
		text, ok1 := stringField(fields, "text")
		ms, ok2 := countField(fields, "ms")
		cutBefore, ok3 := boolField(fields, "truncated", false)
		tokens, ok4 := countField(fields, "tokens")
		if !ok1 || !ok2 || !ok3 || !ok4 {
			r.reject()
			return true
		}
		text, cut := r.clip(text, min(r.lim.MaxTextBytes, MaxThinkingBytes))
		r.accepted.Add(1)
		r.sink.Thinking(ThoughtBlock{Text: text, MS: ms, Tokens: tokens, Truncated: cut || cutBefore})
	case msgToolResult:
		name, ok1 := stringField(fields, "name")
		output, ok2 := optionalStringField(fields, "output")
		okField, ok3 := boolField(fields, "ok", true)
		ms, ok4 := countField(fields, "ms")
		cutBefore, ok5 := boolField(fields, "truncated", false)
		_, present := fields["ok"]
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !present {
			r.reject()
			return true
		}
		name, cut1 := r.clip(name, r.lim.MaxNameBytes)
		output, cut2 := r.clip(output, min(r.lim.MaxTextBytes, MaxToolOutputBytes))
		r.accepted.Add(1)
		r.sink.ToolResult(ToolResult{Name: name, Output: output, OK: okField, MS: ms, Truncated: cut1 || cut2 || cutBefore})
	case msgTurn:
		t, ok := turnFields(fields)
		aborted, good := boolField(fields, "aborted", false)
		ms, good2 := countField(fields, "ms")
		if !ok || !good || !good2 {
			r.reject()
			return true
		}
		t.MS, t.Aborted = ms, aborted
		r.accepted.Add(1)
		r.sink.Turn(t)
	case msgUsage:
		t, ok := turnFields(fields)
		added, good := countField(fields, "context_added")
		writing, good2 := countField(fields, "writing")
		if !ok || !good || !good2 {
			r.reject()
			return true
		}
		r.accepted.Add(1)
		r.sink.Usage(Usage{Turn: t, ContextAdded: added, Writing: writing})
	case msgCompaction:
		reason, ok1 := stringField(fields, "reason")
		okField, ok2 := boolField(fields, "ok", false)
		before, ok3 := countField(fields, "tokens_before")
		after, ok4 := countField(fields, "tokens_after")
		summary, ok5 := optionalStringField(fields, "summary")
		errText, ok6 := optionalStringField(fields, "error")
		_, present := fields["ok"]
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !present || !(reason == "user" || reason == "auto") {
			r.reject()
			return true
		}
		summary, cut1 := r.clip(summary, r.lim.MaxTextBytes)
		errText, cut2 := r.clip(errText, r.lim.MaxNameBytes*4)
		r.accepted.Add(1)
		r.sink.Compaction(Compaction{Reason: reason, OK: okField, TokensBefore: before, TokensAfter: after,
			Summary: summary, Error: errText, Truncated: cut1 || cut2})
	case msgAutoCompaction:
		enabled, ok := boolField(fields, "enabled", false)
		if _, present := fields["enabled"]; !ok || !present {
			r.reject()
			return true
		}
		r.accepted.Add(1)
		r.sink.AutoCompaction(enabled)
	case msgActivity:
		text, ok := optionalStringField(fields, "text")
		if !ok {
			r.reject()
			return true
		}
		text, _ = r.clip(text, min(r.lim.MaxNameBytes, maxActivityBytes))
		r.accepted.Add(1)
		r.sink.Activity(text)
	case msgDelta:
		kind, ok1 := stringField(fields, "kind")
		text, ok2 := stringField(fields, "text")
		tokens, ok3 := countField(fields, "tokens")
		if !ok1 || !ok2 || !ok3 || !(kind == "text" || kind == "thinking") {
			r.reject()
			return true
		}
		text, _ = r.clip(text, r.lim.MaxTextBytes)
		r.accepted.Add(1)
		r.sink.Delta(kind, text, tokens)
	default:
		return false
	}
	return true
}

// turnFields reads the counts and speeds that "turn" and "usage" share.
func turnFields(fields map[string]json.RawMessage) (Turn, bool) {
	var t Turn
	ok := true
	for key, dst := range map[string]*int64{
		"input_tokens": &t.InputTokens, "output_tokens": &t.OutputTokens,
		"cached_tokens": &t.CachedTokens, "context_tokens": &t.ContextTokens,
		"context_window": &t.ContextWindow, "tool_calls": &t.ToolCalls, "thinking_ms": &t.ThinkingMS,
		"reasoning_tokens": &t.ReasoningTokens,
	} {
		n, good := countField(fields, key)
		*dst, ok = n, ok && good
	}
	for key, dst := range map[string]*float64{
		"output_per_second": &t.OutputPerSecond, "reasoning_per_second": &t.ReasoningPerSecond,
		"prompt_per_second": &t.PromptPerSecond,
	} {
		f, good := speedField(fields, key)
		*dst, ok = f, ok && good
	}
	return t, ok
}

func (r *Reader) deliver(eventType string, truncated bool, guest map[string]any) {
	r.accepted.Add(1)
	r.sink.Agent(eventType, truncated, guest)
}

func (r *Reader) reject() {
	r.dropped.Add(1)
	r.rep.hit(BoundSchema)
}

// clip cuts s to at most max bytes without splitting a character.
func (r *Reader) clip(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	r.rep.hit(BoundTextSize)
	return s[:cut], true
}

// stringField returns a field that must be present and must be a JSON string.
func stringField(fields map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := fields[key]
	if !ok {
		return "", false
	}
	return asString(raw)
}

// optionalStringField returns "" for an absent field, and fails only when
// the field is present with another type.
func optionalStringField(fields map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := fields[key]
	if !ok {
		return "", true
	}
	return asString(raw)
}

// boolField returns a field that must be a JSON boolean when present, and
// def when it is absent.
func boolField(fields map[string]json.RawMessage, key string, def bool) (bool, bool) {
	raw, ok := fields[key]
	if !ok {
		return def, true
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// countField returns a field that must be a whole number from 0 to maxCount
// when present, and 0 when it is absent.
func countField(fields map[string]json.RawMessage, key string) (int64, bool) {
	raw, ok := fields[key]
	if !ok {
		return 0, true
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil || n < 0 || n > maxCount {
		return 0, false
	}
	return n, true
}

// speedField returns a field that must be a number of tokens a second from
// 0 to a million when present, and 0 when it is absent.
func speedField(fields map[string]json.RawMessage, key string) (float64, bool) {
	raw, ok := fields[key]
	if !ok {
		return 0, true
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil || !(f >= 0 && f <= 1e6) {
		return 0, false
	}
	return f, true
}

func asString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

// bucket is a token bucket: rate tokens a second, at most burst saved up.
type bucket struct {
	rate, burst float64
	tokens      float64
	last        time.Time
}

func newBucket(rate, burst int) *bucket {
	return &bucket{rate: float64(rate), burst: float64(burst), tokens: float64(burst), last: time.Now()}
}

func (b *bucket) take() bool {
	now := time.Now()
	b.tokens += now.Sub(b.last).Seconds() * b.rate
	b.last = now
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// wait takes a token, and sleeps until there is one. onPause is called once
// when it has to sleep. It returns early, without a token, when ctx ends.
func (b *bucket) wait(ctx context.Context, onPause func()) error {
	if b.take() {
		return nil
	}
	onPause()
	for {
		// A microsecond more than the sum says, so that rounding does not
		// make it wake just before the token is there.
		need := time.Duration((1-b.tokens)/b.rate*float64(time.Second)) + time.Microsecond
		t := time.NewTimer(need)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		if b.take() {
			return nil
		}
	}
}

// throttle reads from src no faster than perSecond bytes a second. When the
// budget of the current tenth of a second is spent it sleeps, so a guest that
// writes without end waits in its own write instead of keeping a host
// processor busy.
type throttle struct {
	src       io.Reader
	perSecond int
	ctx       context.Context
	onPause   func()

	windowStart time.Time
	used        int
}

const throttleWindow = 100 * time.Millisecond

func (t *throttle) Read(p []byte) (int, error) {
	quota := t.perSecond / int(time.Second/throttleWindow)
	if quota < 1 {
		quota = 1
	}
	now := time.Now()
	if now.Sub(t.windowStart) >= throttleWindow {
		t.windowStart, t.used = now, 0
	}
	if t.used >= quota {
		t.onPause()
		wait := time.NewTimer(throttleWindow - now.Sub(t.windowStart))
		select {
		case <-t.ctx.Done():
			wait.Stop()
			return 0, t.ctx.Err()
		case <-wait.C:
		}
		t.windowStart, t.used = time.Now(), 0
	}
	if len(p) > quota-t.used {
		p = p[:quota-t.used]
	}
	n, err := t.src.Read(p)
	t.used += n
	return n, err
}

// reporter turns hits on a bound into limit.hit reports, at most one per
// bound per interval, so that a flood of violations cannot become a flood of
// events.
type reporter struct {
	mu      sync.Mutex
	sink    Sink
	every   time.Duration
	limits  map[string]int
	pending map[string]uint64
	last    map[string]time.Time
}

func newReporter(sink Sink, every time.Duration, limits map[string]int) *reporter {
	return &reporter{
		sink: sink, every: every, limits: limits,
		pending: map[string]uint64{}, last: map[string]time.Time{},
	}
}

func (r *reporter) hit(bound string) {
	r.mu.Lock()
	r.pending[bound]++
	var count uint64
	if now := time.Now(); now.Sub(r.last[bound]) >= r.every {
		count = r.pending[bound]
		delete(r.pending, bound)
		r.last[bound] = now
	}
	r.mu.Unlock()
	if count > 0 {
		r.report(bound, count)
	}
}

// report hands one count to the sink. A sink that fails loses the report
// and nothing else.
func (r *reporter) report(bound string, count uint64) {
	defer func() { _ = recover() }()
	r.sink.Limit(bound, count, r.limits[bound])
}

// flush reports the pending counts whose interval has passed, or all of them
// when force is set.
func (r *reporter) flush(force bool) {
	type report struct {
		bound string
		count uint64
	}
	var due []report
	now := time.Now()
	r.mu.Lock()
	for bound, count := range r.pending {
		if force || now.Sub(r.last[bound]) >= r.every {
			due = append(due, report{bound, count})
			delete(r.pending, bound)
			r.last[bound] = now
		}
	}
	r.mu.Unlock()
	for _, d := range due {
		r.report(d.bound, d.count)
	}
}
