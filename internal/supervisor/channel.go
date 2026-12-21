package supervisor

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/store"
)

// The agent channel: what the user can ask of the agent beyond a message
// (its thinking level, an answer to its question, a compaction, an end to
// its turn), and what the agent reports beyond its messages (what it used,
// its text as it writes it).

// Event types of the agent channel (docs/API.md). Like every event type,
// they are the host's constants; a guest cannot introduce one.
const (
	typeAgentThinking    = "agent.thinking"
	typeAgentToolResult  = "agent.tool.result"
	typeApprovalAnswered = "approval.answered"
	typeAgentTurn        = "agent.turn"
	typeAgentCompaction  = "agent.compaction"
	typeAgentTold        = "agent.told"
	typeAgentSettings    = "agent.settings"
)

// The channel's routes on the control socket.
const (
	routeChannelMessage = "/channel/message"
	routeAbort          = "/channel/abort"
	routeThinking       = "/channel/thinking"
	routeApprovalMode   = "/channel/approval-mode"
	routeAnswer         = "/channel/answer"
	routeCompact        = "/channel/compact"
	routeAutoCompaction = "/channel/auto-compaction"
	routeLive           = "/channel/live"
)

// ReservedPrefix starts the commands of Groundstop's own extension in the
// guest, through which the host tells the model about its sandbox. A user's
// message may not start with it (SPEC 9.1).
const ReservedPrefix = "/groundstop-"

const (
	// maxImagesBody bounds a message with its images, base64 and all.
	maxImagesBody = maxMessage + guest.MaxImages*(guest.MaxImageBytes*4/3+1024)
	// maxKeep bounds what a compaction is asked to keep.
	maxKeep = 4 << 10
	// maxWaiting bounds the questions that wait for the user. More are
	// answered no.
	maxWaiting = 16
	// boundApprovals is the bound reported when that happens.
	boundApprovals = "approvals_waiting"
)

// agentChannel is what the channel keeps for one supervisor. Its fields are
// guarded by the supervisor's mu, except live, which has its own lock.
type agentChannel struct {
	questions    map[string]string // the questions that wait: host id to the guest's id
	workingSince time.Time         // when the agent last began a turn
	abortAsked   bool              // the user asked to end the running turn
	// counted is what the turn under way has added to the usage so far.
	// The agent reports the whole turn so far again and again; each report
	// adds only what grew, and the end of the turn what is left.
	counted guest.Turn
	// added and writing are the agent's estimate of the context beyond its
	// last count, and the tokens of the reply being written. They are
	// shown live and never kept.
	added, writing int64
	live           *hub
	toldOnce       sync.Once
}

// channels holds each supervisor's channel. The supervisor's own fields
// belong to supervisor.go; a process has one supervisor, tests several.
var channels sync.Map

func (s *Supervisor) ch() *agentChannel {
	v, _ := channels.Load(s)
	return v.(*agentChannel)
}

