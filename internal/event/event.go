// Package event implements the per-sandbox event log (SPEC section 10): an
// append-only file of JSON lines whose sequence numbers have no gaps.
//
// The log has one writer at a time: whoever holds the sandbox lock. That is
// the supervisor while it lives, and briefly the daemon when it records that
// a supervisor died.
package event

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Version is the value of "v" in every event.
const Version = 1

// Event types (SPEC section 10). Types are constants chosen by the host; a
// guest can never introduce one.
const (
	TypeSandboxState       = "sandbox.state"
	TypeSandboxNamed       = "sandbox.named"
	TypeWorkspaceBaseline  = "workspace.baseline"
	TypeWorkspaceChangeset = "workspace.changeset"
	TypeWorkspaceApplied   = "workspace.applied"
	TypeWorkspaceDiscarded = "workspace.discarded"
	TypeNetDecision        = "net.decision"
	TypeModelCall          = "model.call"
	TypePolicyChanged      = "policy.changed"
	TypeUserMessage        = "user.message"
	TypeAgentMessage       = "agent.message"
	TypeAgentTool          = "agent.tool"
	TypeAgentApproval      = "agent.approval"
	TypeLimitHit           = "limit.hit"
)

// GuestKey is the one key in an event's data under which values that came
// from the guest may appear.
const GuestKey = "guest"

// File names inside a sandbox directory.
const (
	CurrentFile  = "events.jsonl"
	PreviousFile = "events.1.jsonl"
)

// DefaultMaxBytes is the size at which the log rotates. One older segment is
// kept, so a sandbox's log uses at most twice this much disk.
const DefaultMaxBytes = 64 << 20

// MaxLineBytes is the largest event the log accepts.
const MaxLineBytes = 256 << 10

// Event is one line of the log.
type Event struct {
	V       int            `json:"v"`
	Seq     uint64         `json:"seq"`
	T       string         `json:"t"`
	Sandbox string         `json:"sandbox"`
	Type    string         `json:"type"`
	Data    map[string]any `json:"data"`
}

// Options configure a Log.
type Options struct {
	// MaxBytes is the size at which the log rotates. Zero means DefaultMaxBytes.
	MaxBytes int64
	// Now returns the time written to events. Nil means time.Now.
	Now func() time.Time
}

// Log appends events to a sandbox's log.
type Log struct {
	mu      sync.Mutex
	dir     string
	sandbox string
	f       *os.File
	size    int64
	seq     uint64
	max     int64
	now     func() time.Time
}

// Open opens the log in a sandbox directory for appending. It finds the last
// sequence number already written, and removes a final line that was cut off
// when a previous writer died in the middle of a write.
func Open(dir, sandbox string, opt Options) (*Log, error) {
	l := &Log{dir: dir, sandbox: sandbox, max: opt.MaxBytes, now: opt.Now}
	if l.max <= 0 {
		l.max = DefaultMaxBytes
	}
	if l.now == nil {
		l.now = time.Now
	}
	path := filepath.Join(dir, CurrentFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	seq, size, err := recoverTail(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("event log %s: %w", path, err)
	}
	if size == 0 {
		// A fresh segment: the numbering continues from the previous one.
		if pf, perr := os.Open(filepath.Join(dir, PreviousFile)); perr == nil {
			seq, _, err = lastSeq(pf)
			pf.Close()
			if err != nil {
				f.Close()
				return nil, fmt.Errorf("event log %s: %w", PreviousFile, err)
			}
		}
	}
	l.f, l.size, l.seq = f, size, seq
	return l, nil
}

// Seq returns the sequence number of the last event written.
func (l *Log) Seq() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seq
}

// Append writes one event. host holds values the host made itself. guest
// holds values that came from the guest; they are stored under the key
// "guest" and nowhere else. A host map that tries to use that key is refused.
func (l *Log) Append(typ string, host, guest map[string]any) (Event, error) {
	data := make(map[string]any, len(host)+1)
	for k, v := range host {
		if k == GuestKey {
			return Event{}, errors.New(`event: host data must not use the key "guest"`)
		}
		data[k] = v
	}
	if guest != nil {
		data[GuestKey] = guest
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return Event{}, errors.New("event: log is closed")
	}
	ev := Event{
		V:       Version,
		Seq:     l.seq + 1,
		T:       l.now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Sandbox: l.sandbox,
		Type:    typ,
		Data:    data,
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return Event{}, err
	}
	if len(line)+1 > MaxLineBytes {
		return Event{}, fmt.Errorf("event: %s event of %d bytes exceeds the limit of %d", typ, len(line), MaxLineBytes)
	}
	line = append(line, '\n')
	if l.size > 0 && l.size+int64(len(line)) > l.max {
		if err := l.rotate(); err != nil {
			return Event{}, err
		}
	}
	n, err := l.f.Write(line)
	if err != nil {
		// Take back a partial line, so the next event does not follow half of
		// this one. If that fails too, Open repairs the tail next time.
		if n > 0 {
			_ = l.f.Truncate(l.size)
		}
		return Event{}, err
	}
	l.size += int64(n)
	l.seq = ev.Seq
	return ev, nil
}

// rotate moves the current segment aside, replacing the older one, and
// starts a new segment. Sequence numbers continue.
func (l *Log) rotate() error {
	cur := filepath.Join(l.dir, CurrentFile)
	if err := os.Rename(cur, filepath.Join(l.dir, PreviousFile)); err != nil {
		return err
	}
	f, err := os.OpenFile(cur, os.O_RDWR|os.O_CREATE|os.O_APPEND|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	l.f.Close()
	l.f, l.size = f, 0
	return nil
}

// Close closes the log.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// recoverTail finds the last sequence number in f and cuts off a final line
// that has no newline. It returns the sequence number and the size of f.
func recoverTail(f *os.File) (seq uint64, size int64, err error) {
	seq, valid, err := lastSeq(f)
	if err != nil {
		return 0, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	if fi.Size() != valid {
		if err := f.Truncate(valid); err != nil {
			return 0, 0, err
		}
	}
	return seq, valid, nil
}

// lastSeq returns the sequence number of the last complete line in f and the
// offset just after that line.
func lastSeq(f *os.File) (seq uint64, valid int64, err error) {
	fi, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	size := fi.Size()
	if size == 0 {
		return 0, 0, nil
	}
	// Read backwards in growing chunks until the chunk holds a complete line.
	chunk := int64(64 << 10)
	for {
		if chunk > size {
			chunk = size
		}
		buf := make([]byte, chunk)
		if _, err := f.ReadAt(buf, size-chunk); err != nil && err != io.EOF {
			return 0, 0, err
		}
		end := bytes.LastIndexByte(buf, '\n')
		if end < 0 {
			if chunk == size {
				return 0, 0, nil // no complete line at all
			}
			chunk *= 4
			continue
		}
		start := bytes.LastIndexByte(buf[:end], '\n') + 1
		if start == 0 && chunk < size {
			chunk *= 4 // the last line starts before this chunk
			continue
		}
		var head struct {
			Seq uint64 `json:"seq"`
		}
		if err := json.Unmarshal(buf[start:end], &head); err != nil || head.Seq == 0 {
			return 0, 0, errors.New("the last line is not an event; refusing to continue the numbering")
		}
		return head.Seq, size - chunk + int64(end) + 1, nil
	}
}
