package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/piadapter"
)

func TestSummarize(t *testing.T) {
	records := []Record{
		{Task: "a", Config: "kit", Run: 1, Pass: true, WallMS: 10_000, ToolCalls: 4, InputTokens: 100, CachedTokens: 300, Kit: KitCounts{Repairs: 1}},
		{Task: "b", Config: "kit", Run: 1, Pass: false, WallMS: 30_000, ToolCalls: 6, ToolErrors: 2, Reason: "FAIL: page 1 is wrong", Kit: KitCounts{FormatErrors: 3, FormatNudges: 1, LengthNudges: 1, LoopHints: 1, Replans: 1, Stops: 1}},
		{Task: "a", Config: "kit", Run: 2, Pass: true, WallMS: 20_000, ToolCalls: 2},
		{Task: "b", Config: "kit", Run: 2, Error: "boom", Reason: "harness: boom"},
		{Task: "a", Config: "no-kit", Run: 1, Skipped: "this computer has no node for the check"},
		{Task: "b", Config: "no-kit", Run: 1, Skipped: "this computer has no node for the check"},
	}
	got := Summarize(records)
	lines := strings.Split(got, "\n")
	kit := strings.Fields(lines[1])
	// config, pass, (pct), median wall, "s", tool calls, tool errors, repairs, malformed, nudges, loop trips, kit stops, cache, skipped, harness
	want := []string{"kit", "2/4", "(50%)", "20", "s", "12", "2", "1", "3", "2", "2", "1", "75%", "0", "1"}
	if strings.Join(kit, " ") != strings.Join(want, " ") {
		t.Errorf("kit line:\n got %v\nwant %v", kit, want)
	}
	noKit := strings.Fields(lines[2])
	if noKit[0] != "no-kit" || noKit[1] != "-" || noKit[len(noKit)-2] != "2" {
		t.Errorf("a configuration that was only skipped: %v", noKit)
	}
	for _, s := range []string{
		fmt.Sprintf("%-24s%16s%16s", "a", "2/2", "skipped"),
		fmt.Sprintf("%-24s%16s%16s", "b", "0/2", "skipped"),
		"kit b #1: FAIL: page 1 is wrong",
		"kit b #2: harness: boom",
		"no-kit a: this computer has no node for the check",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("the summary lacks %q:\n%s", s, got)
		}
	}
	if strings.Count(got, "this computer has no node") != 1 {
		t.Errorf("a skip reason is listed more than once:\n%s", got)
	}
}

func TestReadResults(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadResults(dir); err == nil {
		t.Error("a folder without results was read")
	}
	var lines []string
	for _, r := range []Record{{Task: "a", Config: "kit", Run: 1, Pass: true, ToolsByName: map[string]int{"bash": 2}}, {Task: "b", Config: "kit", Run: 1}} {
		b, _ := json.Marshal(r)
		lines = append(lines, string(b))
	}
	os.WriteFile(filepath.Join(dir, ResultsFile), []byte(strings.Join(lines, "\n")+"\n\n"), 0o644)
	got, err := ReadResults(dir)
	if err != nil || len(got) != 2 || !got[0].Pass || got[0].ToolsByName["bash"] != 2 || got[1].Task != "b" {
		t.Fatalf("%+v %v", got, err)
	}
	os.WriteFile(filepath.Join(dir, ResultsFile), []byte("{not json\n"), 0o644)
	if _, err := ReadResults(dir); err == nil {
		t.Error("a broken line was read")
	}
}

func ev(typ string, data map[string]any) event.Event { return event.Event{Type: typ, Data: data} }

func guest(m map[string]any) map[string]any { return map[string]any{event.GuestKey: m} }

func TestTally(t *testing.T) {
	events := []event.Event{
		ev(event.TypeSandboxState, map[string]any{"state": "idle", "source": "agent"}),
		ev(event.TypeUserMessage, map[string]any{"text": "do it"}),
		ev(event.TypeAgentTool, guest(map[string]any{"name": "bash", "input": "{}"})),
		ev(typeToolResult, map[string]any{"ok": true, event.GuestKey: map[string]any{"name": "bash", "output": "hi\n[Groundstop] This call was corrected before it ran: the tool is \"bash\", not \"shell\". Use those names from now on."}}),
		ev(event.TypeAgentTool, guest(map[string]any{"name": "frobnicate", "input": "{}"})),
		ev(typeToolResult, map[string]any{"ok": false, event.GuestKey: map[string]any{"name": "frobnicate", "output": "Tool frobnicate not found"}}),
		ev(event.TypeAgentTool, guest(map[string]any{"name": "bash", "input": "{}"})),
		ev(typeToolResult, map[string]any{"ok": false, event.GuestKey: map[string]any{"name": "bash", "output": "exit 1"}}),
		ev(event.TypeAgentMessage, guest(map[string]any{"text": "first"})),
		ev(event.TypeAgentMessage, guest(map[string]any{"text": "  "})),
		ev(event.TypeAgentMessage, guest(map[string]any{"text": "the end"})),
	}
	// The kit's notes as the adapter passes them on, in the kit's words.
	for _, note := range []string{
		"Your last 3 tool calls were malformed and did not run. Call tools exactly as declared: …",
		"Your last reply hit the output limit before you answered; most of it was reasoning.",
		`You have run bash {"command":"ls"} 6 times in your last 10 steps and got the same result each time.`,
		"You are repeating bash again with the same result. Before any other tool call, write a short plan.",
		"Stopped the run: the agent kept repeating bash with the same result after two warnings. The user will decide what happens next.",
		"something the kit may say one day",
	} {
		events = append(events, ev(event.TypeAgentMessage, guest(map[string]any{"text": piadapter.KitNotePrefix + note + "]"})))
	}
	events = append(events, ev(typeTurn, map[string]any{"ms": 5.0, "aborted": true}))

	s := Tally(events)
	if s.ToolCalls != 3 || s.ToolErrors != 2 || s.ToolsByName["bash"] != 2 || s.ToolsByName["frobnicate"] != 1 {
		t.Errorf("tools: %+v", s)
	}
	want := KitCounts{Repairs: 1, FormatErrors: 1, Notes: 6, FormatNudges: 1, LengthNudges: 1, LoopHints: 1, Replans: 1, Stops: 1}
	if s.Kit != want {
		t.Errorf("kit:\n got %+v\nwant %+v", s.Kit, want)
	}
	if s.FinalText != "the end" {
		t.Errorf("a kit note was taken for the agent's answer: %q", s.FinalText)
	}
	if len(s.KitNotes) != 6 || !strings.HasPrefix(s.KitNotes[4], "Stopped the run: ") || strings.HasSuffix(s.KitNotes[4], "]") {
		t.Errorf("notes: %q", s.KitNotes)
	}
	if _, ok := KitNote("[Groundstop] a note of the environment"); ok {
		t.Error("another extension's message was taken for the kit's")
	}
}

func TestFindConfigs(t *testing.T) {
	got, err := FindConfigs([]string{"kit-think-low", "kit"})
	if err != nil || len(got) != 2 || got[0].Thinking != "low" || got[1].Name != "kit" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := FindConfigs([]string{"turbo"}); err == nil || !strings.Contains(err.Error(), "configs: kit, no-kit") {
		t.Errorf("an unknown config: %v", err)
	}
}
