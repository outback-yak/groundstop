package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/driver/fake"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// SPEC 3 and 13: the state directory is mode 0700, the socket 0600, and
// nothing in the directory is readable by anyone else.
func TestStateDirectoryAndSocketModes(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))

	mode := func(path string) fs.FileMode {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return fi.Mode()
	}
	if m := mode(h.layout.Root); !m.IsDir() || m.Perm() != 0o700 {
		t.Errorf("state directory mode is %v, want drwx------", m)
	}
	if m := mode(h.layout.Socket()); m&fs.ModeSocket == 0 || m.Perm() != 0o600 {
		t.Errorf("API socket mode is %v, want srw-------", m)
	}
	if filepath.Base(h.layout.Socket()) != "groundstop.sock" {
		t.Errorf("API socket is named %s", filepath.Base(h.layout.Socket()))
	}
	dir := h.layout.Sandbox(sb.ID)
	if m := mode(dir); m.Perm() != 0o700 {
		t.Errorf("sandbox directory mode is %v, want drwx------", m)
	}
	if m := mode(filepath.Join(dir, store.ControlSocket)); m&fs.ModeSocket == 0 || m.Perm() != 0o600 {
		t.Errorf("supervisor socket mode is %v, want srw-------", m)
	}
	for _, name := range []string{store.SpecFile, store.MetaFile, store.StateFile, event.CurrentFile} {
		if m := mode(filepath.Join(dir, name)); m.Perm() != 0o600 {
			t.Errorf("%s mode is %v, want -rw-------", name, m)
		}
	}
	err := filepath.WalkDir(h.layout.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if m := mode(path); m.Perm()&0o077 != 0 {
			t.Errorf("%s is open to others: %v", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// SPEC 3: a sandbox MUST keep running when the daemon stops, and the daemon
// MUST find it again on start.
func TestSandboxesSurviveTheDaemon(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	a := h.start(h.project(behave(fake.Chatter)))
	b := h.start(h.project(""))
	h.eventually("both agents to report", func() bool {
		return h.get(a.ID).State == store.StateIdle && h.get(b.ID).State == store.StateIdle
	})
	before := h.get(a.ID)
	if before.Supervisor != "running" || before.SupervisorPID == 0 || before.Machine != store.MachineRunning {
		t.Fatalf("before the restart: %+v", before)
	}
	guestPID := h.guestPID(a.ID)

	// The daemon dies with no chance to hand anything over.
	h.killDaemon()
	if _, _, code := h.cli("ls"); code != 3 {
		t.Fatalf("ls without a daemon exits %d, want 3", code)
	}

	// The sandbox does not notice: its supervisor and its machine live on,
	// and its event log keeps growing.
	seqDown := len(h.log(a.ID))
	h.eventually("events to be written while the daemon is down", func() bool {
		return len(h.log(a.ID)) >= seqDown+5
	})
	if !alive(before.SupervisorPID) || !alive(guestPID) {
		t.Fatal("the supervisor or its machine died with the daemon")
	}

	// A new daemon knows nothing. It finds both sandboxes on disk.
	h.startDaemon("--driver", "fake")
	list, err := h.cl.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("the new daemon found %d sandboxes, want 2", len(list))
	}
	after := h.get(a.ID)
	if after.Supervisor != "running" || after.SupervisorPID != before.SupervisorPID {
		t.Fatalf("the new daemon sees supervisor %q pid %d, want running pid %d", after.Supervisor, after.SupervisorPID, before.SupervisorPID)
	}
	if after.State != store.StateIdle || after.StateSource != store.SourceAgent || after.Machine != store.MachineRunning {
		t.Fatalf("after the restart: %+v", after)
	}
	if after.Created != before.Created || after.Name != before.Name {
		t.Fatal("the sandbox's record changed across the restart")
	}
	if !strings.Contains(h.daemonLog.String(), "sandboxes_found=2 sandboxes_running=2") {
		t.Errorf("the new daemon did not report what it found:\n%s", h.daemonLog.String())
	}

	// The new daemon can do everything with the sandbox it did not start:
	// stream its events from where a client left off, and stop it.
	tail := h.stream(a.ID, uint64(seqDown))
	if len(tail) < 5 || tail[0].Seq != uint64(seqDown+1) {
		t.Fatalf("events after seq %d through the new daemon start at %d", seqDown, tail[0].Seq)
	}
	stopped, err := h.cl.Stop(context.Background(), a.ID)
	if err != nil || stopped.State != store.StateStopped || stopped.Supervisor != "gone" {
		t.Fatalf("stop through the new daemon: %+v, %v", stopped, err)
	}
	requireNoGaps(t, h.log(a.ID))
	h.eventually("the stopped machine to be gone", func() bool { return !alive(guestPID) })

	// Stopping the daemon in the ordinary way stops no sandbox either.
	h.stopDaemon()
	if sup := supervisor.NewClient(h.layout.Sandbox(b.ID), time.Second); true {
		st, err := sup.Status()
		if err != nil || st.Machine != store.MachineRunning {
			t.Fatalf("sandbox b after an orderly daemon stop: %+v, %v", st, err)
		}
	}
}

// SPEC 3: a supervisor that crashes or is killed MUST NOT affect any other
// sandbox or the daemon. SPEC 14: the machine dies with its supervisor.
func TestKillingOneSupervisorLeavesTheRest(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	victim := h.start(h.project(behave(fake.Chatter)))
	other := h.start(h.project(behave(fake.Chatter)))
	h.eventually("both agents to report", func() bool {
		return h.get(victim.ID).State == store.StateIdle && h.get(other.ID).State == store.StateIdle
	})
	victimPID := h.get(victim.ID).SupervisorPID
	otherPID := h.get(other.ID).SupervisorPID
	victimGuest := h.guestPID(victim.ID)
	if victimPID == otherPID || victimPID == 0 {
		t.Fatalf("the two sandboxes do not have a supervisor process each: %d and %d", victimPID, otherPID)
	}

	kill(t, victimPID)

	// The daemon still answers, and says what happened to the victim.
	h.eventually("the daemon to notice the dead supervisor", func() bool {
		return h.get(victim.ID).Supervisor == "gone"
	})
	dead := h.get(victim.ID)
	if dead.State != store.StateFailed || dead.StateSource != store.SourceHost || dead.Machine != store.MachineOff {
		t.Fatalf("the killed sandbox is shown as %+v", dead)
	}
	if !strings.Contains(dead.Error, "supervisor exited") {
		t.Fatalf("the killed sandbox's error is %q", dead.Error)
	}
	// Its log ends with that fact, written by the host, and has no gap.
	log := h.log(victim.ID)
	requireNoGaps(t, log)
	last := log[len(log)-1]
	if last.Type != event.TypeSandboxState || last.Data["state"] != store.StateFailed || last.Data["source"] != store.SourceHost {
		t.Fatalf("the killed sandbox's log ends with %+v", last)
	}
	// Its machine went with it.
	h.eventually("the victim's machine to die with its supervisor", func() bool { return !alive(victimGuest) })

	// The other sandbox never noticed: same supervisor, still working.
	still := h.get(other.ID)
	if still.Supervisor != "running" || still.SupervisorPID != otherPID || still.Machine != store.MachineRunning {
		t.Fatalf("the other sandbox after the kill: %+v", still)
	}
	seq := still.LastSeq
	h.eventually("the other sandbox to keep producing events", func() bool {
		return h.get(other.ID).LastSeq >= seq+5
	})
	requireNoGaps(t, h.log(other.ID))

	// And the daemon still does its work: it can start another sandbox.
	third := h.start(h.project(""))
	h.eventually("a new sandbox to come up", func() bool { return h.get(third.ID).State == store.StateIdle })

	// A dead sandbox can be removed; a running one cannot.
	if err := h.cl.Remove(context.Background(), victim.ID); err != nil {
		t.Fatalf("remove the dead sandbox: %v", err)
	}
	if err := h.cl.Remove(context.Background(), other.ID); err == nil {
		t.Fatal("a running sandbox was removed")
	}
	if list, _ := h.cl.List(context.Background()); len(list) != 2 {
		t.Fatalf("%d sandboxes listed, want 2", len(list))
	}
}

// SPEC 9, threat model I8 and B5: malformed, oversized and endless output
// from a guest never stops a supervisor, and is recorded as limit.hit.
func TestHostileGuestOutputNeverStopsASupervisor(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")

	// One well-behaved sandbox runs beside the hostile ones, to show that
	// they do not disturb it.
	witness := h.start(h.project(behave(fake.Chatter)))

	cases := []struct {
		behavior string
		bounds   []string // limit.hit bounds that must be recorded
	}{
		{fake.Garbage, []string{guest.BoundSchema}},
		{fake.LongLine, []string{guest.BoundLineLength, guest.BoundTextSize}},
		{fake.Flood, []string{guest.BoundRate}},
		{fake.NoLine, []string{guest.BoundLineLength, guest.BoundBytes}},
	}
	ids := make([]string, len(cases))
	pids := make([]int, len(cases))
	for i, c := range cases {
		ids[i] = h.start(h.project(behave(c.behavior))).ID
		pids[i] = h.get(ids[i]).SupervisorPID
	}

	// Let them do their worst for a while.
	for i, c := range cases {
		c, id := c, ids[i]
		h.eventually(c.behavior+" to be recorded as limit.hit", func() bool {
			got := limitBounds(h.log(id))
			for _, b := range c.bounds {
				if !got[b] {
					return false
				}
			}
			return true
		})
	}
	time.Sleep(1500 * time.Millisecond)

	for i, c := range cases {
		id := ids[i]
		// The supervisor is the same process as at the start, and answers.
		sb := h.get(id)
		if sb.Supervisor != "running" || sb.SupervisorPID != pids[i] || sb.Machine != store.MachineRunning {
			t.Errorf("%s: the supervisor did not survive: %+v", c.behavior, sb)
			continue
		}
		if sb.State == store.StateFailed || sb.State == store.StateStopped {
			t.Errorf("%s: guest output changed the sandbox to %s", c.behavior, sb.State)
		}
		// A flood of valid messages is slowed down, not dropped: one of
		// them could be the end of a turn.
		if sb.GuestInput == nil || (sb.GuestInput.Dropped == 0) != (c.behavior == fake.Flood) {
			t.Errorf("%s: dropped lines: %+v", c.behavior, sb.GuestInput)
		}

		log := h.log(id)
		requireNoGaps(t, log)

		// What was kept is bounded: by the event rate for the log, by the
		// text limit for each event.
		age := time.Since(mustTime(t, sb.Created)).Seconds()
		lim := guest.DefaultLimits()
		if max := lim.Burst + int(age+1)*lim.EventsPerSecond + 100; len(log) > max {
			t.Errorf("%s: %d events in %.1f s, more than the rate allows (%d)", c.behavior, len(log), age, max)
		}
		for _, ev := range log {
			raw, _ := json.Marshal(ev)
			if len(raw) > lim.MaxTextBytes*2+1024 {
				t.Errorf("%s: event %d is %d bytes", c.behavior, ev.Seq, len(raw))
			}
			// Every limit.hit is the host's own record: nothing in it came
			// from the guest.
			if ev.Type == event.TypeLimitHit {
				if _, has := ev.Data[event.GuestKey]; has {
					t.Errorf("%s: a limit.hit event carries guest values", c.behavior)
				}
			}
		}
	}

	// The garbage included well-formed messages between the bad lines, a
	// forged host event, and an identifier shaped like a path. The good
	// messages arrived; the forgery changed nothing; the identifier is data.
	garbage := h.log(ids[0])
	var sawValid, sawPathID bool
	for _, ev := range garbage {
		g, _ := ev.Data[event.GuestKey].(map[string]any)
		if ev.Type == event.TypeAgentMessage && g["text"] == "valid message between the garbage" {
			sawValid = true
		}
		if ev.Type == event.TypeAgentApproval && g["id"] == "../../etc/passwd" {
			sawPathID = true
		}
		if ev.Type == event.TypeSandboxState && ev.Data["source"] == store.SourceHost && ev.Data["state"] != store.StateStarting {
			t.Errorf("a host state event appeared while the guest was only talking: %+v", ev)
		}
	}
	if !sawValid || !sawPathID {
		t.Errorf("valid messages between garbage were lost (message %v, approval %v)", sawValid, sawPathID)
	}

	// Guest values sit under "guest" and only there (SPEC 10): with that
	// key removed, no trace of what the guests said is left in any event.
	for i, c := range cases {
		for _, ev := range h.log(ids[i]) {
			delete(ev.Data, event.GuestKey)
			raw, _ := json.Marshal(ev)
			for _, marker := range []string{"garbage", "passwd", "rm -rf", "flood", "long line", "long text", "AAAA", "BBBB", "broken bytes", "nested"} {
				if strings.Contains(string(raw), marker) {
					t.Errorf("%s: guest text %q is outside the guest key in event %d: %s", c.behavior, marker, ev.Seq, raw)
				}
			}
		}
	}

	// The witness was not disturbed, and neither was the daemon.
	if w := h.get(witness.ID); w.Supervisor != "running" || w.State != store.StateIdle {
		t.Errorf("the well-behaved sandbox was disturbed: %+v", w)
	}
	requireNoGaps(t, h.log(witness.ID))
	if hits := limitBounds(h.log(witness.ID)); len(hits) != 0 {
		t.Errorf("the well-behaved sandbox hit limits: %v", hits)
	}

	// Every one of them can still be stopped, promptly, even the ones whose
	// guest never stops writing.
	for i, c := range cases {
		start := time.Now()
		sb, err := h.cl.Stop(context.Background(), ids[i])
		if err != nil || sb.State != store.StateStopped || sb.Supervisor != "gone" {
			t.Errorf("%s: stop gave %+v, %v", c.behavior, sb, err)
		}
		if took := time.Since(start); took > supervisor.StopGrace+5*time.Second {
			t.Errorf("%s: stopping took %v", c.behavior, took)
		}
		log := h.log(ids[i])
		requireNoGaps(t, log)
		if last := log[len(log)-1]; last.Type != event.TypeSandboxState || last.Data["state"] != store.StateStopped {
			t.Errorf("%s: the log does not end with the stop: %+v", c.behavior, last)
		}
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.Parse("2006-01-02T15:04:05.000Z", s)
	if err != nil {
		t.Fatalf("time %q: %v", s, err)
	}
	return tm
}

// SPEC 10: seq increases by one with no gaps. That has to hold across a
// supervisor that stops, one that is killed in the middle of its work, and
// the supervisors that take over after each.
func TestSeqHasNoGapsAcrossSupervisorRestarts(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(behave(fake.Chatter)))
	id, dir := sb.ID, h.layout.Sandbox(sb.ID)

	grow := func(n int) {
		t.Helper()
		from := len(h.log(id))
		h.eventually("more events", func() bool { return len(h.log(id)) >= from+n })
	}
	// restart starts a new supervisor process on the existing sandbox
	// directory, the way the daemon starts one.
	restart := func() *exec.Cmd {
		t.Helper()
		cmd := exec.Command(h.exe, supervisor.Command, "--dir", dir)
		cmd.Env = h.env()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		h.eventually("the new supervisor to run the machine", func() bool {
			st, err := supervisor.NewClient(dir, time.Second).Status()
			return err == nil && st.SupervisorPID == cmd.Process.Pid && st.Machine == store.MachineRunning
		})
		return cmd
	}

	// First life: ends with an orderly stop.
	grow(10)
	firstPID := h.get(id).SupervisorPID
	if _, err := h.cl.Stop(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	afterFirst := len(h.log(id))

	// Second life: killed in the middle of writing events.
	second := restart()
	if second.Process.Pid == firstPID {
		t.Fatal("the restarted supervisor is not a new process")
	}
	// While a supervisor holds the sandbox, a second one must refuse.
	rival := exec.Command(h.exe, supervisor.Command, "--dir", dir)
	rival.Env = h.env()
	if err := rival.Run(); err == nil {
		t.Fatal("a second supervisor started on a sandbox that already has one")
	}
	grow(10)
	kill(t, second.Process.Pid)
	h.eventually("the killed supervisor to release the sandbox", func() bool {
		_, err := supervisor.NewClient(dir, time.Second).Status()
		return err != nil
	})

	// Third life: takes over from the dead one, records what happened, and
	// is stopped through the daemon, which did not start it.
	restart()
	grow(10)
	stopped, err := h.cl.Stop(context.Background(), id)
	if err != nil || stopped.State != store.StateStopped {
		t.Fatalf("stop after two restarts: %+v, %v", stopped, err)
	}

	log := h.log(id)
	requireNoGaps(t, log)
	if len(log) < afterFirst+20 {
		t.Fatalf("the log has %d events; the restarted supervisors wrote too few", len(log))
	}
	// The log tells the whole story in order: three starts, one stop, one
	// death recorded by the successor, one final stop.
	var story []string
	for _, ev := range log {
		if ev.Type == event.TypeSandboxState && ev.Data["source"] == store.SourceHost {
			story = append(story, ev.Data["state"].(string))
		}
	}
	if got, want := strings.Join(story, " "), "starting stopped starting failed starting stopped"; got != want {
		t.Fatalf("host states in the log: %s\nwant: %s", got, want)
	}
	// The API stream agrees with the file.
	if streamed := h.stream(id, 0); len(streamed) != len(log) || streamed[len(streamed)-1].Seq != log[len(log)-1].Seq {
		t.Fatalf("the stream has %d events, the file %d", len(streamed), len(log))
	}
}

// What the machine does on its own becomes a state the host determined.
func TestMachineThatEndsByItself(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")

	crashed := h.start(h.project(behave(fake.Crash)))
	h.eventually("the crash to be recorded", func() bool { return h.get(crashed.ID).State == store.StateFailed })
	sb := h.get(crashed.ID)
	if sb.StateSource != store.SourceHost || sb.Machine != store.MachineOff || !strings.Contains(sb.Error, "exit status 3") {
		t.Fatalf("crashed sandbox: %+v", sb)
	}
	h.eventually("the supervisor of the crashed sandbox to leave", func() bool { return h.get(crashed.ID).Supervisor == "gone" })

	exited := h.start(h.project(behave(fake.Exit)))
	h.eventually("the clean exit to be recorded", func() bool { return h.get(exited.ID).State == store.StateStopped })
	for _, id := range []string{crashed.ID, exited.ID} {
		log := h.log(id)
		requireNoGaps(t, log)
		if last := lastState(log); last.Seq != log[len(log)-1].Seq || last.Data["source"] != store.SourceHost {
			t.Fatalf("%s: the final state is not the last event: %+v", id, log[len(log)-1])
		}
	}
	// Stopping what is already off succeeds and changes nothing.
	n := len(h.log(exited.ID))
	if again, err := h.cl.Stop(context.Background(), exited.ID); err != nil || again.State != store.StateStopped {
		t.Fatalf("stop of a stopped sandbox: %+v, %v", again, err)
	}
	if len(h.log(exited.ID)) != n {
		t.Fatal("stopping a stopped sandbox wrote events")
	}
}

// A guest that ignores every request to stop is turned off by force.
func TestStubbornGuestIsTurnedOff(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(behave(fake.Stubborn)))
	h.eventually("the agent to report", func() bool { return h.get(sb.ID).State == store.StateIdle })
	pid := h.guestPID(sb.ID)

	start := time.Now()
	stopped, err := h.cl.Stop(context.Background(), sb.ID)
	if err != nil || stopped.State != store.StateStopped || stopped.Machine != store.MachineOff {
		t.Fatalf("stop: %+v, %v", stopped, err)
	}
	if took := time.Since(start); took < supervisor.StopGrace-500*time.Millisecond {
		t.Fatalf("a stubborn guest stopped after %v; the test did not test force", took)
	}
	h.eventually("the stubborn guest to be gone", func() bool { return !alive(pid) })
}

// GET /v1/sandboxes/{id}/events is a live stream: events arrive as they
// are written, each exactly once, starting after the given seq.
func TestEventStreamFollows(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(behave(fake.Chatter)))

	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	var seqs []uint64
	err := h.cl.Events(ctx, sb.ID, 2, true, func(e client.Event) error {
		// Cancelling does not stop what is already on its way: an event
		// that arrives after the twenty-fifth is not counted.
		if len(seqs) == 25 {
			return nil
		}
		seqs = append(seqs, e.Seq)
		if len(seqs) == 25 {
			cancel()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	if len(seqs) != 25 {
		t.Fatalf("the live stream delivered %d events, want 25", len(seqs))
	}
	for i, seq := range seqs {
		if seq != uint64(3+i) {
			t.Fatalf("the stream delivered seq %d at position %d, want %d", seq, i, 3+i)
		}
	}
}
