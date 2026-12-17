package supervisor

import (
	"fmt"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/guest"
)

// The deadline: a sandbox file's agent.until says how long the agent works.
// When the agent ends a turn before then, the host tells it to keep going.
// Models stop early on long tasks, or pass the time asleep; the model is
// told the time left, and a turn that ends early starts another.
//
// It stays quiet when the user stopped the turn (until a turn ends that was
// not stopped), when a question waits for the user, and after three
// continuations in a row in which the agent did nothing (no tool call): an
// agent that has nothing left to do is not kept talking.

const (
	// continueAfter is how long the agent must stay idle before it is told
	// to go on, so a message from the user that is under way comes first.
	continueAfter = 5 * time.Second
	// maxIdleContinues is how many continuations in a row may end without a
	// tool call before the host stops sending them.
	maxIdleContinues = 3
)

// deadline is what the feature keeps for one supervisor. Its fields are
// guarded by the supervisor's mu.
type deadline struct {
	until     time.Time // zero: no deadline
	turns     int       // turns that ended under this supervisor
	aborted   bool      // the last turn was stopped
	continued bool      // the turn under way was started by a continuation
	idle      int       // continuations in a row that ended without a tool call
	gaveUp    bool      // the agent did nothing three times; no more continuations
	timer     *time.Timer
}

var deadlines sync.Map

func (s *Supervisor) dl() *deadline {
	v, _ := deadlines.Load(s)
	return v.(*deadline)
}

// registerDeadline sets the feature up from the stored sandbox file, whose
// agent.until is a time in RFC 3339 since Resolve.
func (s *Supervisor) registerDeadline() {
	d := &deadline{}
	if at, err := time.Parse(time.RFC3339, s.spec.Agent.Until); err == nil {
		d.until = at
	}
	deadlines.Store(s, d)
	if d.until.IsZero() {
		return
	}
	s.whenAgentState(func(state string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if d.timer != nil {
			d.timer.Stop()
			d.timer = nil
		}
		if state == "idle" && s.continueDueLocked(time.Now()) {
			d.timer = time.AfterFunc(continueAfter, s.continueWork)
		}
	})
}

// deadlineTurnLocked notes the end of a turn. s.mu is held.
func (s *Supervisor) deadlineTurnLocked(t guest.Turn, aborted bool) {
	d := s.dl()
	d.turns++
	d.aborted = aborted
	switch {
	case t.ToolCalls > 0:
		d.idle = 0
	case d.continued:
		d.idle++
	}
	d.continued = false
}

// continueDueLocked says whether the agent, now idle, is to be told to go
// on. s.mu is held.
func (s *Supervisor) continueDueLocked(now time.Time) bool {
	d := s.dl()
	if d.until.IsZero() || !now.Before(d.until) || d.turns == 0 || d.aborted || d.gaveUp || s.closed {
		return false
	}
	if d.idle >= maxIdleContinues {
		d.gaveUp = true
		s.logf.Printf("deadline: the agent did nothing in %d continuations; not sending more", d.idle)
		return false
	}
	return true
}

// continueWork tells the idle agent how much time is left and to go on.
func (s *Supervisor) continueWork() {
	now := time.Now()
	s.mu.Lock()
	d := s.dl()
	d.timer = nil
	w := s.writer
	ok := w != nil && s.state.State == "idle" && s.continueDueLocked(now)
	if ok {
		d.continued = true
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	left, clock := untilWords(now, d.until)
	note := fmt.Sprintf("Keep working: %s left, until %s.", left, clock)
	text := fmt.Sprintf("[Groundstop] It is %s; %s left until %s, when this session ends. Keep working on the task: "+
		"re-read your plan and progress notes if you keep them, pick the most valuable next improvement, make it, check it, and carry on. "+
		"Do not stop to ask; make a sensible choice and note it. If you think the task is finished, review the result critically "+
		"(run it, look at it) and improve what is weakest.", now.Format("15:04"), left, clock)
	if !s.trySend(w, guest.Message{Type: "message", Text: text}) {
		s.mu.Lock()
		d.continued = false
		s.mu.Unlock()
		return
	}
	s.record(typeAgentTold, map[string]any{"text": note, "reason": "deadline"}, nil)
}

// untilWords says how long is left until at, and at as the host's clock
// shows it.
func untilWords(now, at time.Time) (left, clock string) {
	min := int(at.Sub(now).Round(time.Minute) / time.Minute)
	if min < 0 {
		min = 0
	}
	left = fmt.Sprintf("%d min", min)
	if min >= 60 {
		left = fmt.Sprintf("%d h %02d min", min/60, min%60)
	}
	clock = at.Local().Format("15:04")
	if at.Local().YearDay() != now.Local().YearDay() {
		clock = at.Local().Format("Mon 15:04")
	}
	return left, clock
}
