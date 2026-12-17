package fake

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/guest"
)

// BehaviorEnv is the agent environment variable that picks how the stand-in
// guest behaves. A sandbox file sets it under [agent.env]. The hostile
// behaviors exist so that tests and demos can show a supervisor surviving
// them.
const BehaviorEnv = "GROUNDSTOP_FAKE_BEHAVIOR"

// Behaviors of the stand-in guest.
const (
	Polite   = "polite"   // the default: reports idle, echoes each message
	Chatter  = "chatter"  // polite, and says something ten times a second
	Garbage  = "garbage"  // sends lines that are not well-formed messages
	LongLine = "longline" // sends lines far longer than the supervisor accepts
	Flood    = "flood"    // sends valid messages as fast as it can, without end
	NoLine   = "noline"   // sends bytes without end and without a line break
	Stubborn = "stubborn" // ignores every request to stop
	Crash    = "crash"    // exits with an error shortly after starting
	Exit     = "exit"     // exits cleanly shortly after starting
)

// GuestMain is the stand-in guest: the body of the hidden fake-guest
// subcommand. It speaks protocol version 0 of package guest on its standard
// input and output.
func GuestMain(args []string) int {
	if len(args) > 0 {
		fmt.Fprintln(os.Stderr, "fake-guest takes no arguments; it is started by the fake driver")
		return 2
	}
	g := &fakeGuest{out: os.Stdout}

	// A machine dies with its supervisor (SPEC 14). This stand-in keeps that
	// rule by cooperation: it leaves when its parent is gone. The check does
	// not depend on the behavior, so even a stubborn guest is not left behind.
	parent := os.Getppid()
	go func() {
		for range time.Tick(200 * time.Millisecond) {
			if os.Getppid() != parent {
				os.Exit(0)
			}
		}
	}()

	in := bufio.NewReaderSize(os.Stdin, 256<<10)
	start, err := readMessage(in)
	if err != nil || start.Type != "start" {
		return 1
	}
	behavior := start.Env[BehaviorEnv]
	if behavior == "" {
		behavior = Polite
	}

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	if behavior != Stubborn {
		go func() {
			<-interrupts
			os.Exit(0)
		}()
	}

	switch behavior {
	case Polite, Chatter, Stubborn:
		g.send(map[string]any{"type": "state", "state": "idle"})
		if behavior == Chatter {
			go func() {
				for i := 1; ; i++ {
					g.send(map[string]any{"type": "message", "text": fmt.Sprintf("tick %d", i)})
					time.Sleep(100 * time.Millisecond)
				}
			}()
		}
	case Garbage:
		go g.garbage()
	case LongLine:
		go g.longLines()
	case Flood:
		go g.flood()
	case NoLine:
		go g.noLine()
	case Crash:
		g.send(map[string]any{"type": "message", "text": "about to crash"})
		time.Sleep(200 * time.Millisecond)
		return 3
	case Exit:
		g.send(map[string]any{"type": "message", "text": "done, shutting down"})
		time.Sleep(200 * time.Millisecond)
		return 0
	default:
		g.send(map[string]any{"type": "message", "text": "unknown fake behavior; being polite"})
		g.send(map[string]any{"type": "state", "state": "idle"})
	}

	if behavior == Polite || behavior == Stubborn {
		g.send(map[string]any{"type": "auto_compaction", "enabled": true})
	}

	// Serve the host's messages until it closes the channel.
	for {
		msg, err := readMessage(in)
		if err != nil {
			if behavior == Stubborn {
				select {} // the parent check above is the only way out
			}
			return 0
		}
		switch msg.Type {
		case "message":
			g.message(msg)
		case "answer":
			if g.asked != "" && msg.ID == g.asked {
				g.asked = ""
				word := "denied"
				if msg.Approve {
					word = "approved"
				}
				g.send(map[string]any{"type": "message", "text": "the user " + word + " it"})
				g.endTurn(false)
			}
		case "abort":
			if g.asked != "" {
				g.asked = ""
				g.endTurn(true)
			}
		case "thinking":
			g.level = msg.Level
		case "tell":
			g.told = msg.Settings
		case "compact":
			if msg.Keep == "fail" {
				g.send(map[string]any{"type": "compaction", "reason": "user", "ok": false, "error": "nothing to compact yet"})
			} else {
				g.send(map[string]any{"type": "compaction", "reason": "user", "ok": true, "tokens_before": 1000, "tokens_after": 200, "summary": "summary keeping: " + msg.Keep})
			}
		case "auto_compaction":
			g.send(map[string]any{"type": "auto_compaction", "enabled": msg.Enabled})
		case "stop":
			if behavior != Stubborn {
				return 0
			}
		}
	}
}

