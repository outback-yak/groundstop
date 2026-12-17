package logfile

import "syscall"

// dup makes the descriptor to another name for the file of from.
func dup(from, to int) error { return syscall.Dup2(from, to) }
