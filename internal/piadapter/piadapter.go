// Package piadapter runs the pi coding agent as a sandbox's agent
// (SPEC section 9, the "pi" adapter).
//
// pi runs inside the guest in RPC mode: one JSON object per line on its
// standard input and output. The supervisor speaks its own small guest
// protocol (package guest). A Bridge sits between the two and is what the
// supervisor sees as the guest's control channel:
//
//	supervisor  <- guest protocol ->  Bridge  <- pi's RPC ->  pi in the guest
//
// Everything pi prints was written by the guest. The Bridge reads it with a
// bound on the length of a line, takes only the few fields it knows, and
// passes text on as text. What it hands the supervisor goes through the
// supervisor's own bounded reader once more.
package piadapter

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/guest"
)

// Agent is pi's process in the guest.
type Agent interface {
	// Write sends bytes to pi's standard input.
	Write(p []byte) (int, error)
	// CloseStdin ends pi's input, which ends pi.
	CloseStdin() error
	// Stdout is what pi prints.
	Stdout() io.Reader
}

// maxLine is the longest line of pi's output the Bridge reads. pi repeats
// the whole message so far in its streaming updates, so lines grow large;
// one beyond this is skipped whole.
const maxLine = 8 << 20

// Bounds on what the Bridge passes on, chosen so that every line it writes
// fits the supervisor's default limits (package guest): text is cut to the
// default text size, and a line never grows past lineBudget however much
// of its text JSON has to escape.
var (
	maxText    = guest.DefaultLimits().MaxTextBytes
	lineBudget = guest.DefaultLimits().MaxLineBytes * 3 / 4
)

// deltaEvery is how often what pi is writing is passed on. pi sends one
// update per token; passing each on would spend the supervisor's budget of
// lines a second on them.
const deltaEvery = 100 * time.Millisecond

// maxDelta is how much text of one kind waits for the next pass. More is
// dropped: the live view is best effort, and the whole answer arrives as a
// message.
const maxDelta = 8 << 10

// usageEvery is how often, at most, what a turn has used so far is passed
// on while the model writes. After each model call and each message that
// joins the context it is passed on at once.
var usageEvery = 500 * time.Millisecond

// What a message is guessed to add to the context before the model server
// counts it: pi's own guess, a token for four characters and a fixed amount
// for an image.
const (
	charsPerToken = 4
	imageTokens   = 1200
)

// factsWait is how long the first prompt waits for the first note about the
// sandbox (SPEC 9.1), so that the agent's first turn already knows where it
// runs. The supervisor sends that note as soon as the agent is up.
var factsWait = 2 * time.Second

// environmentCommand is the command of the Groundstop extension in the guest
// (environment.ts) that takes the sandbox's settings. It is the host's
// channel to the model, so a user's message may not start with it.
const environmentCommand = "groundstop-environment"

// kitEntry is the kind of entry Groundstop's kit adds to pi's conversation
// when it steps in, and KitNotePrefix how such a note begins when it is
// passed on as a message: "[Groundstop kit: " and the kit's words, then "]".
const (
	kitEntry      = "groundstop-kit"
	KitNotePrefix = "[Groundstop kit: "
)

// reservedPrefix starts every command of Groundstop's own extensions.
const reservedPrefix = "/groundstop-"

// maxPending bounds the agent's questions that wait for an answer.
const maxPending = 64

// Bridge is the supervisor's end of a sandbox whose agent is pi. It
// implements io.ReadWriteCloser in the guest protocol of package guest.
type Bridge struct {
	agent Agent
	opt   Options
	out   *io.PipeReader // guest-protocol lines for the supervisor
	outW  *io.PipeWriter

	// mu guards what follows and the writes to pi. It is taken before
	// outMu, never after.
	mu      sync.Mutex
	seq     int
	in      bytes.Buffer      // a partial line from the supervisor
	running bool              // pi is between agent_start and agent_settled
	busy    bool              // a prompt was sent and pi has not started on it yet
	ready   bool              // the first note about the sandbox was given, or not waited for
	held    []map[string]any  // prompts that wait for that note
	waiting map[string]bool   // questions pi waits on, by pi's own identifier
	sent    map[string]string // what each command that waits for a response was, by its id
	window  int64             // the model's context window, as pi reports it
	ends    int               // compaction_end records seen so far
	compact map[string]int    // the value of ends when each compact command was sent
	turn    turnCount
	think   *stretch
	// The context grows between the model server's counts, which come only
	// at the end of a model call: added is an estimate of what joined it
	// since the last count (a tool's result, a message), and writing the
	// tokens of the reply being written, one a delta.
	added, writing int64
	usageAt        time.Time // when the turn's usage was last passed on
	callAt         time.Time // when the model call being answered was made
	firstAt        time.Time // the first token of the assistant message being written
	doing          string    // the activity last passed on
	queue          []outItem // for the supervisor, written once mu is let go

	// outMu guards writes to the supervisor and the deltas that wait.
	outMu    sync.Mutex
	text     strings.Builder
	thinking strings.Builder
	thinkN   int64 // tokens of the thinking stretch, as of the last thinking delta kept
	stopTick chan struct{}
	stopOnce sync.Once

	closed    atomic.Bool
	closeOnce sync.Once
}