// registerChannel adds the channel's routes to the control socket.
func (s *Supervisor) registerChannel() {
	c := &agentChannel{questions: map[string]string{}, live: newHub()}
	channels.Store(s, c)
	s.handle(routeChannelMessage, post(s.handleChannelMessage))
	s.handle(routeAbort, post(s.handleAbort))
	s.handle(routeThinking, post(s.handleThinking))
	s.handle(routeApprovalMode, post(s.handleApprovalMode))
	s.handle(routeAnswer, post(s.handleAnswer))
	s.handle(routeCompact, post(s.handleCompact))
	s.handle(routeAutoCompaction, post(s.handleAutoCompaction))
	s.handle(routeLive, s.handleLive)
	// Before its first turn the agent hears where it runs (SPEC 9.1). Its
	// first claim says it is up.
	s.whenAgentState(func(string) {
		c.toldOnce.Do(func() {
			for i := 0; i < 250; i++ {
				if _, _, ok := s.running(); ok {
					s.tellAgent(settingsNote(s.settings()))
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	})
}

// tellAgent gives the agent a note about its sandbox, such as a change of
// its network policy (SPEC 9.1). It reports whether the note was handed over.
// The note goes with the sandbox's settings as they are now, so it must be
// called after the state holds the change. For pi the extension in the guest
// words what the model reads from those settings, and holds it while the
// agent is idle.
func (s *Supervisor) tellAgent(note string) bool {
	_, w, ok := s.running()
	if !ok || note == "" {
		return false
	}
	if !s.trySend(w, guest.Tell{Type: "tell", Text: note, Settings: s.settings()}) {
		return false
	}
	s.record(typeAgentTold, map[string]any{"text": note}, nil)
	return true
}

// settings are the sandbox's settings as the host keeps them.
func (s *Supervisor) settings() guest.Settings {
	s.mu.Lock()
	st := guest.Settings{Approvals: s.state.ApprovalMode, Workspace: s.spec.Workspace.Mode}
	if n := s.state.Net; n != nil {
		st.Network, st.Allow, st.Registries = n.Mode, append([]string{}, n.Allow...), n.Registries
	}
	if a := s.state.AutoCompaction; a != nil {
		v := *a
		st.AutoCompaction = &v
	}
	s.mu.Unlock()
	if src := s.spec.Workspace.Source; src != "" {
		st.Folder = filepath.Base(src)
	}
	if m, _ := s.model(); m != nil {
		st.Model = m.ID
	}
	st.Until = s.spec.Agent.Until
	if s.onHost {
		st.Place, st.Path, st.Workspace, st.Network = "host", s.spec.Workspace.Source, "live", store.NetUnrestricted
		st.Allow, st.Registries = nil, false
	}
	return st
}

// settingsNote is the host's words for the settings, as recorded.
func settingsNote(st guest.Settings) string {
	network := st.Network
	if network == "gated" {
		reach := []string{}
		if len(st.Allow) > 0 {
			reach = append(reach, strings.Join(st.Allow, ", "))
		}
		if st.Registries {
			reach = append(reach, "package registries for downloads")
		}
		if len(reach) == 0 {
			reach = append(reach, "the model only")
		}
		network += " (" + strings.Join(reach, "; ") + ")"
	}
	return fmt.Sprintf("Sandbox settings: network %s; approvals %s.", network, st.Approvals)
}

// trySend queues a message for the guest and reports whether it was
// queued. A guest that does not read is recorded as send does.
func (s *Supervisor) trySend(w *guest.Writer, msg any) bool {
	err := w.Send(msg)
	if errors.Is(err, guest.ErrNotReading) {
		s.record(event.TypeLimitHit, map[string]any{
			"bound": guest.BoundSendQueue, "count": 1, "limit": s.meta.Limits.Normalized().SendQueue,
		}, nil)
	}
	return err == nil
}

// ---- the routes ----

func post(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "this route takes POST", http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}
}

// decode reads a request body of at most limit bytes. It answers the
// request itself when the body is not good.
func decode(w http.ResponseWriter, r *http.Request, limit int64, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "the request is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "the request body is not valid: "+err.Error(), http.StatusBadRequest)
		}
		return false
	}
	return true
}

var errNotRunning = "the machine is not running"

func (s *Supervisor) handleChannelMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text   string        `json:"text"`
		Images []guest.Image `json:"images"`
	}
	if !decode(w, r, maxImagesBody, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" || !utf8.ValidString(body.Text) || len(body.Text) > maxMessage {
		http.Error(w, "a message needs text, of at most 1 MiB", http.StatusBadRequest)
		return
	}
	if strings.HasPrefix(strings.TrimSpace(body.Text), ReservedPrefix) {
		http.Error(w, "a message may not start with "+ReservedPrefix+": those commands are Groundstop's own", http.StatusBadRequest)
		return
	}
	if err := guest.CheckImages(body.Images); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, guest.ErrImageTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, err.Error(), status)
		return
	}
	_, wr, ok := s.running()
	if !ok {
		http.Error(w, errNotRunning, http.StatusConflict)
		return
	}
	host := map[string]any{"text": body.Text}
	if n := len(body.Images); n > 0 {
		host["images"] = n
	}
	s.record(event.TypeUserMessage, host, nil)
	s.send(wr, guest.Message{Type: "message", Text: body.Text, Images: body.Images})
	w.WriteHeader(http.StatusAccepted)
}

