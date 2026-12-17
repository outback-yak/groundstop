// Package modelrunner starts and stops model servers on this computer, such
// as llama-server, for the providers that say how (package provider).
//
// A model server is a process of its own, in a session of its own, like a
// sandbox's supervisor: it keeps running when the daemon stops, and the next
// daemon finds it again. Nothing about it is kept in memory. Each server has
// a directory:
//
//	lock        held by the server for as long as it lives
//	run.json    its process number and when it was started
//	server.log  what it printed
//
// Whether a server is alive is decided by its lock, not by a process number.
// The lock is an open file the server inherits, so the system releases it
// when the server and everything it started are gone, however they end.
//
// A model's download is run the same way, from a folder "download" inside
// the server's (download.go).
package modelrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/proc"
)

// Server is one model server the runner can start.
type Server struct {
	// Name tells servers apart and names the server's directory. The
	// caller has checked that it is safe in a path.
	Name string
	// Command is the program, by its absolute path, and its arguments.
	Command []string
	// URL is where the server answers once it is ready.
	URL string
}

// States of a model server.
const (
	// Stopped: nothing answers at the URL and Groundstop runs no server.
	Stopped = "stopped"
	// Starting: Groundstop started the server and it does not answer yet.
	// Loading a model takes a while.
	Starting = "starting"
	// Ready: Groundstop started the server and it answers.
	Ready = "ready"
	// External: something answers at the URL that Groundstop did not
	// start, such as a server run by hand. It is used as it is, and never
	// stopped by Groundstop.
	External = "external"
)

// Status is what is known about a server at one moment.
type Status struct {
	State string `json:"state"`
	// PID and Started describe the server Groundstop started, if any.
	PID     int    `json:"pid,omitempty"`
	Started string `json:"started,omitempty"`
	// Log is where the server's output goes.
	Log string `json:"log,omitempty"`
}

// Runner starts and stops the servers kept under one directory.
type Runner struct {
	// Dir holds one directory per server.
	Dir string
	// Probe reports whether a server answers at a URL. Nil means Answers.
	Probe func(ctx context.Context, url string) bool
}

const (
	lockFile    = "lock"
	runFile     = "run.json"
	logFile     = "server.log"
	downloadLog = "download.log"

	// stopGrace is how long a server gets to end by itself.
	stopGrace = 10 * time.Second
)

type runRecord struct {
	PID     int    `json:"pid"`
	Started string `json:"started"`
}

func (r *Runner) dir(name string) string { return filepath.Join(r.Dir, name) }

func (r *Runner) answers(ctx context.Context, url string) bool {
	if r.Probe != nil {
		return r.Probe(ctx, url)
	}
	return Answers(ctx, url)
}

// Status reports on a server. It changes nothing.
func (r *Runner) Status(ctx context.Context, s Server) Status {
	st := Status{State: Stopped}
	up := r.answers(ctx, s.URL)
	if rec, alive := r.running(s.Name); alive {
		st.PID, st.Started, st.Log = rec.PID, rec.Started, filepath.Join(r.dir(s.Name), logFile)
		st.State = Starting
		if up {
			st.State = Ready
		}
		return st
	}
	if up {
		st.State = External
	}
	return st
}

// Start starts a server unless it is running already, and returns without
// waiting for it to be ready: ask Status for that. Starting a server that
// runs, or whose address something else already answers at, changes nothing.
func (r *Runner) Start(ctx context.Context, s Server) (Status, error) {
	if len(s.Command) == 0 {
		return Status{}, errors.New("this provider has no command, so Groundstop cannot start it")
	}
	// Nothing to do if Groundstop runs the server already. And if it does
	// not, yet something answers at the address, a second server would only
	// fight the first for the port.
	if st := r.Status(ctx, s); st.State != Stopped {
		return st, nil
	}
	rec, err := r.server(s.Name).start(s.Command)
	if errors.Is(err, flock.ErrLocked) {
		return r.Status(ctx, s), nil // another start got there first
	}
	if err != nil {
		return Status{}, err
	}
	return Status{State: Starting, PID: rec.PID, Started: rec.Started, Log: r.server(s.Name).logPath()}, nil
}

// Stop ends a server Groundstop started, and everything that server
// started. It reports false when Groundstop runs no such server; a server
// it did not start is never stopped.
func (r *Runner) Stop(name string) (bool, error) {
	return r.server(name).stop("the server " + name)
}