// turnCount is what one turn used, summed over its model calls.
type turnCount struct {
	start                        time.Time
	input, output, cached, tools int64
	context, thinkingMS          int64
	// reasoning is the thinking tokens the model server counted, and
	// thought those the adapter counted, one a delta, for a server that
	// does not count them.
	reasoning, thought int64
	// The speeds are made of tokens and the time they took: written (from
	// the first token of a reply to its end) and read (from the call to the
	// first token, for the part of the prompt that was not cached).
	written, read       int64
	writeTime, readTime time.Duration
}

// stretch is a block of thinking being written.
type stretch struct {
	index  int
	start  time.Time
	text   strings.Builder
	cut    bool
	tokens int64 // one a delta, which is one token on the servers measured
}

// Options are how a Bridge starts.
type Options struct {
	// Ask says the sandbox started in ask mode. The supervisor answers each
	// of the agent's questions itself, by its approval mode, so the Bridge
	// passes every question on and does not use this.
	Ask bool
}

// New starts translating. The sandbox is reported idle at once: pi says
// nothing until it is given something to do.
func New(agent Agent, opt Options) *Bridge {
	b := &Bridge{
		agent: agent, opt: opt,
		waiting: map[string]bool{}, sent: map[string]string{}, compact: map[string]int{},
		stopTick: make(chan struct{}),
	}
	b.out, b.outW = io.Pipe()
	go b.translate()
	go b.tick()
	return b
}

// Read returns what the agent reports, as guest-protocol lines.
func (b *Bridge) Read(p []byte) (int, error) { return b.out.Read(p) }

// Close ends the agent. It never waits on the supervisor or on pi: what
// is being written to either ends with an error.
func (b *Bridge) Close() error {
	err := b.out.Close()
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		b.stopTicking()
		_ = b.agent.CloseStdin()
	})
	return err
}

// hostMessage is every field of every message the supervisor sends.
type hostMessage struct {
	Type     string         `json:"type"`
	Text     string         `json:"text"`
	Images   []guest.Image  `json:"images"`
	Level    string         `json:"level"`
	ID       string         `json:"id"`
	Approve  bool           `json:"approve"`
	Keep     string         `json:"keep"`
	Enabled  bool           `json:"enabled"`
	Settings guest.Settings `json:"settings"`
}

