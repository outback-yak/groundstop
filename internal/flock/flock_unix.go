//go:build unix

// Package flock gives one process at a time ownership of a file. Groundstop
// uses it so that a sandbox has at most one supervisor and a state directory
// at most one daemon. The lock belongs to the open file, so the kernel
// releases it when the owner dies, however it dies.
package flock

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// ErrLocked means another process holds the lock.
var ErrLocked = errors.New("locked by another process")

// TryLock takes the lock on path without waiting. The lock is held until the
// returned file is closed or the process exits.
func TryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return f, nil
}

// Lock takes the lock on path, waiting up to wait for whoever holds it. It
// is for a short piece of work that others do too, such as an edit of a
// file: ErrLocked after wait means someone has held it for all that time.
func Lock(path string, wait time.Duration) (*os.File, error) {
	deadline := time.Now().Add(wait)
	for {
		f, err := TryLock(path)
		if !errors.Is(err, ErrLocked) || time.Now().After(deadline) {
			return f, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Adopt wraps a lock that was taken by the parent process and passed down as
// an open file descriptor. It marks the descriptor close-on-exec so that it
// is not passed on to this process's own children.
func Adopt(fd uintptr, name string) (*os.File, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(int(fd), &st); err != nil {
		return nil, err
	}
	syscall.CloseOnExec(int(fd))
	return os.NewFile(fd, name), nil
}

// Held reports whether another process holds the lock on path, without
// taking it for longer than the question takes. A file that does not exist
// is not held.
//
// A lock belongs to an open file, and a process being started holds a copy
// of every open file of its parent until it begins its own program. Asking
// with TryLock while this process starts another one can therefore leave
// the lock looking held for a moment after it was let go. Held keeps
// process starts out for as long as its own file is open.
func Held(path string) bool {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err != syscall.EINTR {
			break
		}
	}
	return errors.Is(err, syscall.EWOULDBLOCK)
}
