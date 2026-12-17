package supervisor

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/logfile"
	"github.com/outback-yak/groundstop/internal/store"
)

// Command is the hidden subcommand of the groundstop binary that runs a
// supervisor. The daemon re-executes the binary with it, once per sandbox.
const Command = "supervisor"

// LockFD is the file descriptor on which the daemon passes the sandbox
// lock to a supervisor it starts: the first one after standard error.
const LockFD = 3

// Main is the body of the hidden supervisor subcommand. It returns the
// process's exit status: 0 if the sandbox ended stopped, 1 otherwise.
func Main(args []string) int {
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "", "sandbox directory")
	lockFD := fs.Int("lock-fd", -1, "file descriptor that holds the sandbox lock")
	if err := fs.Parse(args); err != nil || *dir == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "supervisor: this command is started by the daemon, not by hand")
		return 2
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "supervisor:", err)
		return 1
	}

	// One supervisor per sandbox: whoever holds the lock is it. The daemon
	// takes the lock before it starts us and hands it over, so there is no
	// moment at which a starting sandbox looks abandoned.
	var lock *os.File
	if *lockFD >= 0 {
		lock, err = flock.Adopt(uintptr(*lockFD), store.LockFile)
	} else {
		lock, err = flock.TryLock(filepath.Join(abs, store.LockFile))
	}
	if errors.Is(err, flock.ErrLocked) {
		fmt.Fprintln(os.Stderr, "supervisor: this sandbox already has a supervisor")
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "supervisor: sandbox lock:", err)
		return 1
	}

	// The supervisor's own log, which the daemon pointed its output at, is
	// kept within a size with one earlier file.
	stopLog := logfile.Keep(filepath.Join(abs, store.SupervisorLog), logfile.SupervisorMax, time.Minute)
	defer stopLog()

	s, err := New(abs, lock)
	if err != nil {
		fmt.Fprintln(os.Stderr, "supervisor:", err)
		writeFailure(abs, err.Error())
		return 1
	}

	// An interrupt or a request to terminate stops the sandbox in order.
	// A hang-up is ignored: a supervisor has no terminal to lose.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	signal.Ignore(syscall.SIGHUP)
	go func() {
		<-signals
		s.RequestStop()
	}()

	s.logf.Printf("started, pid %d, driver %q", os.Getpid(), s.meta.Driver)
	if err := s.Run(drivers.Open); err != nil {
		s.logf.Printf("ended: %v", err)
		if !s.finalStateWritten() {
			writeFailure(abs, err.Error())
		}
		return 1
	}
	s.logf.Printf("ended: sandbox stopped")
	return 0
}

func (s *Supervisor) finalStateWritten() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// writeFailure records a failure that happened before the supervisor could
// write events, so that the sandbox does not look as if it were starting.
func writeFailure(dir, reason string) {
	_ = store.WriteState(dir, store.State{
		State: store.StateFailed, StateSource: store.SourceHost, Error: reason,
		Machine: store.MachineOff, Updated: store.Now(), SupervisorPID: os.Getpid(),
	})
}
