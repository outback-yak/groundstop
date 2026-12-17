package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/outback-yak/groundstop/internal/proc"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// startSupervisor re-executes the binary as the supervisor of one sandbox.
//
// The supervisor is detached into its own session, so it survives the
// daemon. It inherits the sandbox lock on a fixed file descriptor: the lock
// passes from the daemon to the supervisor without ever being free in
// between. Its output goes to a log file in the sandbox directory.
func startSupervisor(exe string, exeArgs []string, workDir, sandboxDir string, lock *os.File) error {
	logf, err := os.OpenFile(filepath.Join(sandboxDir, store.SupervisorLog), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()

	args := append(append([]string{}, exeArgs...),
		supervisor.Command, "--dir", sandboxDir, "--lock-fd", fmt.Sprint(supervisor.LockFD))
	cmd := exec.Command(exe, args...)
	cmd.Dir = workDir
	cmd.Stdin = nil
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.ExtraFiles = []*os.File{lock} // becomes file descriptor 3 in the child
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the supervisor: %w", err)
	}
	// Collect the exit status when it comes, so a supervisor that ends while
	// this daemon lives does not linger as a defunct process. Nothing is
	// done with the result: the sandbox directory is the record.
	go func() { _ = cmd.Wait() }()
	return nil
}
