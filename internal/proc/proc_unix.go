//go:build unix

// Package proc holds the few process operations that differ by platform.
package proc

import (
	"errors"
	"os/exec"
	"syscall"
)

// Detach makes cmd the leader of a new session, so that it keeps running
// when its parent exits or the parent's terminal sends an interrupt. The
// daemon starts every supervisor this way.
func Detach(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

// Alive reports whether a process with this identifier exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