// message plays one turn of the stand-in agent. Words in the message pick
// what it does, so tests can drive the agent channel:
//
//	"ask ..."      asks a question and waits for its answer
//	"ask all ..."  asks three questions at once and waits for the last one's answer
//	"slow ..."     writes its answer in pieces, a fifth of a second apart
//	"settings?"    says the settings it was last told
//	"level?"       says its thinking level
func (g *fakeGuest) message(msg hostMessage) {
	g.send(map[string]any{"type": "state", "state": "working"})
	g.send(map[string]any{"type": "activity", "text": "thinking"})
	g.send(map[string]any{"type": "delta", "kind": "thinking", "text": "considering"})
	g.send(map[string]any{"type": "thinking", "text": "considering the message", "ms": 5})
	g.send(map[string]any{"type": "activity", "text": "echo " + msg.Text})
	g.send(map[string]any{"type": "tool", "name": "echo", "input": msg.Text})
	g.send(map[string]any{"type": "tool_result", "name": "echo", "ok": true, "ms": 1, "output": msg.Text})
	if strings.HasPrefix(msg.Text, "ask all") {
		for i := 1; i <= 3; i++ {
			g.seq++
			g.asked = fmt.Sprintf("q/%d", g.seq)
			g.send(map[string]any{"type": "approval", "id": g.asked, "prompt": fmt.Sprintf("may I %s (%d)?", msg.Text, i)})
		}
		return
	}
	if strings.HasPrefix(msg.Text, "ask") {
		g.seq++
		g.asked = fmt.Sprintf("q/%d", g.seq) // not a safe path on purpose
		g.send(map[string]any{"type": "approval", "id": g.asked, "prompt": "may I " + msg.Text + "?"})
		return
	}
	text := "fake agent received: " + msg.Text
	switch {
	case msg.Text == "settings?":
		text = fmt.Sprintf("network %s, approvals %s, allow %v", g.told.Network, g.told.Approvals, g.told.Allow)
	case msg.Text == "level?":
		text = "thinking " + g.level
	}
	if n := len(msg.Images); n > 0 {
		text += fmt.Sprintf(" (+%d images, first %s)", n, msg.Images[0].Mime)
	}
	if strings.HasPrefix(msg.Text, "slow") {
		for _, part := range strings.SplitAfter(text, " ") {
			g.send(map[string]any{"type": "delta", "kind": "text", "text": part})
			time.Sleep(200 * time.Millisecond)
		}
	} else {
		g.send(map[string]any{"type": "delta", "kind": "text", "text": text})
	}
	g.send(map[string]any{"type": "message", "text": text})
	g.endTurn(false)
}

// endTurn reports the turn's usage and goes idle. A report of the turn so
// far comes first, as pi's adapter sends them after each model call: the
// host must not count it twice.
func (g *fakeGuest) endTurn(aborted bool) {
	g.send(map[string]any{"type": "usage", "input_tokens": 60, "output_tokens": 12, "cached_tokens": 50, "context_tokens": 120,
		"context_window": 8192, "tool_calls": 1, "context_added": 30, "writing": 4})
	g.send(map[string]any{"type": "turn", "ms": 10, "aborted": aborted, "input_tokens": 100, "output_tokens": 20,
		"cached_tokens": 50, "context_tokens": 170, "context_window": 8192, "tool_calls": 1, "thinking_ms": 5, "output_per_second": 42.5})
	g.send(map[string]any{"type": "activity", "text": ""})
	g.send(map[string]any{"type": "state", "state": "idle"})
}

