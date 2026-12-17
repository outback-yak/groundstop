package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/event"
)

// The overview's activity feed. It is asked for every couple of seconds, so
// it reads the end of each event log, never the whole file: a busy sandbox's
// log grows to tens of megabytes.

const (
	// tailChunk is how much of a log is read at a time, from the end.
	tailChunk = 64 << 10
	// tailMost is the most read from one log file for the feed. A run of
	// very large events (long answers, thinking) may leave the feed with
	// fewer of them, which is better than reading megabytes per request.
	tailMost = 1 << 20
	// guestTextMost is the longest guest text the feed carries (docs/API.md).
	guestTextMost = 200
)

// tailEvents returns up to n of a sandbox's latest events, oldest first,
// from the current log segment and, if that holds too few, the one before.
func tailEvents(dir string, n int) []event.Event {
	evs := tailFile(filepath.Join(dir, event.CurrentFile), n)
	if len(evs) < n {
		older := tailFile(filepath.Join(dir, event.PreviousFile), n-len(evs))
		evs = append(older, evs...)
	}
	return evs
}

// tailFile reads complete lines backwards from the end of one log file.
func tailFile(path string, n int) []event.Event {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	end := fi.Size()
	var buf []byte
	read := int64(0)
	for {
		start := end - tailChunk
		if start < 0 {
			start = 0
		}
		chunk := make([]byte, end-start)
		if _, err := f.ReadAt(chunk, start); err != nil && err != io.EOF {
			return nil
		}
		buf = append(chunk, buf...)
		read += end - start
		end = start
		// Enough when the buffer holds n complete lines after its first,
		// which may be cut off.
		if end == 0 || bytes.Count(buf, []byte{'\n'}) > n || read >= tailMost {
			break
		}
	}
	lines := bytes.Split(buf, []byte{'\n'})
	if end > 0 {
		lines = lines[1:] // the first is cut off
	}
	var out []event.Event
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		var ev event.Event
		if len(lines[i]) == 0 || json.Unmarshal(lines[i], &ev) != nil || ev.Type == "" {
			continue // a line being written, or one cut off
		}
		out = append(out, ev)
	}
	// Oldest first, as in the log.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// describeEvent says in a few words what an event was. The first answer is
// the host's own words and is made only from what the host wrote; the
// second is the guest's words, clipped, kept apart so an interface can show
// them as the guest's.
func describeEvent(ev event.Event) (text, guestText string) {
	host := ev.Data
	guest, _ := host[event.GuestKey].(map[string]any)
	str := func(m map[string]any, key string) string { s, _ := m[key].(string); return s }
	num := func(m map[string]any, key string) (float64, bool) { f, ok := m[key].(float64); return f, ok }
	yes := func(m map[string]any, key string) bool { b, _ := m[key].(bool); return b }
	count := func(m map[string]any, key string) int {
		switch v := m[key].(type) {
		case float64:
			return int(v)
		case []any:
			return len(v)
		}
		return 0
	}
	seconds := func() string {
		if ms, ok := num(host, "ms"); ok {
			return fmt.Sprintf(" after %s", duration(ms))
		}
		return ""
	}

	switch ev.Type {
	case event.TypeSandboxState:
		if str(host, "source") == "agent" {
			return "The agent reported its state", clipGuest(str(guest, "state"))
		}
		text = "Sandbox " + str(host, "state")
		if e := str(host, "error"); e != "" {
			text += ": " + e
		} else if why := str(host, "reason"); why != "" {
			text += " (" + why + ")"
		}
	case event.TypeUserMessage:
		// The user's own words are not the guest's.
		text = "You: " + oneLine(str(host, "text"))
		if n := count(host, "images"); n > 0 {
			text += fmt.Sprintf(" (%d images)", n)
		}
	case event.TypeAgentMessage:
		text, guestText = "The agent answered", clipGuest(str(guest, "text"))
	case "agent.thinking":
		text = "The agent thought" + seconds()
	case event.TypeAgentTool:
		text, guestText = "The agent used a tool", clipGuest(str(guest, "name"))
	case "agent.tool.result":
		text = "A tool finished" + seconds()
		if !yes(host, "ok") {
			text = "A tool failed" + seconds()
		}
		guestText = clipGuest(str(guest, "name"))
	case event.TypeAgentApproval:
		text, guestText = "The agent asks for approval", clipGuest(str(guest, "prompt"))
	case "approval.answered":
		text = "Denied"
		if yes(host, "approve") {
			text = "Approved"
		}
		if str(host, "by") == "auto" {
			text += " automatically"
		} else {
			text += " by you"
		}
	case "agent.turn":
		text = "The agent's turn ended" + seconds()
		if yes(host, "aborted") {
			text = "The agent's turn was stopped" + seconds()
		}
	case "agent.compaction":
		text = "The agent's context was compacted"
		if !yes(host, "ok") {
			text = "Compacting the agent's context failed"
		}
	case "agent.told":
		text = "Groundstop told the agent: " + oneLine(str(host, "text"))
	case "agent.settings":
		var parts []string
		for _, key := range []string{"thinking", "approval_mode", "auto_compaction"} {
			if v, ok := host[key]; ok {
				parts = append(parts, fmt.Sprintf("%s %v", strings.ReplaceAll(key, "_", " "), v))
			}
		}
		text = "Settings changed: " + strings.Join(parts, ", ")
	case event.TypeNetDecision:
		text = "Blocked a request"
		if str(host, "decision") == "allow" {
			text = "Allowed a request"
		}
		if yes(host, "model") {
			text += " to the model"
		}
		if why := str(host, "reason"); why != "" {
			text += " (" + why + ")"
		}
		guestText = clipGuest(strings.TrimSpace(str(guest, "method") + " " + str(guest, "url")))
	case event.TypePolicyChanged:
		text = "Network set to " + str(host, "mode")
	case event.TypeWorkspaceChangeset:
		text = fmt.Sprintf("Collected changes: %d added, %d modified, %d deleted", count(host, "added"), count(host, "modified"), count(host, "deleted"))
		if n := count(host, "held"); n > 0 {
			text += fmt.Sprintf(", %d held", n)
		}
		if n := count(host, "conflicts"); n > 0 {
			text += fmt.Sprintf(", %d in conflict", n)
		}
	case event.TypeWorkspaceApplied:
		text = fmt.Sprintf("Applied %d changed files", count(host, "applied"))
		if str(host, "by") == "auto" {
			text += " automatically"
		}
	case "workspace.discarded":
		text = "Discarded the changes"
	case event.TypeLimitHit:
		text = "A limit was reached: " + str(host, "bound")
	default:
		text = ev.Type
	}
	return clipText(text, guestTextMost), guestText
}

func duration(ms float64) string {
	if ms < 1000 {
		return fmt.Sprintf("%.0f ms", ms)
	}
	return fmt.Sprintf("%.0f s", ms/1000)
}

// clipGuest prepares the guest's words for the feed: one line, no control
// characters, at most guestTextMost characters.
func clipGuest(s string) string { return clipText(s, guestTextMost) }

// clip shortens text, for an error message that quotes a program's output.
func clip(s string, most int) string { return clipText(s, most) }

func clipText(s string, most int) string {
	s = oneLine(s)
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	r := []rune(s)
	return string(r[:most-1]) + "…"
}

// oneLine turns runs of white space and control characters into one space.
func oneLine(s string) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == ' ' || r == ' ' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
		if b.Len() > 4096 {
			break
		}
	}
	return b.String()
}