func (s *Supervisor) handleAbort(w http.ResponseWriter, r *http.Request) {
	_, wr, ok := s.running()
	if !ok {
		http.Error(w, errNotRunning, http.StatusConflict)
		return
	}
	s.mu.Lock()
	// The questions that wait are answered no: the turn they belong to ends.
	// A copy is walked: answering one takes it out of the list.
	for _, a := range slices.Clone(s.state.Approvals) {
		s.answerLocked(wr, a.ID, false, "user")
	}
	s.ch().abortAsked = true
	s.mu.Unlock()
	s.send(wr, guest.Abort{Type: "abort"})
	w.WriteHeader(http.StatusAccepted)
}

func (s *Supervisor) handleThinking(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Level string `json:"level"`
	}
	if !decode(w, r, 4<<10, &body) {
		return
	}
	if !slices.Contains(store.ThinkingLevels, body.Level) {
		http.Error(w, "the level must be one of: "+strings.Join(store.ThinkingLevels, ", "), http.StatusBadRequest)
		return
	}
	s.update(func(st *store.State) { st.Thinking = body.Level })
	s.record(typeAgentSettings, map[string]any{"thinking": body.Level}, nil)
	// The level is kept for the next start too. A running agent takes it at
	// once, and reads the whole conversation again on its next call.
	if _, wr, ok := s.running(); ok {
		s.send(wr, guest.Thinking{Type: "thinking", Level: body.Level})
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Supervisor) handleApprovalMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, 4<<10, &body) {
		return
	}
	if body.Mode != store.ApprovalAuto && body.Mode != store.ApprovalAsk {
		http.Error(w, "the mode must be auto or ask", http.StatusBadRequest)
		return
	}
	_, wr, running := s.running()
	s.mu.Lock()
	changed := s.state.ApprovalMode != body.Mode
	s.state.ApprovalMode = body.Mode
	s.dirty = true
	s.record(typeAgentSettings, map[string]any{"approval_mode": body.Mode}, nil)
	if body.Mode == store.ApprovalAuto && running {
		for _, a := range slices.Clone(s.state.Approvals) {
			s.answerLocked(wr, a.ID, true, "auto")
		}
	}
	s.mu.Unlock()
	if changed && running {
		note := "The user changed approvals to auto: commands run without waiting for the user's approval."
		if body.Mode == store.ApprovalAsk {
			note = "The user changed approvals to ask: commands the sandbox flags wait until the user approves them."
		}
		s.tellAgent(note)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Supervisor) handleAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Approve *bool  `json:"approve"`
	}
	if !decode(w, r, 4<<10, &body) {
		return
	}
	if body.Approve == nil {
		http.Error(w, "an answer needs approve: true or false", http.StatusBadRequest)
		return
	}
	_, wr, ok := s.running()
	if !ok {
		http.Error(w, errNotRunning, http.StatusConflict)
		return
	}
	s.mu.Lock()
	found := s.answerLocked(wr, body.ID, *body.Approve, "user")
	s.mu.Unlock()
	if !found {
		http.Error(w, "no such question waits", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// answerLocked answers one question that waits, by the host's identifier,
// and records it. It reports whether such a question waited. s.mu is held.
func (s *Supervisor) answerLocked(wr *guest.Writer, hostID string, approve bool, by string) bool {
	c := s.ch()
	guestID, ok := c.questions[hostID]
	if !ok {
		return false
	}
	delete(c.questions, hostID)
	s.state.Approvals = slices.DeleteFunc(s.state.Approvals, func(a store.Approval) bool { return a.ID == hostID })
	if len(s.state.Approvals) == 0 {
		s.state.Approvals = nil
	}
	s.dirty = true
	s.send(wr, guest.Answer{Type: "answer", ID: guestID, Approve: approve})
	s.record(typeApprovalAnswered, map[string]any{"approve": approve, "by": by, "approval": hostID}, map[string]any{"id": guestID})
	// With nothing left to wait on, the agent is back at work.
	if len(c.questions) == 0 && s.state.StateSource == store.SourceAgent && s.state.State == "waiting" && !s.closed {
		s.claimLocked("working")
	}
	return true
}

func (s *Supervisor) handleCompact(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keep string `json:"keep"`
	}
	if !decode(w, r, 2*maxKeep, &body) {
		return
	}
	if len(body.Keep) > maxKeep || !utf8.ValidString(body.Keep) {
		http.Error(w, "keep is text of at most 4 KiB", http.StatusBadRequest)
		return
	}
	_, wr, ok := s.running()
	if !ok {
		http.Error(w, errNotRunning, http.StatusConflict)
		return
	}
	s.send(wr, guest.Compact{Type: "compact", Keep: body.Keep})
	w.WriteHeader(http.StatusAccepted)
}

func (s *Supervisor) handleAutoCompaction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, 4<<10, &body) {
		return
	}
	if body.Enabled == nil {
		http.Error(w, "enabled must be true or false", http.StatusBadRequest)
		return
	}
	on := *body.Enabled
	s.update(func(st *store.State) { st.AutoCompaction = &on })
	s.record(typeAgentSettings, map[string]any{"auto_compaction": on}, nil)
	if _, wr, ok := s.running(); ok {
		s.send(wr, guest.AutoCompaction{Type: "auto_compaction", Enabled: on})
	}
	w.WriteHeader(http.StatusOK)
}