// Tail returns the last lines of a server's output, for saying why a start
// failed.
func (r *Runner) Tail(name string, lines int) string {
	return r.server(name).tail(lines)
}

// running reports whether a server Groundstop started is alive, and its
// record. Holding the lock proves there is none.
func (r *Runner) running(name string) (runRecord, bool) {
	return r.server(name).running()
}

// Busy reports whether Groundstop runs anything for this name: its model
// server or a download.
func (r *Runner) Busy(name string) bool {
	_, server := r.server(name).running()
	_, download := r.download(name).running()
	return server || download
}

// server and download are the jobs of one name. A download lives in a
// folder inside the server's, so that one name has one folder.
func (r *Runner) server(name string) job {
	return job{dir: r.dir(name), log: logFile}
}

func (r *Runner) download(name string) job {
	return job{dir: filepath.Join(r.dir(name), "download"), log: downloadLog}
}

// job is one detached process with a folder of its own: its lock, its
// record and its output. Model servers and downloads are both jobs.
type job struct {
	dir string
	log string // the output file's name inside dir
}

func (j job) logPath() string { return filepath.Join(j.dir, j.log) }

// start runs argv as a process in a session of its own that holds the job's
// lock. It fails with flock.ErrLocked when the job runs already. env is
// added to this process's environment for the new one, as "NAME=value".
func (j job) start(argv []string, env ...string) (runRecord, error) {
	if err := os.MkdirAll(j.dir, 0o700); err != nil {
		return runRecord{}, err
	}
	lock, err := flock.TryLock(filepath.Join(j.dir, lockFile))
	if err != nil {
		return runRecord{}, err
	}
	defer lock.Close() // the process holds its own reference by then
	logf, err := os.OpenFile(j.logPath(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return runRecord{}, err
	}
	defer logf.Close()

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = j.dir
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.ExtraFiles = []*os.File{lock} // the process, and what it starts, hold the lock
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return runRecord{}, fmt.Errorf("start %s: %w", argv[0], err)
	}
	// Collect the exit status when it comes, so a process that ends while
	// this one lives does not linger as a defunct process.
	go func() { _ = cmd.Wait() }()

	rec := runRecord{PID: cmd.Process.Pid, Started: time.Now().UTC().Format(time.RFC3339)}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(j.dir, runFile), b, 0o600); err != nil {
		return runRecord{}, err
	}
	return rec, nil
}

// stop ends the job's process group. It reports false when nothing runs.
func (j job) stop(what string) (bool, error) {
	rec, alive := j.running()
	if !alive {
		return false, nil
	}
	// The record must name a process that leads its own group, as the
	// process start made does. Anything else is not signalled.
	if pgid, err := syscall.Getpgid(rec.PID); rec.PID <= 1 || err != nil || pgid != rec.PID {
		return false, fmt.Errorf("%s is running, but its record does not name its process; see %s", what, j.dir)
	}
	// The process leads a group of its own. Signalling the group reaches
	// what it started too, such as a server behind a launch script.
	//
	// Gone means the lock is free and no process of the group is left: a
	// program may drop the lock it inherited and keep running. Splash's
	// launcher does; measured 2026-12-15, its server outlived the lock by
	// four minutes after SIGTERM, holding 40 GB of GPU memory, and the next
	// model to start ran out of it.
	_ = syscall.Kill(-rec.PID, syscall.SIGTERM)
	if !j.waitGroupGone(rec.PID, stopGrace) {
		_ = syscall.Kill(-rec.PID, syscall.SIGKILL)
		if !j.waitGroupGone(rec.PID, 5*time.Second) {
			return false, fmt.Errorf("%s (process %d) did not stop", what, rec.PID)
		}
	}
	_ = os.Remove(filepath.Join(j.dir, runFile))
	return true, nil
}

// groupAlive reports whether any process of the group pgid is left.
func groupAlive(pgid int) bool {
	return syscall.Kill(-pgid, 0) == nil
}

