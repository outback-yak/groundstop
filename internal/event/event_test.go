package event

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func mustOpen(t *testing.T, dir string, opt Options) *Log {
	t.Helper()
	l, err := Open(dir, "a6e776f0c1d2", opt)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return l
}

func mustAppend(t *testing.T, l *Log, typ string, host, guest map[string]any) Event {
	t.Helper()
	ev, err := l.Append(typ, host, guest)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	return ev
}

// requireNoGaps checks that the events are numbered 1, 2, 3, ... n.
func requireNoGaps(t *testing.T, evs []Event, first uint64) {
	t.Helper()
	for i, ev := range evs {
		if want := first + uint64(i); ev.Seq != want {
			t.Fatalf("event %d has seq %d, want %d", i, ev.Seq, want)
		}
	}
}

func TestAppendShape(t *testing.T) {
	dir := t.TempDir()
	fixed := time.Date(2026, 11, 22, 3, 14, 7, 512e6, time.UTC)
	l := mustOpen(t, dir, Options{Now: func() time.Time { return fixed }})
	defer l.Close()
	mustAppend(t, l, TypeAgentMessage, map[string]any{"truncated": true}, map[string]any{"text": "hi"})

	raw, err := os.ReadFile(filepath.Join(dir, CurrentFile))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"v":1,"seq":1,"t":"2026-11-22T03:14:07.512Z","sandbox":"a6e776f0c1d2","type":"agent.message","data":{"guest":{"text":"hi"},"truncated":true}}` + "\n"
	if string(raw) != want {
		t.Fatalf("line:\n got %s\nwant %s", raw, want)
	}
	if fi, _ := os.Stat(filepath.Join(dir, CurrentFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("event log mode is %o, want 600", fi.Mode().Perm())
	}
}

func TestHostDataCannotUseGuestKey(t *testing.T) {
	l := mustOpen(t, t.TempDir(), Options{})
	defer l.Close()
	if _, err := l.Append(TypeNetDecision, map[string]any{"guest": "sneaky"}, nil); err == nil {
		t.Fatal("a host map with the key \"guest\" was accepted")
	}
	if l.Seq() != 0 {
		t.Fatal("a refused event consumed a sequence number")
	}
}

func TestSeqContinuesAfterReopen(t *testing.T) {
	dir := t.TempDir()
	l := mustOpen(t, dir, Options{})
	for i := 0; i < 5; i++ {
		mustAppend(t, l, TypeLimitHit, map[string]any{"i": i}, nil)
	}
	l.Close()

	l = mustOpen(t, dir, Options{})
	if got := l.Seq(); got != 5 {
		t.Fatalf("seq after reopen is %d, want 5", got)
	}
	for i := 0; i < 5; i++ {
		mustAppend(t, l, TypeLimitHit, map[string]any{"i": i}, nil)
	}
	l.Close()

	evs, err := ReadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 10 {
		t.Fatalf("got %d events, want 10", len(evs))
	}
	requireNoGaps(t, evs, 1)
}

// A writer that is killed in the middle of a write leaves half a line. The
// next writer must remove it and continue the numbering without a gap.
func TestTornLastLineIsRepaired(t *testing.T) {
	dir := t.TempDir()
	l := mustOpen(t, dir, Options{})
	mustAppend(t, l, TypeSandboxState, map[string]any{"state": "starting"}, nil)
	mustAppend(t, l, TypeSandboxState, map[string]any{"state": "idle"}, nil)
	l.Close()

	path := filepath.Join(dir, CurrentFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"v":1,"seq":3,"t":"2026-11-22T03:14:07.512Z","sandbox":"a6e776f0c1d2","type":"agent.mess`)
	f.Close()

	l = mustOpen(t, dir, Options{})
	ev := mustAppend(t, l, TypeSandboxState, map[string]any{"state": "failed"}, nil)
	l.Close()
	if ev.Seq != 3 {
		t.Fatalf("seq after a torn line is %d, want 3", ev.Seq)
	}
	evs, err := ReadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 {
		t.Fatalf("got %d events, want 3", len(evs))
	}
	requireNoGaps(t, evs, 1)
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "agent.mess\"") || strings.Count(string(raw), "\n") != 3 {
		t.Fatalf("the torn line is still in the log:\n%s", raw)
	}
}

