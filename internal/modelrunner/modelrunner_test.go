package modelrunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary doubles as a model server: started with the argument
// below, it answers /health with 503 for a moment, as a server does while
// it loads a model, and with 200 after. Started as stubbornServer it does
// the same but ignores SIGTERM, as a server busy with a request can.
const (
	fakeServer     = "fake-model-server"
	stubbornServer = "stubborn-model-server"
	// lockDropper closes the lock it inherited, as Splash's launcher does,
	// and takes its time to end after SIGTERM.
	lockDropper = "lock-dropping-model-server"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && (os.Args[1] == fakeServer || os.Args[1] == stubbornServer || os.Args[1] == lockDropper) {
		if os.Args[1] == stubbornServer {
			signal.Ignore(syscall.SIGTERM)
		}
		if os.Args[1] == lockDropper {
			syscall.Close(3)
			signal.Ignore(syscall.SIGTERM)
		}
		ready := time.Now().Add(300 * time.Millisecond)
		http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
			if time.Now().Before(ready) {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})
		fmt.Println("fake model server on", os.Args[2])
		fmt.Fprintln(os.Stderr, http.ListenAndServe(os.Args[2], nil))
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// freeAddr returns a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func eventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !fn(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s", what)
		}
	}
}

func TestStartAndStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	exe, _ := os.Executable()
	addr := freeAddr(t)
	r := &Runner{Dir: t.TempDir()}
	s := Server{Name: "local", Command: []string{exe, fakeServer, addr}, URL: "http://" + addr}
	t.Cleanup(func() { r.Stop(s.Name) })

	if st := r.Status(ctx, s); st.State != Stopped {
		t.Fatalf("before the start: %+v", st)
	}
	st, err := r.Start(ctx, s)
	if err != nil || st.State != Starting || st.PID <= 1 {
		t.Fatalf("start: %+v, %v", st, err)
	}
	// It is starting until it answers, then ready.
	eventually(t, "the server to be ready", func() bool { return r.Status(ctx, s).State == Ready })
	// Starting what runs changes nothing.
	again, err := r.Start(ctx, s)
	if err != nil || again.State != Ready || again.PID != st.PID {
		t.Fatalf("second start: %+v, %v", again, err)
	}
	if out := r.Tail(s.Name, 5); !strings.Contains(out, "fake model server on "+addr) {
		t.Errorf("the server's output was not kept: %q", out)
	}

	stopped, err := r.Stop(s.Name)
	if err != nil || !stopped {
		t.Fatalf("stop: %v, %v", stopped, err)
	}
	if st := r.Status(ctx, s); st.State != Stopped || st.PID != 0 {
		t.Fatalf("after the stop: %+v", st)
	}
	if stopped, err := r.Stop(s.Name); err != nil || stopped {
		t.Errorf("stopping what is stopped: %v, %v", stopped, err)
	}
}

// A server behind a launch script is stopped together with the script.
func TestStopReachesWhatTheCommandStarted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	exe, _ := os.Executable()
	addr := freeAddr(t)
	r := &Runner{Dir: t.TempDir()}
	script := fmt.Sprintf("%q %s %s & wait", exe, fakeServer, addr)
	s := Server{Name: "scripted", Command: []string{"/bin/sh", "-c", script}, URL: "http://" + addr}
	t.Cleanup(func() { r.Stop(s.Name) })

	if _, err := r.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the server behind the script to be ready", func() bool { return r.Status(ctx, s).State == Ready })
	if stopped, err := r.Stop(s.Name); err != nil || !stopped {
		t.Fatalf("stop: %v, %v", stopped, err)
	}
	if Answers(ctx, s.URL) {
		t.Fatal("the server behind the script outlived the stop")
	}
}

// A server that someone else runs is used as it is, and never stopped.
func TestExternalServerIsLeftAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A server without /health, as some are.
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer other.Close()
	r := &Runner{Dir: t.TempDir()}
	s := Server{Name: "local", Command: []string{"/bin/sh", "-c", "exit 0"}, URL: other.URL + "/v1"}

	if st := r.Status(ctx, s); st.State != External {
		t.Fatalf("status: %+v", st)
	}
	st, err := r.Start(ctx, s)
	if err != nil || st.State != External || st.PID != 0 {
		t.Fatalf("start beside a server that already answers: %+v, %v", st, err)
	}
	if stopped, err := r.Stop(s.Name); err != nil || stopped {
		t.Fatalf("stop of a server Groundstop did not start: %v, %v", stopped, err)
	}
	if !Answers(ctx, s.URL) {
		t.Fatal("the other server was stopped")
	}
}

