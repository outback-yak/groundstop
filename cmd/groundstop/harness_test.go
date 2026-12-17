package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/driver/fake"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/proc"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/webapp"
)

// These tests run the real thing: the test binary is the groundstop binary.
// The daemon in each test is a separate process, it re-executes the binary
// as one supervisor process per sandbox, and each supervisor's fake driver
// re-executes it once more as the stand-in guest. Nothing is mocked except
// the virtual machine.
func TestMain(m *testing.M) {
	// This binary is the test runner only when "go test" started it. Every
	// other start is one of our own re-executions or a test calling the
	// command line, and must behave as the groundstop binary, never run the
	// tests again. Two signs tell them apart: the harness marks the
	// environment of everything it starts, and the stand-in guest, which
	// gets an empty environment, is started with an argument.
	if len(os.Args) == 3 && os.Args[1] == modelServer {
		serveFakeModel(os.Args[2])
	}
	if os.Getenv(childEnv) != "" || (len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.")) {
		// Nothing a test starts reaches the real service manager or a
		// real browser.
		configure = useFakes
		os.Exit(run(os.Args[1:]))
	}
	// The tests use the stand-in driver. What this computer has installed
	// for the real one must not change what they see, so every process they
	// start is given a data directory with nothing in it.
	data, err := os.MkdirTemp("", "gs-data")
	if err != nil {
		panic(err)
	}
	os.Setenv("GROUNDSTOP_DATA_DIR", data)
	code := m.Run()
	os.RemoveAll(data)
	os.Exit(code)
}

// childEnv marks a process started by the harness.
const childEnv = "GROUNDSTOP_TEST_CHILD"

const patience = 20 * time.Second

// harness is one state directory with, at most, one daemon process.
type harness struct {
	t      *testing.T
	exe    string
	base   string // the folder that holds the state directory and the fakes
	layout statedir.Layout
	cl     *client.Client

	mu        sync.Mutex
	daemon    *exec.Cmd
	daemonLog *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newHarness makes a state directory of its own. No test touches a real one.
func newHarness(t *testing.T) *harness {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Socket paths are short by law, so the state directory must be too.
	base, err := os.MkdirTemp("", "gr")
	if err != nil || len(base) > 60 {
		if err == nil {
			os.RemoveAll(base)
		}
		if base, err = os.MkdirTemp("/tmp", "gr"); err != nil {
			t.Fatal(err)
		}
	}
	h := &harness{t: t, exe: exe, base: base, layout: statedir.Layout{Root: filepath.Join(base, "s")}, daemonLog: &syncBuffer{}}
	h.cl = client.New(h.layout.Socket())
	t.Cleanup(func() {
		h.cleanup()
		os.RemoveAll(base)
	})
	return h
}

// env is this process's environment with the state directory replaced.
func (h *harness) env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, statedir.EnvVar+"=") {
			env = append(env, kv)
		}
	}
	return append(env, statedir.EnvVar+"="+h.layout.Root, childEnv+"=1")
}

// startDaemon starts a daemon process and waits until it answers.
func (h *harness) startDaemon(args ...string) {
	h.t.Helper()
	cmd := exec.Command(h.exe, append([]string{"daemon"}, args...)...)
	cmd.Env = h.env()
	cmd.Stderr = h.daemonLog
	if err := cmd.Start(); err != nil {
		h.t.Fatalf("start the daemon: %v", err)
	}
	h.mu.Lock()
	h.daemon = cmd
	h.mu.Unlock()
	h.eventually("the daemon to answer", func() bool {
		_, err := h.cl.Version(context.Background())
		return err == nil
	})
}

// killDaemon ends the daemon the hard way: no chance to clean up.
func (h *harness) killDaemon() {
	h.t.Helper()
	h.mu.Lock()
	cmd := h.daemon
	h.daemon = nil
	h.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// stopDaemon asks the daemon to exit and waits for it.
func (h *harness) stopDaemon() {
	h.t.Helper()
	h.mu.Lock()
	cmd := h.daemon
	h.daemon = nil
	h.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(patience):
		_ = cmd.Process.Kill()
		h.t.Error("the daemon did not exit when asked")
	}
}

