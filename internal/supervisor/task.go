package supervisor

import (
	"context"
	"errors"

	"github.com/outback-yak/groundstop/internal/event"
)

// errFound ends a scan of the event log early.
var errFound = errors.New("found")

// taskDue says whether the sandbox file's agent.task still has to go to the
// agent. It goes once, on the sandbox's first boot. A sandbox that is
// started again keeps its workspace and its log, and the user, not the
// sandbox file, says what happens next; sending the task again would start
// the work over on top of what was done.
//
// sent is the state's task_sent. booted says the event log already held
// events when this supervisor opened it, so an earlier supervisor ran.
// Sandboxes from before task_sent was kept, and a first boot that ended
// before the task went out, are told apart by the log: the task was sent if
// it holds a user message.
func taskDue(dir string, sent, booted bool) bool {
	if sent {
		return false
	}
	if !booted {
		return true
	}
	err := event.Follow(context.Background(), dir, 0, false, func(l event.Line) error {
		if l.Type == event.TypeUserMessage {
			return errFound
		}
		return nil
	})
	if errors.Is(err, errFound) {
		return false
	}
	// A log that cannot be read is no reason to repeat a task: the user can
	// always send it again.
	return err == nil
}
