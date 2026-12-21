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

// NewGroup makes cmd the leader of a process group of its own, so that it
// and everything it starts can be signalled at once with SignalGroup.
func NewGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// SignalGroup sends sig to every process of the group whose leader is pid.
// A group that no longer exists is not an error.
func SignalGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	err := syscall.Kill(-pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
