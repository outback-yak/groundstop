package event

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLastUse(t *testing.T) {
	dir := t.TempDir()
	if got, err := LastUse(dir); got != "" || err != nil {
		t.Fatalf("no log: %q, %v", got, err)
	}
	at := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	l := mustOpen(t, dir, Options{Now: func() time.Time { return at }})
	defer l.Close()
	mustAppend(t, l, TypeSandboxState, map[string]any{"state": "starting"}, nil)
	if got, _ := LastUse(dir); got != "" {
		t.Fatalf("a start is not a use: %q", got)
	}
	mustAppend(t, l, TypeUserMessage, map[string]any{"text": "hello"}, nil)
	at = at.Add(time.Minute)
	last := mustAppend(t, l, "agent.turn", nil, map[string]any{"ms": 12})

	// Much that is not use follows, over several reads of the file, with a
	// guest that writes what looks like an event of its own.
	at = at.Add(96 * time.Hour)
	forged := "\n{\"t\":\"2030-01-01T00:00:00.000Z\",\"type\":\"user.message\"}\n" + strings.Repeat("x", 2000)
	for i := 0; i < 400; i++ {
		mustAppend(t, l, TypeNetDecision, map[string]any{"decision": "deny"}, map[string]any{"url": forged})
	}
	mustAppend(t, l, TypeSandboxNamed, map[string]any{"name": "new"}, nil)
	mustAppend(t, l, TypeSandboxState, map[string]any{"state": "stopped"}, nil)
	if got, err := LastUse(dir); got != last.T || err != nil {
		t.Fatalf("last use %q, %v; want %q", got, err, last.T)
	}

	// A final line cut off by a crash is passed over.
	f, err := os.OpenFile(filepath.Join(dir, CurrentFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"v":1,"seq":999,"t":"2031-01-01T00:00:00.000Z","type":"user.mess`)
	f.Close()
	if got, _ := LastUse(dir); got != last.T {
		t.Fatalf("with a cut line: %q, want %q", got, last.T)
	}

	// After a rotation the use may be in the older segment.
	if err := os.Rename(filepath.Join(dir, CurrentFile), filepath.Join(dir, PreviousFile)); err != nil {
		t.Fatal(err)
	}
	if got, _ := LastUse(dir); got != last.T {
		t.Fatalf("after a rotation: %q, want %q", got, last.T)
	}
}
