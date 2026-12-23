package event

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// IsUse reports whether an event of this type means the sandbox was used: a
// message, or the agent at work on one. Starting and stopping a sandbox,
// renaming it, changing its seal and reviewing its changes are not use, so
// that a stop of everything at once does not make every sandbox recent.
func IsUse(typ string) bool {
	switch typ {
	case TypeUserMessage, TypeAgentMessage, TypeAgentTool, "agent.tool.result", "agent.thinking", "agent.turn":
		return true
	}
	return false
}

// LastUse returns the time of the latest event in a sandbox's log that is a
// use of it, or "" when the log has none. It reads backwards from the end,
// so it is quick unless a sandbox did much else since.
func LastUse(dir string) (string, error) {
	for _, name := range []string{CurrentFile, PreviousFile} {
		t, err := lastUse(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if t != "" {
			return t, nil
		}
	}
	return "", nil
}

func lastUse(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	// tail is the start of a line whose beginning lies before what was read.
	var tail []byte
	buf := make([]byte, 256<<10)
	for end := fi.Size(); end > 0; {
		n := min(int64(len(buf)), end)
		end -= n
		if _, err := f.ReadAt(buf[:n], end); err != nil && err != io.EOF {
			return "", err
		}
		chunk := append(append(make([]byte, 0, int(n)+len(tail)), buf[:n]...), tail...)
		for {
			i := bytes.LastIndexByte(chunk, '\n')
			if i < 0 {
				break
			}
			if t := useTime(chunk[i+1:]); t != "" {
				return t, nil
			}
			chunk = chunk[:i]
		}
		if len(chunk) > 2*MaxLineBytes {
			chunk = nil // not a line this log could have written
		}
		tail = chunk
	}
	return useTime(tail), nil
}

// useTime is the time of a log line that is a use, or "". A line cut off in
// the middle is no JSON, and is passed over.
func useTime(line []byte) string {
	if len(line) == 0 {
		return ""
	}
	var ev struct {
		T    string `json:"t"`
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &ev) != nil || !IsUse(ev.Type) {
		return ""
	}
	return ev.T
}
