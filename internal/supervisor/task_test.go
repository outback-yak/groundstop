package supervisor

import (
	"testing"

	"github.com/outback-yak/groundstop/internal/event"
)

// A sandbox's task goes to the agent on its first boot only.
func TestTaskDue(t *testing.T) {
	const id = "0123456789ab"
	open := func(t *testing.T, types ...string) string {
		t.Helper()
		dir := t.TempDir()
		log, err := event.Open(dir, id, event.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, typ := range types {
			if _, err := log.Append(typ, map[string]any{"text": "x"}, nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := log.Close(); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	if !taskDue(open(t), false, false) {
		t.Error("first boot: the task should go")
	}
	if taskDue(open(t), true, false) || taskDue(open(t, event.TypeSandboxState), true, true) {
		t.Error("task_sent: the task should not go again")
	}
	// A sandbox from before task_sent was kept, started again: its log
	// holds the task it was sent.
	if taskDue(open(t, event.TypeSandboxState, event.TypeUserMessage, event.TypeSandboxState), false, true) {
		t.Error("restart of an older sandbox: the task should not go again")
	}
	// A first boot that ended before the task went out.
	if !taskDue(open(t, event.TypeSandboxState), false, true) {
		t.Error("a boot that never sent the task: the task should go")
	}
}
