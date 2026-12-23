package main

import (
	"context"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/store"
)

// SPEC 13: last_used is the time of the latest message, tool call or turn.
// Stopping, starting and renaming a sandbox leave it as it is, and a record
// written before it was kept gets it from the event log.
func TestLastUsed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	ctx := context.Background()
	sb := h.started(h.project(""))
	if got := h.get(sb.ID); got.LastUsed != got.Created {
		t.Errorf("before any message: last used %q, created %q", got.LastUsed, got.Created)
	}
	if _, err := h.cl.Send(ctx, sb.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	h.eventually("the turn ends", func() bool {
		got := h.get(sb.ID)
		return got.State == store.StateIdle && got.Usage != nil && got.Usage.Turns >= 1
	})
	latest := func() (t string) {
		for _, ev := range h.log(sb.ID) {
			if event.IsUse(ev.Type) {
				t = ev.T
			}
		}
		return t
	}
	want := latest()
	if got := h.get(sb.ID).LastUsed; got != want || got == sb.Created {
		t.Errorf("after a turn: last used %q, want %q", got, want)
	}

	time.Sleep(5 * time.Millisecond)
	for _, args := range [][]string{{"stop", sb.ID}, {"rename", sb.ID, "Renamed"}, {"start", sb.ID}, {"stop", sb.ID}} {
		if _, stderr, code := h.cli(append([]string{"sandbox"}, args...)...); code != cli.ExitOK {
			t.Fatalf("%v: exit %d, %s", args, code, stderr)
		}
		if got := h.get(sb.ID).LastUsed; got != want {
			t.Errorf("after %s: last used %q, want %q", args[0], got, want)
		}
	}

	dir := h.layout.Sandbox(sb.ID)
	st, err := store.ReadState(dir)
	if err != nil || st.LastUsed != want {
		t.Fatalf("state.json: %q, %v", st.LastUsed, err)
	}
	st.LastUsed = ""
	if err := store.WriteState(dir, st); err != nil {
		t.Fatal(err)
	}
	if got := h.get(sb.ID).LastUsed; got != want {
		t.Errorf("from the event log: %q, want %q", got, want)
	}
}
