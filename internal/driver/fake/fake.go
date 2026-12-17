// Package fake is a driver that runs a plain local process where a virtual
// machine should be. It exists so that the process model (daemon, one
// supervisor per sandbox, the event log, the hostile-guest reader) can be
// built and tested before a real driver exists.
//
// It provides no isolation of any kind. It is selected only by tests or by
// starting the daemon with --driver fake, and every place that shows a
// sandbox of this driver shows Warning.
package fake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/outback-yak/groundstop/internal/driver"
)

// Name selects this driver.
const Name = "fake"

// Warning is shown wherever the fake driver is in use.
const Warning = "the fake driver runs a plain local process, not a virtual machine: it provides NO isolation"

// GuestCommand is the hidden subcommand of the groundstop binary that plays
// the guest.
const GuestCommand = "fake-guest"

// PIDFile is where the fake driver records the process identifier of the
// stand-in guest, inside the sandbox directory.
const PIDFile = "fake-guest.pid"

// Driver is the fake driver.
type Driver struct {
	// Exe and Args start the stand-in guest. By default that is this same
	// binary with the fake-guest subcommand.
	Exe  string
	Args []string
}

// New returns a fake driver that re-executes the running binary as the guest.
func New() (*Driver, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return &Driver{Exe: exe, Args: []string{GuestCommand}}, nil
}

// Info implements driver.Driver.
func (d *Driver) Info() driver.Info { return info }

// Create implements driver.Driver.
func (d *Driver) Create(_ context.Context, cfg driver.Config) (driver.Machine, error) {
	if cfg.Mount != nil {
		return nil, errors.New("the fake driver does not offer mount mode")
	}
	return &machine{d: d, cfg: cfg, exit: make(chan driver.Exit, 1)}, nil
}

// Destroy implements driver.Driver. The fake driver keeps nothing outside
// the sandbox directory, which the caller removes.
func (d *Driver) Destroy(context.Context, driver.Config) error { return nil }

type machine struct {
	d   *Driver
	cfg driver.Config

	mu      sync.Mutex
	cmd     *exec.Cmd
	control *pipePair
	exit    chan driver.Exit
	done    chan struct{}
}

// pipePair is the control channel: the guest's standard output to read
// from, its standard input to write to.
type pipePair struct {
	r *os.File
	w *os.File
}

func (p *pipePair) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *pipePair) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipePair) Close() error {
	err := p.w.Close()
	if err2 := p.r.Close(); err == nil {
		err = err2
	}
	return err
}

func (m *machine) Start(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != nil {
		return errors.New("the machine was already started")
	}
	// Two pipes stand in for the control channel.
	guestIn, hostOut, err := os.Pipe()
	if err != nil {
		return err
	}
	hostIn, guestOut, err := os.Pipe()
	if err != nil {
		guestIn.Close()
		hostOut.Close()
		return err
	}
	cmd := exec.Command(m.d.Exe, m.d.Args...)
	cmd.Stdin = guestIn
	cmd.Stdout = guestOut
	cmd.Stderr = nil // discarded: a guest's console is guest output too
	cmd.Dir = string(filepath.Separator)
	// The guest starts with an empty environment. Nothing from the host's
	// environment, where secrets live, is passed on.
	cmd.Env = []string{"GROUNDSTOP_FAKE_GUEST=1"}
	if err := cmd.Start(); err != nil {
		guestIn.Close()
		hostOut.Close()
		hostIn.Close()
		guestOut.Close()
		return fmt.Errorf("start the stand-in guest: %w", err)
	}
	guestIn.Close()
	guestOut.Close()
	m.cmd = cmd
	m.control = &pipePair{r: hostIn, w: hostOut}
	m.done = make(chan struct{})
	_ = os.WriteFile(filepath.Join(m.cfg.Dir, PIDFile), []byte(fmt.Sprintf("%d\n", cmd.Process.Pid)), 0o600)

	go func() {
		err := cmd.Wait()
		ex := driver.Exit{Code: cmd.ProcessState.ExitCode()}
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			ex.Err = err
		}
		close(m.done)
		m.exit <- ex
	}()
	return nil
}

func (m *machine) Control() io.ReadWriteCloser { return m.control }

func (m *machine) Wait() <-chan driver.Exit { return m.exit }

func (m *machine) Stop(ctx context.Context) error {
	m.mu.Lock()
	cmd, done := m.cmd, m.done
	m.mu.Unlock()
	if cmd == nil {
		return nil
	}
	_ = cmd.Process.Signal(os.Interrupt)
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}
	_ = cmd.Process.Kill()
	<-done
	return nil
}

func (m *machine) Kill() error {
	m.mu.Lock()
	cmd := m.cmd
	m.mu.Unlock()
	if cmd == nil {
		return nil
	}
	return cmd.Process.Kill()
}
