package main

import (
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/event"
)

// Talking to an agent: a message goes in, the agent's turn comes out, and
// the event log holds both sides in order (SPEC 12).
func TestSendAndChat(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))
	id := sb.ID

	stdout, stderr, code := h.cli("sandbox", "send", id, "hello", "there")
	if code != cli.ExitOK || !strings.Contains(stdout, "fake agent received: hello there") {
		t.Fatalf("send: exit %d\n%s%s", code, stdout, stderr)
	}
	// The user's words are in the log, as the host's, before the answer.
	var order []string
	for _, ev := range h.log(id) {
		switch ev.Type {
		case event.TypeUserMessage:
			if ev.Data["text"] != "hello there" || ev.Data[event.GuestKey] != nil {
				t.Errorf("user.message: %v", ev.Data)
			}
			order = append(order, "user")
		case event.TypeAgentMessage:
			order = append(order, "agent")
		}
	}
	if strings.Join(order, " ") != "user agent" {
		t.Errorf("the log has %v, want the user's message and then the agent's", order)
	}

	// With --json the turn is its events, one per line.
	stdout, _, code = h.cli("sandbox", "send", id, "again", "--json")
	if code != cli.ExitOK || !strings.Contains(stdout, `"type":"user.message"`) || !strings.Contains(stdout, `"type":"agent.message"`) {
		t.Errorf("send --json: exit %d\n%s", code, stdout)
	}
	// --no-wait returns at once.
	if stdout, _, code := h.cli("sandbox", "send", id, "later", "--no-wait"); code != cli.ExitOK || !strings.Contains(stdout, "Sent.") {
		t.Errorf("send --no-wait: exit %d, %s", code, stdout)
	}

	// What the agent says is guest text: it is printed as text, and nothing
	// in it reaches the terminal as a control sequence.
	stdout, _, code = h.cli("sandbox", "send", id, "\x1b[31mred\x07 alert")
	if code != cli.ExitOK || strings.ContainsAny(stdout, "\x1b\x07") || !strings.Contains(stdout, `\u001b[31mred\u0007 alert`) {
		t.Errorf("hostile text in a turn: exit %d, %q", code, stdout)
	}

	// chat: each line is a message; an empty line leaves.
	stdout, _, code = h.cliIn("first line\nsecond line\n\nnever sent\n", t.TempDir(), "sandbox", "chat", id)
	if code != cli.ExitOK || !strings.Contains(stdout, "received: first line") || !strings.Contains(stdout, "received: second line") ||
		strings.Contains(stdout, "never sent") || !strings.Contains(stdout, "network sealed") {
		t.Errorf("chat: exit %d\n%s", code, stdout)
	}

	// chat prints the answer as it is written, and only once, however the
	// live view and the log arrive.
	stdout, _, code = h.cliIn("slow words for chat\n\n", t.TempDir(), "sandbox", "chat", id)
	if code != cli.ExitOK || strings.Count(stdout, "fake agent received: slow words for chat") != 1 {
		t.Errorf("chat, written live: exit %d\n%s", code, stdout)
	}

	// A sandbox whose machine is off takes no message, and says how to start it.
	if _, _, code := h.cli("sandbox", "stop", id); code != cli.ExitOK {
		t.Fatalf("stop exited %d", code)
	}
	stdout, _, code = h.cli("sandbox", "send", id, "anyone?", "--json")
	if body := decode[api.ErrorBody](t, stdout); code != cli.ExitFailure || body.Error.Code != api.CodeSandboxStopped || !strings.Contains(body.Error.Message, "groundstop sandbox start") {
		t.Errorf("send to a stopped sandbox: exit %d, %s", code, stdout)
	}
	for _, args := range [][]string{{"sandbox", "send"}, {"sandbox", "send", id}, {"sandbox", "chat"}, {"sandbox", "chat", id, "extra"}} {
		if _, _, code := h.cli(args...); code != cli.ExitUsage {
			t.Errorf("groundstop %v exited %d, want 2", args, code)
		}
	}
}