// A server that cannot start leaves the reason in its log.
func TestFailedStartIsReported(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := &Runner{Dir: t.TempDir()}
	s := Server{Name: "broken", Command: []string{"/bin/sh", "-c", "echo 'no model file at /models/x.gguf' >&2; exit 3"}, URL: "http://" + freeAddr(t)}
	if _, err := r.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failed server to be gone", func() bool { return r.Status(ctx, s).State == Stopped })
	if out := r.Tail(s.Name, 3); !strings.Contains(out, "no model file") {
		t.Errorf("the log does not say why: %q", out)
	}
	if _, err := r.Start(ctx, Server{Name: "x", URL: s.URL}); err == nil {
		t.Error("a server without a command was started")
	}
	if _, err := r.Start(ctx, Server{Name: "y", Command: []string{"/nonexistent/program"}, URL: s.URL}); err == nil {
		t.Error("a program that does not exist was started")
	}
}

// A server that ignores SIGTERM is killed once its grace is over.
func TestStopKillsAServerThatIgnoresTerm(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the stop grace of 10 seconds")
	}
	t.Parallel()
	ctx := context.Background()
	exe, _ := os.Executable()
	addr := freeAddr(t)
	r := &Runner{Dir: t.TempDir()}
	s := Server{Name: "stubborn", Command: []string{exe, stubbornServer, addr}, URL: "http://" + addr}
	t.Cleanup(func() { r.Stop(s.Name) })

	if _, err := r.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the server to be ready", func() bool { return r.Status(ctx, s).State == Ready })
	began := time.Now()
	stopped, err := r.Stop(s.Name)
	if err != nil || !stopped {
		t.Fatalf("stop: %v, %v", stopped, err)
	}
	if waited := time.Since(began); waited < stopGrace {
		t.Errorf("the stop returned after %s, before the grace of %s was over: SIGTERM was not ignored", waited, stopGrace)
	}
	if Answers(ctx, s.URL) || r.Status(ctx, s).State != Stopped {
		t.Fatal("the server outlived the stop")
	}
}

// Nothing about a server is kept in memory: a runner made later, as by a
// daemon that started again, finds the server, and can stop it.
func TestALaterRunnerFindsTheServer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	exe, _ := os.Executable()
	addr := freeAddr(t)
	dir := t.TempDir()
	first := &Runner{Dir: dir}
	s := Server{Name: "local", Command: []string{exe, fakeServer, addr}, URL: "http://" + addr}
	t.Cleanup(func() { first.Stop(s.Name) })

	st, err := first.Start(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the server to be ready", func() bool { return first.Status(ctx, s).State == Ready })
	later := &Runner{Dir: dir}
	if got := later.Status(ctx, s); got.State != Ready || got.PID != st.PID || got.Started != st.Started {
		t.Fatalf("the later runner sees %+v, want the server started as %+v", got, st)
	}
	if again, err := later.Start(ctx, s); err != nil || again.PID != st.PID {
		t.Fatalf("the later runner started a second server: %+v, %v", again, err)
	}
	if stopped, err := later.Stop(s.Name); err != nil || !stopped {
		t.Fatalf("the later runner could not stop it: %v, %v", stopped, err)
	}
	if first.Status(ctx, s).State != Stopped {
		t.Error("the first runner still sees the server")
	}
}