// handleLive streams what the agent is writing, as server-sent events. A
// subscriber that does not keep up loses deltas and gets a snapshot again;
// what waits for it is bounded.
func (s *Supervisor) handleLive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "this route takes GET", http.StatusMethodNotAllowed)
		return
	}
	h := s.ch().live
	// The first answer holds the usage as it stands, also before the agent
	// first reports on a turn.
	s.mu.Lock()
	s.liveUsageLocked()
	s.mu.Unlock()
	sub, ok := h.subscribe()
	if !ok {
		http.Error(w, "too many live views of this sandbox are open", http.StatusServiceUnavailable)
		return
	}
	defer h.unsubscribe(sub)
	// The control socket's deadlines are for short questions. This answer
	// lasts as long as the reader stays, and each write has its own.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	write := func(ev liveEvent) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		data, _ := json.Marshal(ev.data)
		var err error
		if ev.name == "" {
			_, err = fmt.Fprint(w, ": keep-alive\n\n")
		} else {
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, data)
		}
		return err == nil && rc.Flush() == nil
	}
	if !write(h.snapshot()) {
		return
	}
	keep := time.NewTicker(15 * time.Second)
	defer keep.Stop()
	for {
		if snap, lost := h.resync(sub); lost && !write(snap) {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		case <-keep.C:
			if !write(liveEvent{}) {
				return
			}
		case ev := <-sub.ch:
			if !write(ev) {
				return
			}
		}
	}
}

// ---- what the guest says ----

// sink receives what the guest reader let through. Everything here is a
// claim by the guest: it is recorded under the "guest" key and decides
// nothing.
type sink struct{ s *Supervisor }

func (k sink) State(state string) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.state.Machine != store.MachineRunning {
		return
	}
	c := s.ch()
	if state == "working" && len(c.questions) > 0 {
		state = "waiting" // a question still waits on the user
	}
	if state == "idle" && len(c.questions) > 0 {
		// The turn is over; its questions are moot.
		c.questions = map[string]string{}
		s.state.Approvals = nil
		s.dirty = true
	}
	if s.state.StateSource == store.SourceAgent && s.state.State == state {
		return // nothing new
	}
	s.claimLocked(state)
}

// claimLocked records a state of the agent: one it claimed, or one that
// follows from what it asked. s.mu is held.
func (s *Supervisor) claimLocked(state string) {
	c := s.ch()
	before := s.state.State
	if state == "working" && before != "working" && before != "waiting" {
		c.workingSince = time.Now()
		c.counted, c.writing = guest.Turn{}, 0 // a new turn
	}
	s.state.State, s.state.StateSource, s.state.Error = state, store.SourceAgent, ""
	s.dirty = true
	s.record(event.TypeSandboxState, map[string]any{"source": store.SourceAgent}, map[string]any{"state": state})
	s.agentStateChanged(state)
}

func (k sink) Agent(eventType string, truncated bool, guestValues map[string]any) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if eventType == event.TypeAgentApproval {
		s.questionLocked(truncated, guestValues)
		return
	}
	var host map[string]any
	if truncated {
		host = map[string]any{"truncated": true}
	}
	s.record(eventType, host, guestValues)
	if eventType == event.TypeAgentMessage {
		s.ch().live.reset()
	}
}