type hostMessage struct {
	Type     string            `json:"type"`
	Text     string            `json:"text"`
	Env      map[string]string `json:"env"`
	Images   []guest.Image     `json:"images"`
	ID       string            `json:"id"`
	Approve  bool              `json:"approve"`
	Level    string            `json:"level"`
	Keep     string            `json:"keep"`
	Enabled  bool              `json:"enabled"`
	Settings guest.Settings    `json:"settings"`
}

func readMessage(in *bufio.Reader) (hostMessage, error) {
	var msg hostMessage
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return msg, err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		return msg, nil
	}
}

type fakeGuest struct {
	mu  sync.Mutex
	out *os.File

	// The agent channel, used by the loop that reads the host's messages only.
	seq   int
	asked string         // the question that waits, if any
	level string         // the thinking level last set
	told  guest.Settings // the settings last told
}

func (g *fakeGuest) send(v any) {
	line, _ := json.Marshal(v)
	g.raw(append(line, '\n'))
}

func (g *fakeGuest) raw(b []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, err := g.out.Write(b); err != nil {
		os.Exit(0) // the host closed the channel
	}
}

// garbage sends, again and again, the kinds of line a hostile or broken
// guest might send, with a valid message in between.
func (g *fakeGuest) garbage() {
	lines := [][]byte{
		[]byte("this is not JSON\n"),
		[]byte("{\"type\": \"message\", \"text\": \n"),
		[]byte("[1, 2, 3]\n"),
		[]byte("null\n"),
		[]byte("\"just a string\"\n"),
		[]byte("{\"type\": 7}\n"),
		[]byte("{\"type\": \"message\", \"text\": {\"nested\": true}}\n"),
		[]byte("{\"type\": \"message\"}\n"),
		[]byte("{\"type\": \"state\", \"state\": \"stopped\"}\n"),
		[]byte("{\"type\": \"state\", \"state\": [\"idle\"]}\n"),
		[]byte("{\"type\": \"approval\", \"id\": 12, \"prompt\": \"run it?\"}\n"),
		[]byte("{\"type\": \"sandbox.state\", \"state\": \"failed\"}\n"),
		[]byte("{\"type\": \"from-the-future\", \"anything\": 1}\n"),
		[]byte(strings.Repeat("[", 5000) + "\n"),
		{0x00, 0xff, 0xfe, 0x1b, '[', '2', 'J', '\n'},
		[]byte("{\"type\": \"message\", \"text\": \"\xff\xfe broken bytes \\u001b[2J\"}\n"),
		[]byte("{\"type\": \"approval\", \"id\": \"../../etc/passwd\", \"prompt\": \"rm -rf /\"}\n"),
		[]byte("{\"type\": \"message\", \"text\": \"valid message between the garbage\"}\n"),
	}
	for {
		for _, l := range lines {
			g.raw(l)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// longLines sends a line of eight megabytes, then a valid message, and
// repeats.
func (g *fakeGuest) longLines() {
	chunk := bytes.Repeat([]byte("A"), 64<<10)
	for {
		for i := 0; i < 128; i++ {
			g.raw(chunk)
		}
		g.raw([]byte("\n"))
		g.send(map[string]any{"type": "message", "text": "valid message after a long line"})
		g.send(map[string]any{"type": "message", "text": strings.Repeat("long text ", 4000)})
		time.Sleep(200 * time.Millisecond)
	}
}

// flood sends valid messages as fast as the channel takes them.
func (g *fakeGuest) flood() {
	for i := 0; ; i++ {
		g.send(map[string]any{"type": "message", "text": fmt.Sprintf("flood %d", i)})
	}
}

// noLine sends bytes without end and never a line break.
func (g *fakeGuest) noLine() {
	chunk := bytes.Repeat([]byte("B"), 64<<10)
	for {
		g.raw(chunk)
	}
}
