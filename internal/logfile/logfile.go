//go:build unix

// Package logfile keeps the files that Groundstop's own processes write
// their output to from growing without end. A log is one file and at most
// one earlier file beside it, named with ".1": when the file passes its
// size, it becomes the earlier one and a new file is started.
//
// These are the processes' own words, never a guest's: what a guest says
// goes to the sandbox's event log, which has bounds of its own.
package logfile

import (
	"os"
	"sync"
	"time"
)

// Previous is what is added to a log's name for the one earlier file.
const Previous = ".1"

// Sizes of Groundstop's logs.
const (
	DaemonMax     = 16 << 20
	SupervisorMax = 8 << 20
	EngineMax     = 8 << 20
)

// Turn makes the file at path the earlier one when it is larger than max,
// replacing the earlier one there was. It is for a log that is opened for
// appending right after: by the process that starts the one that writes
// it. A file that is not there, or is small enough, is left alone.
func Turn(path string, max int64) error {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= max {
		return nil
	}
	return os.Rename(path, path+Previous)
}

// Keep watches the file this process's own output goes to, which is at
// path, and turns it when it passes max: the file becomes the earlier one,
// and this process's standard output and error are pointed at a new file
// of the same name. It looks at once and then every interval, until stop
// is called. Nothing is done while the process's standard error is not
// that file: a daemon started in a terminal writes to the terminal.
//
// stop returns once no turn is under way and none will start, so that
// what the process writes after it goes to the file of that name, and a
// process that exits after it does not leave a log renamed with no new
// file in its place.
//
// A process this one started with the same output keeps the file it was
// given, which is the earlier one after a turn.
func Keep(path string, max int64, interval time.Duration) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	var once sync.Once
	go func() {
		defer close(finished)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			_, _ = turnOwn(path, max)
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	}()
	return func() {
		once.Do(func() { close(done) })
		<-finished
	}
}

// turnOwn turns the log at path when it is this process's standard error
// and larger than max, and reports whether it did.
func turnOwn(path string, max int64) (bool, error) {
	onDisk, err := os.Stat(path)
	if err != nil {
		return false, nil
	}
	own, err := os.Stderr.Stat()
	if err != nil || !os.SameFile(onDisk, own) || onDisk.Size() <= max {
		return false, nil
	}
	if err := os.Rename(path, path+Previous); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return false, err
	}
	defer f.Close()
	// Standard output too, when it went to the same file.
	if out, err := os.Stdout.Stat(); err == nil && os.SameFile(out, own) {
		if err := dup(int(f.Fd()), int(os.Stdout.Fd())); err != nil {
			return false, err
		}
	}
	if err := dup(int(f.Fd()), int(os.Stderr.Fd())); err != nil {
		return false, err
	}
	return true, nil
}