// questionLocked handles a question of the agent. It gets an identifier of
// the host's own: the guest's is data, never part of a path (SPEC 9).
// s.mu is held.
func (s *Supervisor) questionLocked(truncated bool, guestValues map[string]any) {
	c := s.ch()
	hostID := newQuestionID()
	host := map[string]any{"approval": hostID}
	if truncated {
		host["truncated"] = true
	}
	s.record(event.TypeAgentApproval, host, guestValues)
	guestID, _ := guestValues["id"].(string)
	prompt, _ := guestValues["prompt"].(string)
	wr := s.writer
	if wr == nil {
		return
	}
	answerNow := func(approve bool) {
		s.send(wr, guest.Answer{Type: "answer", ID: guestID, Approve: approve})
		s.record(typeApprovalAnswered, map[string]any{"approve": approve, "by": "auto", "approval": hostID}, map[string]any{"id": guestID})
	}
	if s.state.ApprovalMode != store.ApprovalAsk {
		answerNow(true)
		return
	}
	if len(c.questions) >= maxWaiting {
		answerNow(false)
		s.record(event.TypeLimitHit, map[string]any{"bound": boundApprovals, "count": 1, "limit": maxWaiting}, nil)
		return
	}
	c.questions[hostID] = guestID
	s.state.Approvals = append(s.state.Approvals, store.Approval{ID: hostID, Prompt: prompt, Asked: store.Now()})
	s.dirty = true
	if s.state.Machine == store.MachineRunning && s.state.State != "waiting" {
		s.claimLocked("waiting")
	}
}

// newQuestionID makes an identifier for a question: eight hex digits.
func newQuestionID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (k sink) Limit(bound string, count uint64, limit int) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	host := map[string]any{"bound": bound, "count": count, "channel": "guest"}
	if limit > 0 {
		host["limit"] = limit
	}
	s.record(event.TypeLimitHit, host, nil)
}

func (k sink) Thinking(t guest.ThoughtBlock) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	host := map[string]any{"ms": t.MS}
	if t.Truncated {
		host["truncated"] = true
	}
	claims := map[string]any{"text": t.Text}
	if t.Tokens > 0 {
		claims["tokens"] = t.Tokens
	}
	s.record(typeAgentThinking, host, claims)
	s.ch().live.reset()
}

func (k sink) ToolResult(r guest.ToolResult) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	host := map[string]any{"ok": r.OK, "ms": r.MS}
	if r.Truncated {
		host["truncated"] = true
	}
	s.record(typeAgentToolResult, host, map[string]any{"name": r.Name, "output": r.Output})
}

func (k sink) Turn(t guest.Turn) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	c := s.ch()
	// The length of a turn is measured here when the host saw it begin.
	ms := t.MS
	if !c.workingSince.IsZero() {
		ms = time.Since(c.workingSince).Milliseconds()
		c.workingSince = time.Time{}
	}
	host := map[string]any{"ms": ms}
	if t.Aborted || c.abortAsked {
		host["aborted"] = true
	}
	s.deadlineTurnLocked(t, t.Aborted || c.abortAsked)
	c.abortAsked = false
	claims := map[string]any{
		"input_tokens": t.InputTokens, "output_tokens": t.OutputTokens, "cached_tokens": t.CachedTokens,
		"context_tokens": t.ContextTokens, "context_window": t.ContextWindow,
	}
	for key, n := range map[string]int64{"thinking_ms": t.ThinkingMS, "reasoning_tokens": t.ReasoningTokens} {
		if n > 0 {
			claims[key] = n
		}
	}
	for key, f := range map[string]float64{
		"output_per_second": t.OutputPerSecond, "reasoning_per_second": t.ReasoningPerSecond, "prompt_per_second": t.PromptPerSecond,
	} {
		if f > 0 {
			claims[key] = f
		}
	}
	s.record(typeAgentTurn, host, claims)
	counted := c.counted.ContextTokens
	s.countLocked(t)
	if c.counted.ContextTokens != counted {
		c.added = 0 // a count made at the end holds what was guessed before it
	}
	u := s.usageLocked()
	u.Turns = add(u.Turns, 1)
	c.counted, c.writing = guest.Turn{}, 0
	s.state.Activity = ""
	s.dirty = true
	s.liveUsageLocked()
	c.live.reset()
	c.live.setActivity("")
}

