package logfile

import "syscall"

// dup makes the descriptor to another name for the file of from. Dup3 is
// the call every Linux architecture has.
func dup(from, to int) error { return syscall.Dup3(from, to, 0) }
