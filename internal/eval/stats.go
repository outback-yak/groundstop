package eval

import (
	"regexp"
	"strings"

	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/piadapter"
)

// Event types the agent channel records (docs/API.md, "Events"). The event
// package names only some of them.
const (
	typeToolResult = "agent.tool.result"
	typeTurn       = "agent.turn"
)

// kitRepairNote starts the line the kit adds to a tool result the first
// time it corrects a kind of call (internal/piext/kit.ts). Repairs are not
// kit notes of their own: the tool result is the only place they show.
const kitRepairNote = "[Groundstop] This call was corrected before it ran"

// formatError matches the result of a call pi refused as malformed: the
// errors the kit's format guard counts.
var formatError = regexp.MustCompile(`^(?:Validation failed for tool|Invalid arguments for tool|Tool .{1,80} not found)`)

// The kit's notes, told apart by the kit's own words (kit.ts). The adapter
// passes each one on as an agent message that starts with
// piadapter.KitNotePrefix.
var (
	kitStop        = regexp.MustCompile(`^Stopped the run: `)
	kitFormatNudge = regexp.MustCompile(`^Your last \d+ tool calls were malformed`)
	kitLengthNudge = regexp.MustCompile(`^Your last reply hit the output limit`)
	kitLoopHint    = regexp.MustCompile(`^You have run .* times in your last \d+ steps`)
	kitReplan      = regexp.MustCompile(`^You are repeating .* again with the same result`)
)

// Stats is what a sandbox's event log says about one run of the agent.
type Stats struct {
	ToolCalls   int
	ToolErrors  int
	ToolsByName map[string]int
	Kit         KitCounts
	// FinalText is the start of the agent's last message. The kit's notes
	// are not the agent's words and never count as it.
	FinalText string
	// KitNotes are the kit's notes, without the prefix, in order.
	KitNotes []string
}

// KitNote returns the kit's words if text is a kit note as the adapter
// passes it on.
func KitNote(text string) (string, bool) {
	if !strings.HasPrefix(text, piadapter.KitNotePrefix) {
		return "", false
	}
	return strings.TrimSuffix(strings.TrimPrefix(text, piadapter.KitNotePrefix), "]"), true
}

// Tally reads a sandbox's events.
func Tally(events []event.Event) Stats {
	s := Stats{ToolsByName: map[string]int{}}
	for _, ev := range events {
		guest, _ := ev.Data[event.GuestKey].(map[string]any)
		switch ev.Type {
		case event.TypeAgentTool:
			s.ToolCalls++
			name, _ := guest["name"].(string)
			s.ToolsByName[name]++
		case typeToolResult:
			output, _ := guest["output"].(string)
			if ok, _ := ev.Data["ok"].(bool); !ok {
				s.ToolErrors++
				if formatError.MatchString(output) {
					s.Kit.FormatErrors++
				}
			}
			if strings.Contains(output, kitRepairNote) {
				s.Kit.Repairs++
			}
		case event.TypeAgentMessage:
			text, _ := guest["text"].(string)
			if note, ok := KitNote(text); ok {
				s.KitNotes = append(s.KitNotes, note)
				s.Kit.count(note)
				continue
			}
			if strings.TrimSpace(text) != "" {
				s.FinalText = clip(text, 600)
			}
		}
	}
	return s
}

// count files one kit note under what it says.
func (k *KitCounts) count(note string) {
	k.Notes++
	switch {
	case kitStop.MatchString(note):
		k.Stops++
	case kitFormatNudge.MatchString(note):
		k.FormatNudges++
	case kitLengthNudge.MatchString(note):
		k.LengthNudges++
	case kitLoopHint.MatchString(note):
		k.LoopHints++
	case kitReplan.MatchString(note):
		k.Replans++
	}
}