func (k sink) Usage(r guest.Usage) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	c := s.ch()
	if s.countLocked(r.Turn) {
		s.dirty = true
	}
	c.added, c.writing = r.ContextAdded, r.Writing
	s.liveUsageLocked()
}

// countLocked adds to the sandbox's usage what the turn's counts so far add
// to what it already added, and reports whether the usage changed. A report
// that is lost costs nothing: the next one holds it. The context is taken
// only when the agent counted it anew, so that a report made before a
// compaction does not undo it. s.mu is held.
func (s *Supervisor) countLocked(t guest.Turn) bool {
	seen := &s.ch().counted
	u := s.usageLocked()
	was := *u
	grow := func(total, seen *int64, now int64) {
		if now > *seen {
			*total = add(*total, now-*seen)
			*seen = now
		}
	}
	grow(&u.InputTokens, &seen.InputTokens, t.InputTokens)
	grow(&u.OutputTokens, &seen.OutputTokens, t.OutputTokens)
	grow(&u.CachedTokens, &seen.CachedTokens, t.CachedTokens)
	grow(&u.ToolCalls, &seen.ToolCalls, t.ToolCalls)
	grow(&u.ThinkingMS, &seen.ThinkingMS, t.ThinkingMS)
	grow(&u.ReasoningTokens, &seen.ReasoningTokens, t.ReasoningTokens)
	if t.ContextTokens > 0 && t.ContextTokens != seen.ContextTokens {
		u.ContextTokens, seen.ContextTokens = t.ContextTokens, t.ContextTokens
	}
	if t.ContextWindow > 0 {
		u.ContextWindow = t.ContextWindow
	}
	if t.OutputPerSecond > 0 {
		u.OutputPerSecond = t.OutputPerSecond
	}
	if t.ReasoningPerSecond > 0 {
		u.ReasoningPerSecond = t.ReasoningPerSecond
	}
	if t.PromptPerSecond > 0 {
		u.PromptPerSecond = t.PromptPerSecond
	}
	return *u != was
}

// liveUsageLocked gives the live views the usage as it stands: what is
// kept, plus the agent's estimate of the context beyond its last count and
// the tokens of the reply being written. s.mu is held.
func (s *Supervisor) liveUsageLocked() {
	c := s.ch()
	if s.state.Usage == nil && c.added == 0 && c.writing == 0 {
		return
	}
	live := liveUsage{Usage: *s.usageLocked(), Estimated: c.added > 0}
	live.ContextTokens = add(live.ContextTokens, c.added)
	live.OutputTokens = add(live.OutputTokens, c.writing)
	c.live.setUsage(live)
}

func (k sink) Compaction(c guest.Compaction) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	host := map[string]any{"reason": c.Reason, "ok": c.OK}
	if c.Truncated {
		host["truncated"] = true
	}
	g := map[string]any{"tokens_before": c.TokensBefore, "tokens_after": c.TokensAfter, "summary": c.Summary}
	if c.Error != "" {
		g["error"] = c.Error
	}
	s.record(typeAgentCompaction, host, g)
	if c.OK {
		u := s.usageLocked()
		u.Compactions = add(u.Compactions, 1)
		u.ContextTokens = c.TokensAfter
		s.ch().added = 0
		s.dirty = true
		s.liveUsageLocked()
	}
}

func (k sink) AutoCompaction(enabled bool) {
	s := k.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if kept := s.state.AutoCompaction; kept != nil {
		// The sandbox's setting outlives the agent, which starts again with
		// its own default.
		if *kept != enabled && s.writer != nil {
			s.send(s.writer, guest.AutoCompaction{Type: "auto_compaction", Enabled: *kept})
		}
		return
	}
	s.state.AutoCompaction = &enabled
	s.dirty = true
}

func (k sink) Activity(text string) {
	s := k.s
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.state.Activity = text
	s.dirty = true
	s.mu.Unlock()
	s.ch().live.setActivity(text)
}