func TestRotationKeepsNumberingAndBoundsDisk(t *testing.T) {
	dir := t.TempDir()
	const max = 4 << 10
	l := mustOpen(t, dir, Options{MaxBytes: max})
	text := strings.Repeat("x", 200)
	const n = 300
	for i := 0; i < n; i++ {
		mustAppend(t, l, TypeAgentMessage, nil, map[string]any{"text": text})
	}
	l.Close()

	var total int64
	for _, name := range []string{CurrentFile, PreviousFile} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if fi.Size() > max {
			t.Fatalf("%s is %d bytes, above the limit of %d", name, fi.Size(), max)
		}
		total += fi.Size()
	}
	if total > 2*max {
		t.Fatalf("the log uses %d bytes, more than twice the limit", total)
	}

	// What is kept is the newest events, still without a gap.
	evs, err := ReadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 || evs[len(evs)-1].Seq != n {
		t.Fatalf("last kept event is not seq %d", n)
	}
	requireNoGaps(t, evs, evs[0].Seq)

	// Reopening right after a rotation finds the number in the old segment.
	os.Truncate(filepath.Join(dir, CurrentFile), 0)
	prev, err := ReadAll(dir)
	if err != nil || len(prev) == 0 {
		t.Fatalf("read previous segment: %v", err)
	}
	l = mustOpen(t, dir, Options{MaxBytes: max})
	defer l.Close()
	if got, want := l.Seq(), prev[len(prev)-1].Seq; got != want {
		t.Fatalf("seq after reopening on an empty segment is %d, want %d", got, want)
	}
}

func TestFollowAfter(t *testing.T) {
	dir := t.TempDir()
	l := mustOpen(t, dir, Options{})
	for i := 0; i < 10; i++ {
		mustAppend(t, l, TypeLimitHit, nil, nil)
	}
	l.Close()
	var got []uint64
	err := Follow(context.Background(), dir, 7, false, func(l Line) error {
		got = append(got, l.Seq)
		if l.Type != TypeLimitHit {
			t.Errorf("type is %q", l.Type)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != 8 || got[2] != 10 {
		t.Fatalf("after=7 delivered %v, want 8 9 10", got)
	}
}

// A follower sees every event exactly once and in order while the writer
// keeps writing and the log rotates under it.
func TestFollowAcrossRotations(t *testing.T) {
	dir := t.TempDir()
	const n = 400
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var mu sync.Mutex
	var seen []uint64
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Follow(ctx, dir, 0, true, func(l Line) error {
			var ev Event
			if err := json.Unmarshal(l.Raw, &ev); err != nil {
				t.Errorf("line is not an event: %v", err)
			}
			mu.Lock()
			seen = append(seen, l.Seq)
			full := len(seen) == n
			mu.Unlock()
			if full {
				cancel()
			}
			return nil
		})
	}()

	// Segments hold about 60 events, and the writer pauses longer than the
	// follower's poll interval between bursts of 10, so the follower is
	// never more than one rotation behind.
	l := mustOpen(t, dir, Options{MaxBytes: 16 << 10})
	text := strings.Repeat("y", 150)
	for i := 0; i < n; i++ {
		mustAppend(t, l, TypeAgentMessage, nil, map[string]any{"text": text})
		if i%10 == 9 {
			time.Sleep(PollInterval + 20*time.Millisecond)
		}
	}
	l.Close()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != n {
		t.Fatalf("the follower saw %d events, want %d", len(seen), n)
	}
	for i, seq := range seen {
		if seq != uint64(i+1) {
			t.Fatalf("event %d seen with seq %d", i, seq)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, PreviousFile)); err != nil {
		t.Fatal("the log never rotated; the test did not test what it claims")
	}
}

func TestOversizedEventIsRefused(t *testing.T) {
	l := mustOpen(t, t.TempDir(), Options{})
	defer l.Close()
	_, err := l.Append(TypeAgentMessage, nil, map[string]any{"text": strings.Repeat("z", MaxLineBytes)})
	if err == nil {
		t.Fatal("an event above the line limit was written")
	}
	if ev := mustAppend(t, l, TypeLimitHit, nil, nil); ev.Seq != 1 {
		t.Fatalf("seq is %d after a refused event, want 1", ev.Seq)
	}
}