// cleanup ends every process the test started. Supervisors are detached
// from the daemon on purpose, so they have to be found and ended here: a
// sandbox whose lock is held has a supervisor, and its state file names it.
func (h *harness) cleanup() {
	h.killDaemon()
	// A daemon the stand-in service started, and the web app, are in
	// sessions of their own.
	if files, _ := filepath.Glob(filepath.Join(h.base, "svc", "*.json")); len(files) > 0 {
		for _, file := range files {
			var rec fakeServiceRecord
			if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &rec) == nil && rec.PID > 1 {
				_ = syscall.Kill(rec.PID, syscall.SIGKILL)
			}
		}
	}
	// So are the model servers.
	if files, _ := filepath.Glob(filepath.Join(h.layout.Models(), "*", "run.json")); len(files) > 0 {
		for _, file := range files {
			var rec struct{ PID int }
			if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &rec) == nil && rec.PID > 1 {
				_ = syscall.Kill(-rec.PID, syscall.SIGKILL)
			}
		}
	}
	if info, err := webapp.ReadInfo(h.layout); err == nil && webapp.Running(h.layout) {
		_ = syscall.Kill(info.PID, syscall.SIGKILL)
	}
	entries, _ := os.ReadDir(h.layout.Sandboxes())
	for _, e := range entries {
		dir := filepath.Join(h.layout.Sandboxes(), e.Name())
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
			if err == nil {
				lock.Close()
				break
			}
			if !errors.Is(err, flock.ErrLocked) {
				break
			}
			if st, err := store.ReadState(dir); err == nil && st.SupervisorPID > 1 {
				if p, err := os.FindProcess(st.SupervisorPID); err == nil {
					_ = p.Kill()
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if h.t.Failed() {
		h.t.Logf("daemon log:\n%s", h.daemonLog.String())
	}
}

// eventually waits until fn is true.
func (h *harness) eventually(what string, fn func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(patience)
	for !fn() {
		if time.Now().After(deadline) {
			h.t.Fatalf("gave up waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cli runs the command line as its own process, the way a user or a script
// would, and returns what it printed and its exit code.
func (h *harness) cli(args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	return h.cliIn("", h.t.TempDir(), args...)
}

func (h *harness) cliIn(stdin, dir string, args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	cmd := exec.Command(h.exe, args...)
	cmd.Env = h.env()
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		h.t.Fatalf("run groundstop %v: %v", args, err)
	}
	return out.String(), errb.String(), code
}

// project makes a project folder with the given sandbox file.
func (h *harness) project(content string) string {
	h.t.Helper()
	dir := h.t.TempDir()
	if content != "" {
		h.writeFile(dir, content)
	}
	return dir
}

func (h *harness) writeFile(dir, content string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, sandboxfile.DefaultName), []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// behave is a sandbox file that makes the stand-in guest behave a certain
// way.
func behave(behavior string) string {
	return "[agent.env]\n" + fake.BehaviorEnv + " = \"" + behavior + "\"\n"
}

// start starts a sandbox from a project folder through the API.
func (h *harness) start(dir string) api.Sandbox {
	h.t.Helper()
	sb, err := h.cl.Create(context.Background(), api.CreateRequest{Path: dir})
	if err != nil {
		h.t.Fatalf("create: %v", err)
	}
	if !statedir.ValidID(sb.ID) {
		h.t.Fatalf("created sandbox has the identifier %q", sb.ID)
	}
	return sb
}

func (h *harness) get(id string) api.Sandbox {
	h.t.Helper()
	sb, err := h.cl.Get(context.Background(), id)
	if err != nil {
		h.t.Fatalf("get %s: %v", id, err)
	}
	return sb
}

// log reads a sandbox's event log straight from its file, as it is on disk.
func (h *harness) log(id string) []event.Event {
	h.t.Helper()
	evs, err := event.ReadAll(h.layout.Sandbox(id))
	if err != nil {
		h.t.Fatalf("read the event log of %s: %v", id, err)
	}
	return evs
}

// stream reads a sandbox's events through the API, up to the end of the log.
func (h *harness) stream(id string, after uint64) []event.Event {
	h.t.Helper()
	var out []event.Event
	err := h.cl.Events(context.Background(), id, after, false, func(e client.Event) error {
		var ev event.Event
		if err := json.Unmarshal(e.Raw, &ev); err != nil {
			h.t.Errorf("stream delivered something that is not an event: %s", e.Raw)
		}
		if ev.Seq != e.Seq || ev.Type != e.Type {
			h.t.Errorf("stream envelope (%d, %s) differs from its event (%d, %s)", e.Seq, e.Type, ev.Seq, ev.Type)
		}
		out = append(out, ev)
		return nil
	})
	if err != nil {
		h.t.Fatalf("stream events of %s: %v", id, err)
	}
	return out
}

// requireNoGaps checks SPEC 10: seq increases by one, with no gaps.
func requireNoGaps(t *testing.T, evs []event.Event) {
	t.Helper()
	if len(evs) == 0 {
		t.Fatal("the event log is empty")
	}
	for i, ev := range evs {
		if ev.Seq != uint64(i+1) {
			t.Fatalf("event number %d has seq %d (type %s); the log has a gap or a repeat", i+1, ev.Seq, ev.Type)
		}
		if ev.V != 1 || ev.T == "" || ev.Type == "" {
			t.Fatalf("event %d is incomplete: %+v", ev.Seq, ev)
		}
	}
}

// limitBounds returns the bounds for which the log holds a limit.hit event.
func limitBounds(evs []event.Event) map[string]bool {
	out := map[string]bool{}
	for _, ev := range evs {
		if ev.Type == event.TypeLimitHit {
			if b, ok := ev.Data["bound"].(string); ok {
				out[b] = true
			}
		}
	}
	return out
}

// lastState returns the last sandbox.state event.
func lastState(evs []event.Event) event.Event {
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == event.TypeSandboxState {
			return evs[i]
		}
	}
	return event.Event{}
}

// guestPID returns the process identifier of a sandbox's stand-in guest.
func (h *harness) guestPID(id string) int {
	h.t.Helper()
	var pid int
	h.eventually("the stand-in guest's pid file", func() bool {
		b, err := os.ReadFile(filepath.Join(h.layout.Sandbox(id), fake.PIDFile))
		if err != nil {
			return false
		}
		return json.Unmarshal(bytes.TrimSpace(b), &pid) == nil && pid > 1
	})
	return pid
}

// kill ends a process at once, as a crash or the system's out-of-memory
// handling would.
func kill(t *testing.T, pid int) {
	t.Helper()
	if pid <= 1 {
		t.Fatalf("refusing to signal pid %d", pid)
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("kill %d: %v", pid, err)
	}
}

func alive(pid int) bool { return proc.Alive(pid) }