func (k sink) Delta(kind, text string, tokens int64) {
	k.s.ch().live.delta(kind, text, tokens)
}

// usageLocked returns the usage to add to, made on first use. s.mu is held.
func (s *Supervisor) usageLocked() *store.Usage {
	if s.state.Usage == nil {
		s.state.Usage = &store.Usage{}
	}
	return s.state.Usage
}

// add adds without overflowing: an agent's claims can be anything.
func add(a, b int64) int64 {
	if b > 0 && a > (1<<62)-b {
		return 1 << 62
	}
	return a + b
}

// ---- the live view ----

// Bounds of the live view.
const (
	maxLiveText     = 16 << 10 // the end of the text and of the thinking kept for a snapshot
	maxSubscribers  = 16
	subscriberQueue = 32
)

// hub passes what the agent is writing to the live views open on it. It
// keeps only the end of the piece being written; each view has a small
// queue, and a view whose queue is full loses events and is sent a
// snapshot instead.
type hub struct {
	mu       sync.Mutex
	text     string
	thinking string
	tokens   int64 // of the thinking being written, as the agent counts them
	activity string
	usage    *liveUsage
	subs     map[*subscriber]bool
}

// liveUsage is the usage the live view shows: Usage with the context and the
// output as they grow between the agent's counts. Estimated says the context
// holds an estimate of the agent's beyond what the model server counted.
type liveUsage struct {
	store.Usage
	Estimated bool `json:"estimated"`
}

type subscriber struct {
	ch   chan liveEvent
	lost bool // guarded by the hub's mu
}

// liveEvent is one event of the stream; an empty name is a keep-alive.
type liveEvent struct {
	name string
	data any
}

func newHub() *hub { return &hub{subs: map[*subscriber]bool{}} }

func (h *hub) subscribe() (*subscriber, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= maxSubscribers {
		return nil, false
	}
	sub := &subscriber{ch: make(chan liveEvent, subscriberQueue)}
	h.subs[sub] = true
	return sub, true
}

func (h *hub) unsubscribe(sub *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, sub)
}

func (h *hub) snapshot() liveEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshotLocked()
}

func (h *hub) snapshotLocked() liveEvent {
	return liveEvent{"snapshot", map[string]any{"text": h.text, "thinking": h.thinking, "thinking_tokens": h.tokens, "activity": h.activity, "usage": h.usage}}
}

// resync returns a snapshot for a view that lost events, and drops what
// waited for it, which the snapshot holds.
func (h *hub) resync(sub *subscriber) (liveEvent, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !sub.lost {
		return liveEvent{}, false
	}
	for len(sub.ch) > 0 {
		<-sub.ch
	}
	sub.lost = false
	return h.snapshotLocked(), true
}

func (h *hub) broadcastLocked(ev liveEvent) {
	for sub := range h.subs {
		select {
		case sub.ch <- ev:
		default:
			sub.lost = true
		}
	}
}

func (h *hub) delta(kind, text string, tokens int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if kind == "thinking" {
		h.thinking = tail(h.thinking+text, maxLiveText)
		if tokens > 0 {
			h.tokens = tokens
		}
		h.broadcastLocked(liveEvent{kind, map[string]any{"delta": text, "tokens": h.tokens}})
		return
	}
	h.text = tail(h.text+text, maxLiveText)
	h.broadcastLocked(liveEvent{kind, map[string]any{"delta": text}})
}

// reset says the piece being written is finished and in the event log.
func (h *hub) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.text == "" && h.thinking == "" {
		return
	}
	h.text, h.thinking, h.tokens = "", "", 0
	h.broadcastLocked(liveEvent{"reset", struct{}{}})
}

// setUsage passes on the usage, when it changed.
func (h *hub) setUsage(u liveUsage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.usage != nil && *h.usage == u {
		return
	}
	h.usage = &u
	h.broadcastLocked(liveEvent{"usage", u})
}

func (h *hub) setActivity(text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if text == h.activity {
		return
	}
	h.activity = text
	h.broadcastLocked(liveEvent{"activity", map[string]string{"text": text}})
}

// tail keeps the last max bytes of s, without splitting a character.
func tail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	n := len(s) - max
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n++
	}
	return s[n:]
}