// Write takes guest-protocol messages from the supervisor, one JSON object
// per line, and gives pi the matching command.
func (b *Bridge) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.unlock()
	if b.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	b.in.Write(p)
	for {
		line, err := b.in.ReadBytes('\n')
		if err != nil {
			b.in.Write(line) // keep the partial line for the next Write
			break
		}
		var msg hostMessage
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if err := b.fromHost(msg); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

// fromHost gives pi the command for one message of the supervisor. b.mu is
// held.
func (b *Bridge) fromHost(msg hostMessage) error {
	switch msg.Type {
	case "message":
		if strings.HasPrefix(strings.TrimSpace(msg.Text), reservedPrefix) {
			// The host's notes to the model go through this prefix; a typed
			// copy would let anyone rewrite what the agent is told.
			b.emit(map[string]any{"type": "message", "text": "[Groundstop did not pass this message on: commands that start with " + reservedPrefix + " are reserved for Groundstop]"})
			return nil
		}
		c := map[string]any{"type": "prompt", "message": msg.Text}
		if len(msg.Images) > 0 {
			images := make([]map[string]any, 0, len(msg.Images))
			for _, im := range msg.Images {
				images = append(images, map[string]any{"type": "image", "data": im.Data, "mimeType": im.Mime})
			}
			c["images"] = images
		}
		if !b.ready {
			if len(b.held) == 0 {
				time.AfterFunc(factsWait, b.release)
			}
			b.held = append(b.held, c)
			return nil
		}
		return b.prompt(c)
	case "tell":
		facts, err := json.Marshal(environmentFacts(msg.Settings))
		if err != nil {
			return nil
		}
		// An extension's command runs at once, even in the middle of a turn,
		// and starts no turn of its own. The extension decides when the
		// model hears about it.
		err = b.command(map[string]any{"type": "prompt", "message": "/" + environmentCommand + " " + string(facts)}, "tell")
		b.releaseLocked()
		return err
	case "abort", "stop":
		// A question that waits would keep the turn from ending; it is
		// withdrawn first. On stop the machine is stopped next.
		for id := range b.waiting {
			_ = b.toPi(map[string]any{"type": "extension_ui_response", "id": id, "cancelled": true})
		}
		b.waiting = map[string]bool{}
		return b.command(map[string]any{"type": "abort"}, "abort")
	case "answer":
		if !b.waiting[msg.ID] {
			return nil // not a question pi waits on (any more)
		}
		delete(b.waiting, msg.ID)
		return b.toPi(map[string]any{"type": "extension_ui_response", "id": msg.ID, "confirmed": msg.Approve})
	case "thinking":
		return b.command(map[string]any{"type": "set_thinking_level", "level": msg.Level}, "thinking")
	case "compact":
		c := map[string]any{"type": "compact"}
		if strings.TrimSpace(msg.Keep) != "" {
			c["customInstructions"] = msg.Keep
		}
		b.seq++
		id := "g" + itoa(b.seq)
		c["id"] = id
		b.sent[id] = "compact"
		b.compact[id] = b.ends
		return b.toPi(c)
	case "auto_compaction":
		return b.command(map[string]any{"type": "set_auto_compaction", "enabled": msg.Enabled}, "auto_compaction")
	}
	return nil
}

// prompt sends one prompt. A prompt that arrives while pi is busy waits for
// the turn to end, as pi requires it to say. b.mu is held.
func (b *Bridge) prompt(c map[string]any) error {
	if b.running || b.busy {
		c["streamingBehavior"] = "followUp"
	}
	b.busy = true
	return b.command(c, "prompt")
}

// release sends the prompts that waited for the first note, when the note
// did not come in time.
func (b *Bridge) release() {
	b.mu.Lock()
	defer b.unlock()
	if !b.closed.Load() {
		b.releaseLocked()
	}
}

func (b *Bridge) releaseLocked() {
	b.ready = true
	held := b.held
	b.held = nil
	for _, c := range held {
		_ = b.prompt(c)
	}
}

// command sends pi one command with an identifier of its own, and notes
// what it was so that a refusal can be reported. b.mu is held.
func (b *Bridge) command(c map[string]any, kind string) error {
	b.seq++
	id := "g" + itoa(b.seq)
	c["id"] = id
	b.sent[id] = kind
	return b.toPi(c)
}

func (b *Bridge) toPi(c map[string]any) error {
	line, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = b.agent.Write(append(line, '\n'))
	return err
}

// environmentFacts are the settings in the shape environment.ts takes.
func environmentFacts(s guest.Settings) map[string]any {
	network := map[string]string{"sealed": "model-only", "gated": "gated", "open": "open", "unrestricted": "unrestricted"}[s.Network]
	if network == "" {
		network = "model-only"
	}
	facts := map[string]any{"network": network, "approvals": s.Approvals}
	if s.Place == "host" {
		// An agent on the host has no network policy at all, whatever is kept.
		facts["place"], facts["network"] = "host", "unrestricted"
	}
	if network == "gated" {
		facts["hosts"] = append([]string{}, s.Allow...)
		facts["registries"] = s.Registries
	}
	ws := map[string]any{"mode": "copy", "folder": nil}
	if s.Workspace == "mount" {
		ws["mode"] = "mount"
	}
	if s.Folder != "" {
		ws["folder"] = s.Folder
	}
	if s.Place == "host" {
		ws["mode"], ws["path"] = "live", s.Path
	}
	facts["workspace"] = ws
	if s.Model != "" {
		facts["model"] = map[string]any{"id": s.Model}
	}
	if s.AutoCompaction != nil {
		facts["autoCompaction"] = *s.AutoCompaction
	}
	if s.Until != "" {
		facts["until"] = s.Until
	}
	return facts
}

// ---- what pi prints ----

// translate reads pi's output until it ends.
func (b *Bridge) translate() {
	defer b.outW.Close()
	defer b.stopTicking()
	// What pi starts with: whether it compacts by itself, and the size of
	// its model's context.
	b.outMu.Lock()
	b.write(map[string]any{"type": "state", "state": "idle"})
	b.outMu.Unlock()
	b.mu.Lock()
	_ = b.command(map[string]any{"type": "get_state"}, "get_state")
	b.unlock()
	r := bufio.NewReaderSize(b.agent.Stdout(), 64<<10)
	for {
		line, err := readLine(r, maxLine)
		if err != nil {
			return
		}
		if len(line) == 0 {
			continue
		}
		b.mu.Lock()
		b.record(line)
		b.unlock()
	}
}

// piMessage is the part of a message of pi's that the Bridge reads.
type piMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	Error      string          `json:"errorMessage"`
	StopReason string          `json:"stopReason"`
	Usage      *struct {
		Input       int64 `json:"input"`
		Output      int64 `json:"output"`
		CacheRead   int64 `json:"cacheRead"`
		CacheWrite  int64 `json:"cacheWrite"`
		TotalTokens int64 `json:"totalTokens"`
		Reasoning   int64 `json:"reasoning"`
	} `json:"usage"`
}

type piPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// parts returns the content of a message as parts. pi writes a user's
// message as a bare string and others as a list.
func (m piMessage) parts() []piPart {
	var list []piPart
	if json.Unmarshal(m.Content, &list) == nil {
		return list
	}
	var text string
	if json.Unmarshal(m.Content, &text) == nil {
		return []piPart{{Type: "text", Text: text}}
	}
	return nil
}

// record handles one line of pi's output. b.mu is held.
func (b *Bridge) record(line []byte) {
	// Two passes, because "message" is an object in some records and text
	// in others.
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &head) != nil {
		return
	}
	now := time.Now()
	switch head.Type {
	case "agent_start":
		b.running, b.busy = true, false
		b.turn = turnCount{start: now}
		b.writing = 0
		b.emit(map[string]any{"type": "state", "state": "working"})
		b.activity("thinking")
	case "turn_start":
		// pi starts a turn of its own for each model call it makes.
		b.callAt = now
	case "message_start":
		b.firstAt = time.Time{}
	case "message_update":
		var rec struct {
			Event struct {
				Type    string `json:"type"`
				Index   int    `json:"contentIndex"`
				Delta   string `json:"delta"`
				Content string `json:"content"`
			} `json:"assistantMessageEvent"`
		}
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		ev := rec.Event
		if b.firstAt.IsZero() && strings.HasSuffix(ev.Type, "_delta") {
			b.firstAt = now
		}
		switch {
		case ev.Type == "thinking_start" || ev.Type == "thinking_delta":
			if b.think != nil && b.think.index != ev.Index {
				b.endThinking(now, "")
			}
			if b.think == nil {
				b.think = &stretch{index: ev.Index, start: now}
			}
			if ev.Type == "thinking_delta" {
				b.think.add(ev.Delta)
				b.think.tokens++
				b.queue = append(b.queue, outItem{kind: "thinking", text: ev.Delta, tokens: b.think.tokens})
			}
		case ev.Type == "thinking_end":
			if b.think != nil && b.think.index == ev.Index {
				b.endThinking(now, ev.Content)
			}
		case strings.HasPrefix(ev.Type, "text_") || strings.HasPrefix(ev.Type, "toolcall_"):
			// pi closes every block only when the whole reply is written,
			// so thinking is over as soon as the answer or a tool call
			// begins.
			if b.think != nil {
				b.endThinking(now, "")
			}
			if ev.Type == "text_delta" {
				b.delta("text", ev.Delta)
			}
		}
		if strings.HasSuffix(ev.Type, "_delta") {
			b.writing++
			b.passUsage(now, false)
		}
	case "message_end":
		var rec struct {
			Message piMessage `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		m := rec.Message
		if m.Role != "assistant" {
			// A message joined the context: the user's, a tool's result, a
			// note. The model server counts it in the next call.
			b.added = sum(b.added, estimateTokens(m.parts()))
			b.passUsage(now, true)
			return
		}
		b.endThinking(now, "") // an interrupted reply ends without closing its thinking
		var parts []string
		for _, c := range m.parts() {
			if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}
		}
		if m.Error != "" && m.StopReason != "aborted" {
			parts = append(parts, "[the model call failed: "+m.Error+"]")
		}
		if len(parts) > 0 {
			text, cut := fit(strings.Join(parts, "\n"), maxText)
			msg := map[string]any{"type": "message", "text": text}
			if cut {
				msg["truncated"] = true
			}
			b.emit(msg)
		}
		counted := false
		if u := m.Usage; u != nil {
			b.turn.input += u.Input
			b.turn.output += u.Output
			b.turn.cached += u.CacheRead
			ctx := u.TotalTokens
			if ctx <= 0 {
				ctx = u.Input + u.CacheRead + u.CacheWrite + u.Output
			}
			if ctx > 0 {
				b.turn.context, counted = ctx, true
			}
			b.turn.reasoning += u.Reasoning
			if !b.firstAt.IsZero() && u.Output > 0 {
				b.turn.written += u.Output
				b.turn.writeTime += max(now.Sub(b.firstAt), 50*time.Millisecond)
			}
			// Too short a prompt says more about the trip than the speed.
			if !b.firstAt.IsZero() && !b.callAt.IsZero() && b.firstAt.After(b.callAt) && u.Input >= minReadTokens {
				b.turn.read += u.Input
				b.turn.readTime += b.firstAt.Sub(b.callAt)
			}
		}
		b.callAt = time.Time{}
		if counted {
			b.added = 0 // the count holds everything up to this reply
		} else {
			// A reply without a count (stopped, failed) may be in the
			// context all the same.
			b.added = sum(b.added, b.writing)
		}
		b.writing = 0
		b.passUsage(now, true)
	case "entry_appended":
		// What Groundstop's kit did to a tool call or a turn (package piext,
		// kit.ts) arrives as an entry pi adds to the conversation. The user
		// is shown it, as a note of the adapter's. Other entries are pi's own
		// bookkeeping.
		var rec struct {
			Entry struct {
				Type       string `json:"type"`
				CustomType string `json:"customType"`
				Content    string `json:"content"`
			} `json:"entry"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Entry.Type != "custom_message" || rec.Entry.CustomType != kitEntry {
			return
		}
		text, _ := fit(strings.TrimSpace(strings.TrimPrefix(rec.Entry.Content, "[Groundstop]")), 2000)
		if text != "" {
			b.emit(map[string]any{"type": "message", "text": KitNotePrefix + text + "]"})
		}
	case "tool_execution_start":
		var rec struct {
			ToolName string          `json:"toolName"`
			Args     json.RawMessage `json:"args"`
		}
		if json.Unmarshal(line, &rec) == nil && rec.ToolName != "" {
			b.turn.tools++
			input, _ := fit(string(rec.Args), maxText)
			b.emit(map[string]any{"type": "tool", "name": rec.ToolName, "input": input})
			b.activity(rec.ToolName + " " + argument(rec.Args))
		}
	case "tool_execution_end":
		var rec struct {
			ToolName   string `json:"toolName"`
			IsError    bool   `json:"isError"`
			DurationMS int64  `json:"durationMs"`
			Result     struct {
				Content []piPart `json:"content"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.ToolName == "" {
			return
		}
		var out []string
		for _, c := range rec.Result.Content {
			if c.Type == "text" {
				out = append(out, c.Text)
			}
		}
		output, cut := fit(strings.Join(out, "\n"), guest.MaxToolOutputBytes)
		msg := map[string]any{"type": "tool_result", "name": rec.ToolName, "ok": !rec.IsError, "output": output}
		if rec.DurationMS > 0 {
			msg["ms"] = rec.DurationMS
		}
		if cut {
			msg["truncated"] = true
		}
		b.emit(msg)
		b.activity("thinking")
	case "extension_ui_request":
		var rec struct {
			ID      string `json:"id"`
			Method  string `json:"method"`
			Title   string `json:"title"`
			Message string `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.ID == "" {
			return
		}
		switch rec.Method {
		case "confirm":
			// An approval prompt is a courtesy of the agent, not a control
			// (SPEC 9): the agent is root in the guest and the sandbox is
			// the boundary. The supervisor answers it, at once or when the
			// user does.
			if len(b.waiting) >= maxPending {
				_ = b.toPi(map[string]any{"type": "extension_ui_response", "id": rec.ID, "confirmed": false})
				return
			}
			b.waiting[rec.ID] = true
			prompt, _ := fit(strings.TrimSpace(rec.Title+" "+rec.Message), maxText)
			b.emit(map[string]any{"type": "approval", "id": rec.ID, "prompt": prompt})
		case "select", "input", "editor":
			// Questions Groundstop does not ask the user are dismissed, so
			// the agent does not wait on them for ever.
			_ = b.toPi(map[string]any{"type": "extension_ui_response", "id": rec.ID, "cancelled": true})
		}
	case "compaction_start":
		b.activity("compacting its context")
	case "compaction_end":
		b.ends++
		var rec struct {
			Reason string `json:"reason"`
			Result *struct {
				Summary      string `json:"summary"`
				TokensBefore int64  `json:"tokensBefore"`
				TokensAfter  int64  `json:"estimatedTokensAfter"`
			} `json:"result"`
			Aborted bool   `json:"aborted"`
			Error   string `json:"errorMessage"`
		}
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		msg := map[string]any{"type": "compaction", "reason": "auto", "ok": rec.Result != nil && !rec.Aborted}
		if rec.Reason == "manual" {
			msg["reason"] = "user"
		}
		if r := rec.Result; r != nil {
			summary, cut := fit(r.Summary, maxText)
			msg["tokens_before"], msg["tokens_after"], msg["summary"] = nonNegative(r.TokensBefore), nonNegative(r.TokensAfter), summary
			if cut {
				msg["truncated"] = true
			}
		}
		if rec.Error != "" || rec.Aborted {
			errText := rec.Error
			if errText == "" {
				errText = "the compaction was stopped"
			}
			msg["error"], _ = fit(errText, 1024)
		}
		b.emit(msg)
		if rec.Result != nil && !rec.Aborted {
			// pi's own figure for what is left is the context now; the turn's
			// last count is from before.
			b.added, b.turn.context = 0, 0
		}
		if b.running {
			b.activity("thinking")
		} else {
			b.activity("")
		}
	case "agent_settled":
		var rec struct {
			Aborted bool `json:"aborted"`
		}
		_ = json.Unmarshal(line, &rec)
		b.endThinking(now, "")
		b.writing = 0
		msg := b.turn.fields(b.window)
		msg["type"] = "turn"
		msg["ms"] = int64(0)
		if !b.turn.start.IsZero() {
			msg["ms"] = now.Sub(b.turn.start).Milliseconds()
		}
		if rec.Aborted {
			msg["aborted"] = true
		}
		b.emit(msg)
		b.running, b.busy = false, false
		// Questions left over belong to a turn that is over.
		b.waiting = map[string]bool{}
		b.emit(map[string]any{"type": "state", "state": "idle"})
		b.activity("")
	case "response":
		b.response(line)
	}
}

// response handles pi's answer to one of the Bridge's commands. b.mu is held.
func (b *Bridge) response(line []byte) {
	var rec struct {
		ID      string `json:"id"`
		Command string `json:"command"`
		Success *bool  `json:"success"`
		Error   string `json:"error"`
		Data    struct {
			AutoCompaction *bool `json:"autoCompactionEnabled"`
			Model          *struct {
				ContextWindow int64 `json:"contextWindow"`
			} `json:"model"`
		} `json:"data"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Success == nil {
		return
	}
	kind, mine := b.sent[rec.ID]
	delete(b.sent, rec.ID)
	if !mine {
		kind = rec.Command
	}
	if *rec.Success {
		if kind == "get_state" {
			if rec.Data.AutoCompaction != nil {
				b.emit(map[string]any{"type": "auto_compaction", "enabled": *rec.Data.AutoCompaction})
			}
			if m := rec.Data.Model; m != nil && m.ContextWindow > 0 {
				b.window = m.ContextWindow
			}
		}
		delete(b.compact, rec.ID)
		return
	}
	reason, _ := fit(rec.Error, 1024)
	switch kind {
	case "prompt":
		b.busy = false
		b.emit(map[string]any{"type": "message", "text": "[pi did not take the message: " + reason + "]"})
	case "compact":
		// A compaction that started has already reported how it ended.
		if ends, ok := b.compact[rec.ID]; ok && ends == b.ends {
			b.emit(map[string]any{"type": "compaction", "reason": "user", "ok": false, "error": reason})
		}
		delete(b.compact, rec.ID)
	case "thinking":
		b.emit(map[string]any{"type": "message", "text": "[pi did not change its thinking level: " + reason + "]"})
	case "tell":
		b.emit(map[string]any{"type": "message", "text": "[pi did not take Groundstop's note about the sandbox: " + reason + "]"})
	case "get_state", "abort":
		// Nothing to show: the state stays as the agent last said.
	default:
		b.emit(map[string]any{"type": "message", "text": "[pi refused a command: " + reason + "]"})
	}
}

// endThinking closes the stretch of thinking being written and passes it
// on. content, when pi gives it, is the stretch's whole text. b.mu is held.
func (b *Bridge) endThinking(now time.Time, content string) {
	t := b.think
	if t == nil {
		return
	}
	b.think = nil
	text, cut := t.text.String(), t.cut
	if content != "" {
		text, cut = fit(content, guest.MaxThinkingBytes)
	}
	ms := now.Sub(t.start).Milliseconds()
	b.turn.thinkingMS += ms
	b.turn.thought += t.tokens
	if strings.TrimSpace(text) == "" {
		return
	}
	text, cut2 := fit(text, guest.MaxThinkingBytes)
	msg := map[string]any{"type": "thinking", "text": text, "ms": ms}
	if t.tokens > 0 {
		msg["tokens"] = t.tokens
	}
	if cut || cut2 {
		msg["truncated"] = true
	}
	b.emit(msg)
}

func (t *stretch) add(s string) {
	if t.cut {
		return
	}
	if room := guest.MaxThinkingBytes - t.text.Len(); len(s) > room {
		s, _ = cut(s, room)
		t.cut = true
	}
	t.text.WriteString(s)
}

// fields are the counts of a turn so far as the guest protocol words them,
// for "turn" at its end and for "usage" while it runs.
func (t turnCount) fields(window int64) map[string]any {
	msg := map[string]any{
		"input_tokens": t.input, "output_tokens": t.output, "cached_tokens": t.cached,
		"context_tokens": t.context, "context_window": window,
		"tool_calls": t.tools, "thinking_ms": t.thinkingMS,
	}
	reasoning := t.reasoning
	if reasoning == 0 {
		reasoning = t.thought
	}
	if reasoning > 0 {
		msg["reasoning_tokens"] = reasoning
	}
	if s := perSecond(t.written, t.writeTime); s > 0 {
		msg["output_per_second"] = s
	}
	// The thinking's own speed, from the tokens counted as it was written.
	if s := perSecond(t.thought, time.Duration(t.thinkingMS)*time.Millisecond); s > 0 && t.thinkingMS >= 200 {
		msg["reasoning_per_second"] = s
	}
	if s := perSecond(t.read, t.readTime); s > 0 {
		msg["prompt_per_second"] = s
	}
	return msg
}

// passUsage passes on what the running turn has used so far, with the
// estimate of the context beyond the model server's last count. While the
// model writes it does so at most every usageEvery; force is for a moment
// that changed the counts. b.mu is held.
func (b *Bridge) passUsage(now time.Time, force bool) {
	if !b.running || (!force && now.Sub(b.usageAt) < usageEvery) {
		return
	}
	b.usageAt = now
	msg := b.turn.fields(b.window)
	msg["type"] = "usage"
	msg["context_added"] = sum(b.added, b.writing)
	msg["writing"] = b.writing
	b.emit(msg)
}

// estimateTokens guesses the tokens of a message's content, as pi does.
func estimateTokens(parts []piPart) int64 {
	var chars, n int64
	for _, p := range parts {
		switch p.Type {
		case "text":
			chars += int64(utf8.RuneCountInString(p.Text))
		case "image":
			n += imageTokens
		}
	}
	return n + (chars+charsPerToken-1)/charsPerToken
}

// sum adds two counts without overflowing.
func sum(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// activity passes on what the agent is doing, when that changed. b.mu is
// held.
func (b *Bridge) activity(text string) {
	text, _ = cut(text, 120)
	if text == b.doing {
		return
	}
	b.doing = text
	b.emit(map[string]any{"type": "activity", "text": text})
}

// argument is the part of a tool's arguments that says what it acts on.
func argument(args json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(args, &fields) == nil {
		for _, key := range []string{"command", "path", "url", "pattern"} {
			if s, ok := fields[key].(string); ok {
				return strings.Join(strings.Fields(s), " ")
			}
		}
	}
	return strings.Join(strings.Fields(string(args)), " ")
}

// ---- to the supervisor ----

// outItem is something for the supervisor: a message, or (msg nil) a delta.
type outItem struct {
	msg        map[string]any
	kind, text string
	tokens     int64
}

// emit queues one guest-protocol line for the supervisor. b.mu is held:
// what was queued is written after it is let go, by deliver, so that a
// supervisor slow to read never keeps commands from reaching pi.
func (b *Bridge) emit(msg map[string]any) { b.queue = append(b.queue, outItem{msg: msg}) }

// delta queues text pi is writing for the next pass. b.mu is held.
func (b *Bridge) delta(kind, text string) {
	if text != "" {
		b.queue = append(b.queue, outItem{kind: kind, text: text})
	}
}

// unlock lets b.mu go and writes what was queued while it was held.
func (b *Bridge) unlock() {
	items := b.queue
	b.queue = nil
	b.mu.Unlock()
	if len(items) == 0 {
		return
	}
	b.outMu.Lock()
	defer b.outMu.Unlock()
	for _, it := range items {
		if it.msg != nil {
			b.write(it.msg)
		} else {
			b.keepDelta(it.kind, it.text, it.tokens)
		}
	}
}

// write writes one line for the supervisor, after the deltas that wait, so
// the supervisor sees things in the order pi wrote them. b.outMu is held.
func (b *Bridge) write(msg map[string]any) {
	line, err := json.Marshal(msg)
	if err != nil {
		return
	}
	b.flushLocked()
	_, _ = b.outW.Write(append(line, '\n'))
}

// keepDelta keeps text for the next pass. b.outMu is held.
func (b *Bridge) keepDelta(kind, text string, tokens int64) {
	buf := &b.text
	if kind == "thinking" {
		buf = &b.thinking
		b.thinkN = tokens
	}
	if room := maxDelta - buf.Len(); room > 0 {
		text, _ = cut(text, room)
		buf.WriteString(text)
	}
}

func (b *Bridge) stopTicking() { b.stopOnce.Do(func() { close(b.stopTick) }) }

// tick passes the deltas on every deltaEvery.
func (b *Bridge) tick() {
	t := time.NewTicker(deltaEvery)
	defer t.Stop()
	for {
		select {
		case <-b.stopTick:
			return
		case <-t.C:
			b.outMu.Lock()
			b.flushLocked()
			b.outMu.Unlock()
		}
	}
}

func (b *Bridge) flushLocked() {
	for _, d := range []struct {
		kind string
		buf  *strings.Builder
	}{{"thinking", &b.thinking}, {"text", &b.text}} {
		if d.buf.Len() == 0 {
			continue
		}
		text, _ := fit(d.buf.String(), maxDelta)
		d.buf.Reset()
		msg := map[string]any{"type": "delta", "kind": d.kind, "text": text}
		if d.kind == "thinking" && b.thinkN > 0 {
			msg["tokens"] = b.thinkN
		}
		line, err := json.Marshal(msg)
		if err == nil {
			_, _ = b.outW.Write(append(line, '\n'))
		}
	}
}

// ---- helpers ----

// minReadTokens is the least prompt, not counting what the server had
// cached, whose reading is timed.
const minReadTokens = 64

// perSecond is n tokens over d, to a tenth, or 0 when there is nothing to
// measure.
func perSecond(n int64, d time.Duration) float64 {
	if n <= 0 || d <= 0 {
		return 0
	}
	s := float64(n) / d.Seconds()
	if s > 1e6 {
		return 0
	}
	return math.Round(s*10) / 10
}

// cut cuts s to at most max bytes without splitting a character.
func cut(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	if max < 0 {
		max = 0
	}
	n := max
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

// fit cuts s to at most max bytes, and further until it is short enough as
// JSON to stay within a line of the guest protocol.
func fit(s string, max int) (string, bool) {
	s = strings.ToValidUTF8(s, "�")
	s, cutOnce := cut(s, max)
	for {
		enc, _ := json.Marshal(s)
		if len(enc) <= lineBudget-1024 {
			return s, cutOnce
		}
		s, _ = cut(s, len(s)/2)
		cutOnce = true
	}
}

func nonNegative(n int64) int64 {
	if n < 0 {
		return 0
	}
	return n
}

// readLine reads one line of at most max bytes. A longer line is read to
// its end and returned empty, so one oversized record costs no memory and
// does not break the ones after it.
func readLine(r *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	skipping := false
	for {
		part, err := r.ReadSlice('\n')
		if !skipping {
			if len(line)+len(part) > max {
				skipping, line = true, nil
			} else {
				line = append(line, part...)
			}
		}
		switch {
		case err == nil:
			return bytes.TrimRight(line, "\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