// waitGroupGone waits until the job's lock is free and its process group
// is empty.
func (j job) waitGroupGone(pgid int, patience time.Duration) bool {
	deadline := time.Now().Add(patience)
	for {
		if _, alive := j.running(); !alive && !groupAlive(pgid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// running reports whether the job's process is alive, and its record.
// Holding the lock proves there is none.
//
// A process that dropped the lock it inherited still counts while the
// group it leads is alive and is the one the record names: started then,
// not a later process that got the same number.
func (j job) running() (runRecord, bool) {
	var rec runRecord
	b, recErr := os.ReadFile(filepath.Join(j.dir, runFile))
	if recErr == nil {
		_ = json.Unmarshal(b, &rec)
	}
	if flock.Held(filepath.Join(j.dir, lockFile)) {
		return rec, true
	}
	if recErr != nil || rec.PID <= 1 {
		return runRecord{}, false
	}
	if pgid, err := syscall.Getpgid(rec.PID); err != nil || pgid != rec.PID || !startedAround(rec.PID, rec.Started) {
		return runRecord{}, false
	}
	return rec, true
}

// startedAround reports whether process pid started within a minute of
// the time a record gives.
func startedAround(pid int, started string) bool {
	when, err := time.Parse(time.RFC3339, started)
	if err != nil {
		return false
	}
	out, err := exec.Command("/bin/ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	t, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.Join(strings.Fields(string(out)), " "), time.Local)
	if err != nil {
		return false
	}
	d := t.Sub(when)
	return d > -time.Minute && d < time.Minute
}

func (j job) waitGone(patience time.Duration) bool {
	deadline := time.Now().Add(patience)
	for {
		if _, alive := j.running(); !alive {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// tail returns the last lines of the job's output.
func (j job) tail(lines int) string {
	f, err := os.Open(j.logPath())
	if err != nil {
		return ""
	}
	defer f.Close()
	const most = 64 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > most {
		_, _ = f.Seek(fi.Size()-most, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, most))
	all := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}

// probeClient asks a local server one short question. It follows no
// redirect: a model server has no reason to send the host elsewhere.
var probeClient = &http.Client{
	Timeout:       2 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Answers reports whether a model server is ready at a base URL. It asks
// /health, which llama-server answers with 200 only once the model is
// loaded, and falls back to /v1/models for servers that have no /health.
func Answers(ctx context.Context, baseURL string) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1"), "/")
	switch get(ctx, base+"/health") {
	case http.StatusOK:
		return true
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return get(ctx, base+"/v1/models") == http.StatusOK
	}
	return false
}

// get returns the status of one GET, or 0 when nothing answered.
func get(ctx context.Context, url string) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

// Running reports whether Groundstop runs a model server for this name:
// one it started that is still alive, loading or ready. A server it did not
// start is never counted.
func (r *Runner) Running(name string) bool {
	_, alive := r.running(name)
	return alive
}

// LogPath is where a server's output goes. The file stays when the server
// stops, until the next start replaces it, so it also says why a server
// that was started is not running.
func (r *Runner) LogPath(name string) string { return r.server(name).logPath() }

// LogChunk is a part of a server's output.
type LogChunk struct {
	// Text is the output from byte From up to byte To.
	Text string
	From int64
	To   int64
	// Size is how long the output is now.
	Size int64
}

// ReadLog returns a server's output from the byte offset after, at most max
// bytes of it. With after < 0 it returns the last max bytes instead,
// starting at a whole line. An offset beyond the end means the output was
// started again by a new run, and reading starts over at its beginning. It
// fails with an error that wraps os.ErrNotExist when the server never had
// any output.
func (r *Runner) ReadLog(name string, after, max int64) (LogChunk, error) {
	f, err := os.Open(r.server(name).logPath())
	if err != nil {
		return LogChunk{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return LogChunk{}, err
	}
	size := fi.Size()
	from := after
	switch {
	case after < 0:
		from = size - max
	case after > size:
		from = 0
	}
	if from < 0 {
		from = 0
	}
	n := size - from
	if n > max {
		n = max
	}
	buf := make([]byte, n)
	read, err := f.ReadAt(buf, from)
	if err != nil && !errors.Is(err, io.EOF) {
		return LogChunk{}, err
	}
	buf = buf[:read]
	to := from + int64(read)
	if after < 0 && from > 0 {
		// A tail starts at a line, not in the middle of one.
		if i := strings.IndexByte(string(buf), '\n'); i >= 0 {
			buf, from = buf[i+1:], from+int64(i+1)
		}
	}
	return LogChunk{Text: strings.ToValidUTF8(string(buf), "�"), From: from, To: to, Size: size}, nil
}
