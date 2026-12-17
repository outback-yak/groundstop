package supervisor

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/store"
)

// stubMachine is a running machine whose guest workspace is a folder on
// the host. Collect copies that folder's files and folders, as a driver
// does.
type stubMachine struct {
	mu     sync.Mutex
	guest  string
	called int
}

func (m *stubMachine) Start(context.Context) error { return nil }
func (m *stubMachine) Control() io.ReadWriteCloser { return nil }
func (m *stubMachine) Wait() <-chan driver.Exit    { return make(chan driver.Exit) }
func (m *stubMachine) Stop(context.Context) error  { return nil }
func (m *stubMachine) Kill() error                 { return nil }
func (m *stubMachine) Collect(_ context.Context, dst string) ([]driver.Refused, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.called++
	os.RemoveAll(dst)
	return nil, filepath.WalkDir(m.guest, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(m.guest, path)
		to := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(to, b, 0o644)
		}
		return nil
	})
}

func put(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newWorkspaceSupervisor makes a supervisor for a sandbox directory that
// looks as if its machine were running the stub.
func newWorkspaceSupervisor(t *testing.T) (*Supervisor, *stubMachine, string) {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "gsws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	base, _ = filepath.EvalSymlinks(base)
	project := filepath.Join(base, "p")
	put(t, filepath.Join(project, "README.md"), "hello\n")
	put(t, filepath.Join(project, "old.txt"), "old\n")
	id := "0123456789ab"
	dir := filepath.Join(base, id)
	os.Mkdir(dir, 0o700)
	spec := sandboxfile.Defaults()
	spec.Workspace.Source = project
	if err := store.WriteJSON(filepath.Join(dir, store.SpecFile), spec); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteJSON(filepath.Join(dir, store.MetaFile), store.Meta{V: 1, ID: id, Driver: "fake"}); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.events, err = event.Open(dir, id, event.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.events.Close() })
	m := &stubMachine{guest: filepath.Join(base, "guest")}
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	go io.Copy(io.Discard, b)
	s.machine, s.writer = m, guest.NewWriter(a, 16)
	s.state = store.State{State: store.StateIdle, Machine: store.MachineRunning}
	if err := s.workspaceBefore(context.Background()); err != nil {
		t.Fatal(err)
	}
	// What the driver copies in.
	put(t, filepath.Join(m.guest, "README.md"), "hello\n")
	put(t, filepath.Join(m.guest, "old.txt"), "old\n")
	return s, m, project
}