// A server that dies after it was ready, as one does when the GPU runs out
// of memory, reads as stopped at once, and can be started again.
func TestAServerThatDiesIsNoticed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	exe, _ := os.Executable()
	addr := freeAddr(t)
	r := &Runner{Dir: t.TempDir()}
	s := Server{Name: "fragile", Command: []string{exe, fakeServer, addr}, URL: "http://" + addr}
	t.Cleanup(func() { r.Stop(s.Name) })

	st, err := r.Start(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the server to be ready", func() bool { return r.Status(ctx, s).State == Ready })
	// The test started this process; it is the only one signalled.
	if err := syscall.Kill(st.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the dead server to read as stopped", func() bool { return r.Status(ctx, s).State == Stopped })
	if out := r.Tail(s.Name, 5); !strings.Contains(out, "fake model server on "+addr) {
		t.Errorf("the dead server's output was lost: %q", out)
	}
	again, err := r.Start(ctx, s)
	if err != nil || again.State != Starting || again.PID == st.PID {
		t.Fatalf("start after the crash: %+v, %v", again, err)
	}
	eventually(t, "the new server to be ready", func() bool { return r.Status(ctx, s).State == Ready })
}

func TestParseSplashMetrics(t *testing.T) {
	text := `# HELP splash_decode_tokens_per_second decode speed
splash_decode_output_tokens_total 6229
splash_decode_wall_milliseconds_total 66704.3
splash_decode_tokens_per_second 93.38
splash_prefill_input_tokens_total 10387
splash_prefill_wall_milliseconds_total 13637.9
splash_prefill_tokens_per_second 761.63
splash_cache_reused_tokens_total 59136
splash_frontend_active 1
splash_frontend_waiting 0
splash_http_request_seconds_bucket{le="0.001"} 2
`
	m := ParseMetrics(strings.NewReader(text))
	if m == nil {
		t.Fatal("Splash's metrics were not read")
	}
	if m.TokensGenerated != 6229 || m.TokensPrompt != 10387 || m.TokensCached != 59136 {
		t.Errorf("tokens: %+v", m)
	}
	if m.GenerationSeconds < 66.7 || m.GenerationSeconds > 66.71 || m.PromptSeconds < 13.63 || m.PromptSeconds > 13.64 {
		t.Errorf("seconds: %v, %v", m.GenerationSeconds, m.PromptSeconds)
	}
	if m.TokensPerSecond == nil || *m.TokensPerSecond != 93.4 || m.PromptTokensPerSecond == nil || *m.PromptTokensPerSecond != 761.6 {
		t.Errorf("speeds: %v, %v", m.TokensPerSecond, m.PromptTokensPerSecond)
	}
	if m.RequestsProcessing == nil || *m.RequestsProcessing != 1 || m.RequestsDeferred == nil || *m.RequestsDeferred != 0 {
		t.Errorf("requests: %+v", m)
	}
	if ParseMetrics(strings.NewReader("other_program_total 5\n")) != nil {
		t.Error("another program's metrics were read")
	}
}

// A server's output is read as a tail that starts at a line, and followed
// from an offset; a new run's shorter output starts over.
func TestReadLog(t *testing.T) {
	r := &Runner{Dir: t.TempDir()}
	if _, err := r.ReadLog("none", -1, 100); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a server without output: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(r.Dir, "m"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.LogPath("m"), []byte("first line\nsecond line\nthird line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tail, err := r.ReadLog("m", -1, 20)
	if err != nil || tail.Text != "third line\n" || tail.To != 34 || tail.Size != 34 {
		t.Fatalf("tail: %+v, %v", tail, err)
	}
	whole, _ := r.ReadLog("m", -1, 1<<20)
	if whole.Text != "first line\nsecond line\nthird line\n" || whole.From != 0 {
		t.Fatalf("whole: %+v", whole)
	}
	part, _ := r.ReadLog("m", 11, 6)
	if part.Text != "second" || part.From != 11 || part.To != 17 {
		t.Fatalf("from an offset: %+v", part)
	}
	if end, _ := r.ReadLog("m", 34, 100); end.Text != "" || end.To != 34 {
		t.Fatalf("at the end: %+v", end)
	}
	if err := os.WriteFile(r.LogPath("m"), []byte("new run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, _ := r.ReadLog("m", 34, 100); again.Text != "new run\n" || again.From != 0 || again.To != 8 {
		t.Fatalf("after a new run: %+v", again)
	}
}

// SPEC 8.1: a host call takes a slot that holds nothing, and leaves another.
func TestFreeSlot(t *testing.T) {
	var props, slots string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/props" && props != "":
			io.WriteString(w, props)
		case r.URL.Path == "/slots" && slots != "":
			io.WriteString(w, slots)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	if slot, ok, _ := FreeSlot(ctx, srv.URL+"/v1"); slot != -1 || !ok {
		t.Errorf("a server without slots: %d, %v", slot, ok)
	}
	props = `{"total_slots":4}`
	if _, ok, why := FreeSlot(ctx, srv.URL); ok || why == "" {
		t.Errorf("slots it does not list: %v %q", ok, why)
	}
	slots = `[{"id":0,"is_processing":false,"n_prompt_tokens":52000},{"id":1,"is_processing":false},{"id":2,"is_processing":true},{"id":3,"is_processing":false,"n_prompt_tokens":0}]`
	if slot, ok, _ := FreeSlot(ctx, srv.URL); slot != 3 || !ok {
		t.Errorf("two empty slots: %d, %v", slot, ok)
	}
	slots = `[{"id":0,"is_processing":false,"n_prompt_tokens":52000},{"id":1,"is_processing":false},{"id":2,"is_processing":true}]`
	if _, ok, _ := FreeSlot(ctx, srv.URL); ok {
		t.Error("the one empty slot was taken")
	}
}

// A server that dropped its lock still runs, and a stop waits until its
// process group is gone (killing it after the grace), so the memory it
// held is free when the stop returns.
func TestStopWaitsForAServerThatDroppedItsLock(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the stop grace of 10 seconds")
	}
	t.Parallel()
	ctx := context.Background()
	exe, _ := os.Executable()
	addr := freeAddr(t)
	r := &Runner{Dir: t.TempDir()}
	s := Server{Name: "dropper", Command: []string{exe, lockDropper, addr}, URL: "http://" + addr}
	t.Cleanup(func() { r.Stop(s.Name) })
	st, err := r.Start(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the server to be ready", func() bool { return r.Status(ctx, s).State == Ready })
	if !r.Running(s.Name) {
		t.Fatal("a server that dropped its lock counts as not running")
	}
	stopped, err := r.Stop(s.Name)
	if err != nil || !stopped {
		t.Fatalf("stop: %v, %v", stopped, err)
	}
	// What is left is at most a defunct process this test has not
	// collected yet; it holds no memory.
	eventually(t, "the process to be collected", func() bool { return syscall.Kill(st.PID, 0) != nil })
	if Answers(ctx, s.URL) {
		t.Fatal("the server answers after the stop")
	}
}
