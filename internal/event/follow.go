package event

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// PollInterval is how often Follow looks for new events. The log is a plain
// file, so following it needs no connection to the supervisor and keeps
// working after the supervisor is gone.
const PollInterval = 100 * time.Millisecond

// Line is one event as it sits in the log.
type Line struct {
	Seq  uint64
	Type string
	// Raw is the JSON object without the newline. It is valid only during
	// the call that delivers it.
	Raw []byte
}

// Follow calls fn for every event with a sequence number above after, in
// order. With follow false it returns at the end of the log. With follow true
// it waits for more events until ctx is done or the sandbox directory is
// removed.
func Follow(ctx context.Context, dir string, after uint64, follow bool, fn func(Line) error) error {
	last := after
	emit := func(raw []byte) error {
		var head struct {
			Seq  uint64 `json:"seq"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &head); err != nil || head.Seq <= last {
			return nil
		}
		last = head.Seq
		return fn(Line{Seq: head.Seq, Type: head.Type, Raw: raw})
	}

	curPath := filepath.Join(dir, CurrentFile)
	prevPath := filepath.Join(dir, PreviousFile)
	var cur *os.File
	defer func() {
		if cur != nil {
			cur.Close()
		}
	}()
	var pending []byte

	for {
		if cur == nil {
			// Open the current segment first and read the previous one
			// second. If the log rotates in between, the open file is the one
			// that became the previous segment, and nothing is missed.
			f, err := os.Open(curPath)
			switch {
			case err == nil:
				cur, pending = f, pending[:0]
			case !errors.Is(err, os.ErrNotExist):
				return err
			}
			if pf, err := os.Open(prevPath); err == nil {
				var rest []byte
				err = drain(pf, &rest, emit)
				pf.Close()
				if err != nil {
					return err
				}
			}
		}
		if cur != nil {
			if err := drain(cur, &pending, emit); err != nil {
				return err
			}
			if rotated(cur, curPath) {
				// Read what was written before the rename, then start over on
				// the new segment without waiting.
				if err := drain(cur, &pending, emit); err != nil {
					return err
				}
				cur.Close()
				cur = nil
				if _, err := os.Stat(curPath); err == nil {
					continue
				}
			}
		}
		if !follow {
			return nil
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(PollInterval):
		}
	}
}

// rotated reports whether the file at path is no longer the open file f.
func rotated(f *os.File, path string) bool {
	open, err := f.Stat()
	if err != nil {
		return true
	}
	now, err := os.Stat(path)
	if err != nil {
		return true
	}
	return !os.SameFile(open, now)
}

// drain reads f to its end and hands every complete line to emit. A final
// part of a line stays in pending until the rest of it has been written.
func drain(f *os.File, pending *[]byte, emit func([]byte) error) error {
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			*pending = append(*pending, buf[:n]...)
			for {
				i := bytes.IndexByte(*pending, '\n')
				if i < 0 {
					break
				}
				if i > 0 {
					if err := emit((*pending)[:i]); err != nil {
						return err
					}
				}
				*pending = (*pending)[i+1:]
			}
			if len(*pending) > 2*MaxLineBytes {
				*pending = (*pending)[:0] // not a line this log could have written
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// ReadAll returns every event in a sandbox's log, oldest first. It is meant
// for tests and small logs.
func ReadAll(dir string) ([]Event, error) {
	var out []Event
	err := Follow(context.Background(), dir, 0, false, func(l Line) error {
		var ev Event
		if err := json.Unmarshal(l.Raw, &ev); err != nil {
			return err
		}
		out = append(out, ev)
		return nil
	})
	return out, err
}
