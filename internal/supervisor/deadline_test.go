package supervisor

import (
	"io"
	"log"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// When the agent is told to go on before its deadline, and when it is not.
func TestDeadlineContinues(t *testing.T) {
	now := time.Now()
	newSup := func(until string) *Supervisor {
		s := &Supervisor{spec: &sandboxfile.File{Agent: sandboxfile.Agent{Until: until}}, logf: log.New(io.Discard, "", 0)}
		s.registerDeadline()
		t.Cleanup(func() { deadlines.Delete(s) })
		return s
	}
	s := newSup(now.Add(2 * time.Hour).UTC().Format(time.RFC3339))
	if s.continueDueLocked(now) {
		t.Fatal("continued before any turn: the agent has not started yet")
	}
	s.deadlineTurnLocked(guest.Turn{ToolCalls: 12}, false)
	if !s.continueDueLocked(now) {
		t.Fatal("did not continue after a turn that ended early")
	}
	if s.continueDueLocked(now.Add(3 * time.Hour)) {
		t.Fatal("continued after the deadline")
	}
	s.deadlineTurnLocked(guest.Turn{ToolCalls: 3}, true)
	if s.continueDueLocked(now) {
		t.Fatal("continued after the user stopped the turn")
	}
	s.deadlineTurnLocked(guest.Turn{ToolCalls: 1}, false) // the user's next message ran
	if !s.continueDueLocked(now) {
		t.Fatal("did not continue after the user's turn")
	}
	// Continuations that do nothing: three, then no more.
	for i := 0; i < maxIdleContinues; i++ {
		if !s.continueDueLocked(now) {
			t.Fatalf("gave up after %d idle continuations", i)
		}
		s.dl().continued = true
		s.deadlineTurnLocked(guest.Turn{}, false)
	}
	if s.continueDueLocked(now) {
		t.Fatal("kept continuing an agent that does nothing")
	}

	// A user's turn without tools does not count against the agent.
	s = newSup(now.Add(time.Hour).UTC().Format(time.RFC3339))
	for i := 0; i < 5; i++ {
		s.deadlineTurnLocked(guest.Turn{}, false)
	}
	if !s.continueDueLocked(now) {
		t.Fatal("user turns without tools stopped the continuations")
	}

	if s := newSup(""); func() bool { s.deadlineTurnLocked(guest.Turn{ToolCalls: 1}, false); return s.continueDueLocked(now) }() {
		t.Fatal("continued without a deadline")
	}
}

func TestUntilWords(t *testing.T) {
	now := time.Date(2026, 12, 16, 23, 0, 0, 0, time.Local)
	if left, clock := untilWords(now, now.Add(8*time.Hour+30*time.Minute)); left != "8 h 30 min" || clock != "Thu 07:30" {
		t.Fatalf("got %q, %q", left, clock)
	}
	if left, clock := untilWords(now, now.Add(45*time.Minute)); left != "45 min" || clock != "23:45" {
		t.Fatalf("got %q, %q", left, clock)
	}
}