func workspaceEvents(t *testing.T, s *Supervisor, typ string) []event.Event {
	t.Helper()
	evs, err := event.ReadAll(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []event.Event
	for _, e := range evs {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestWorkspaceThroughTheControlSocket(t *testing.T) {
	s, m, project := newWorkspaceSupervisor(t)
	if len(workspaceEvents(t, s, event.TypeWorkspaceBaseline)) != 1 {
		t.Fatal("no baseline event")
	}
	ln, err := s.serveControl()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c := NewClient(s.dir, 10*time.Second)

	put(t, filepath.Join(m.guest, "README.md"), "hello\nworld\n")
	put(t, filepath.Join(m.guest, ".envrc"), "echo hi\n")
	os.Remove(filepath.Join(m.guest, "old.txt"))
	set, err := c.WorkspaceCollect()
	if err != nil {
		t.Fatal(err)
	}
	if set.N != 1 || set.Counts.Modified != 1 || set.Counts.Added != 1 || set.Counts.Deleted != 1 || set.Counts.Held != 1 {
		t.Fatalf("collected %+v", set)
	}
	if got := s.Status().Changes; got == nil || got.N != 1 || got.Pending != 3 || got.Held != 1 {
		t.Fatalf("state after collect: %+v", got)
	}
	d, err := c.WorkspaceDiff(1, "README.md")
	if err != nil || d.Old == nil || *d.Old != "hello\n" || *d.New != "hello\nworld\n" {
		t.Fatalf("diff %+v %v", d, err)
	}
	if _, err := c.WorkspaceApply(2, api.ApplyRequest{}); !isCode(err, api.CodeStaleChangeSet) {
		t.Fatalf("apply of a stale change set: %v", err)
	}
	res, err := c.WorkspaceApply(1, api.ApplyRequest{})
	if err != nil || len(res.Applied) != 2 || len(res.Held) != 1 {
		t.Fatalf("apply %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(project, "README.md")); string(b) != "hello\nworld\n" {
		t.Fatalf("README is %q", b)
	}
	if _, err := os.Lstat(filepath.Join(project, ".envrc")); err == nil {
		t.Fatal(".envrc was written without a release")
	}
	if got := s.Status().Changes; got.Pending != 1 || got.Applied != 2 {
		t.Fatalf("state after apply: %+v", got)
	}
	if _, err := c.WorkspaceDiscard(1); err != nil {
		t.Fatal(err)
	}
	if got := s.Status().Changes; got.N != 0 || got.Pending != 0 {
		t.Fatalf("state after discard: %+v", got)
	}
	if len(workspaceEvents(t, s, event.TypeWorkspaceApplied)) != 1 || len(workspaceEvents(t, s, typeWorkspaceDiscarded)) != 1 {
		t.Fatal("events missing")
	}

	// The end of a turn collects.
	put(t, filepath.Join(m.guest, "notes.md"), "one line\n")
	s.agentStateChanged(store.StateWorking)
	time.Sleep(50 * time.Millisecond)
	s.agentStateChanged(store.StateIdle)
	deadline := time.Now().Add(5 * time.Second)
	for len(workspaceEvents(t, s, event.TypeWorkspaceChangeset)) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the end of a turn did not collect")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ev := workspaceEvents(t, s, event.TypeWorkspaceChangeset)[1]; ev.Data["reason"] != "turn" || ev.Data["added"] != float64(1) {
		t.Fatalf("turn event %v", ev.Data)
	}
	// An idle without work before it does not collect again.
	m.mu.Lock()
	calls := m.called
	m.mu.Unlock()
	s.agentStateChanged(store.StateIdle)
	time.Sleep(100 * time.Millisecond)
	m.mu.Lock()
	again := m.called != calls
	m.mu.Unlock()
	if again {
		t.Fatal("an idle with no turn collected")
	}

	// With apply = "auto", ordinary files land at once. (.envrc, held, was
	// discarded above and is not offered again.)
	rt := s.wsRT()
	rt.lock(context.Background()) // the turn's collection is over
	s.spec.Workspace.Apply = sandboxfile.ApplyAuto
	rt.unlock()
	s.workspaceFinal(context.Background(), m)
	if b, _ := os.ReadFile(filepath.Join(project, "notes.md")); string(b) != "one line\n" {
		t.Fatalf("auto apply did not write notes.md: %q", b)
	}
	evs := workspaceEvents(t, s, event.TypeWorkspaceChangeset)
	if evs[len(evs)-1].Data["reason"] != "stopped" {
		t.Fatalf("final collection: %v", evs[len(evs)-1].Data)
	}
	ap := workspaceEvents(t, s, event.TypeWorkspaceApplied)
	if ap[len(ap)-1].Data["by"] != "auto" {
		t.Fatalf("auto apply event: %v", ap[len(ap)-1].Data)
	}
	if got := s.Status().Changes; got.Pending != 0 || got.Applied != 3 {
		t.Fatalf("state after auto apply: %+v", got)
	}
}

func isCode(err error, code string) bool {
	var e *api.Error
	return errors.As(err, &e) && e.Code == code
}

func TestWorkspaceWithoutACollector(t *testing.T) {
	s, _, _ := newWorkspaceSupervisor(t)
	err := s.collect(context.Background(), plainMachine{}, s.workspace(), "user")
	if !isCode(err, api.CodeNotImplemented) {
		t.Fatalf("collect from a machine that cannot: %v", err)
	}
	s.workspaceFinal(context.Background(), plainMachine{}) // does nothing, does not fail
}

type plainMachine struct{}

func (plainMachine) Start(context.Context) error { return nil }
func (plainMachine) Control() io.ReadWriteCloser { return nil }
func (plainMachine) Wait() <-chan driver.Exit    { return nil }
func (plainMachine) Stop(context.Context) error  { return nil }
func (plainMachine) Kill() error                 { return nil }
