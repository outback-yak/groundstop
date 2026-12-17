package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/store"
)

// The commands of this file are specified in docs/API.md and SPEC section 12.

// channelCommand parses a command that names one sandbox and returns the
// client, the sandbox's identifier and the remaining positional arguments.
// The int is the exit code to use, or -1 to go on.
func (a *App) channelCommand(c *command, synopsis string, args []string, maxArgs int) (*client.Client, string, []string, int) {
	if code := a.parse(c, synopsis, args, 1, maxArgs); code >= 0 {
		return nil, "", nil, code
	}
	cl, err := a.connect()
	if err != nil {
		return nil, "", nil, a.fail(c, err)
	}
	id, code := a.sandbox(c, cl, synopsis, c.args[0])
	if code >= 0 {
		return nil, "", nil, code
	}
	return cl, id, c.args[1:], -1
}

// channelDone prints the answer of a change: the sandbox with --json, a line of
// text otherwise.
func (a *App) channelDone(c *command, sb api.Sandbox, text string) int {
	if *c.json {
		a.printJSON(sb)
	} else {
		fmt.Fprintln(a.Stdout, text)
	}
	return ExitOK
}

// ---- sandbox abort ----

func (a *App) cmdSandboxAbort(args []string) int {
	const synopsis = "sandbox abort <sandbox> [--json]"
	c := a.newCommand("sandbox abort")
	c.about = "Ends the agent's turn where it is. Questions that wait are answered no."
	cl, id, _, code := a.channelCommand(c, synopsis, args, 1)
	if code >= 0 {
		return code
	}
	sb, err := cl.Abort(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	return a.channelDone(c, sb, "Asked the agent to end its turn.")
}

// ---- sandbox thinking ----

func (a *App) cmdSandboxThinking(args []string) int {
	const synopsis = "sandbox thinking <sandbox> [off|low|medium|high|xhigh] [--json]"
	c := a.newCommand("sandbox thinking")
	c.about = "Shows the agent's thinking level, or sets it. The level is kept for later starts.\n" +
		"A change makes the model read the whole conversation again on its next call."
	cl, id, rest, code := a.channelCommand(c, synopsis, args, 2)
	if code >= 0 {
		return code
	}
	if len(rest) == 0 {
		sb, err := cl.Get(background(), id)
		if err != nil {
			return a.fail(c, err)
		}
		return a.channelDone(c, sb, "Thinking: "+sb.Thinking)
	}
	if !slices.Contains(store.ThinkingLevels, rest[0]) {
		return a.usageError(c, synopsis, "the level must be one of: "+strings.Join(store.ThinkingLevels, ", "))
	}
	sb, err := cl.SetThinking(background(), id, rest[0])
	if err != nil {
		return a.fail(c, err)
	}
	return a.channelDone(c, sb, "Thinking: "+sb.Thinking)
}

// ---- sandbox approvals ----

func (a *App) cmdSandboxApprovals(args []string) int {
	const synopsis = "sandbox approvals <sandbox> [ask|auto] [--json]"
	c := a.newCommand("sandbox approvals")
	c.about = "Shows whether the agent's questions wait for you, and those that wait; or switches.\n" +
		"In auto they are answered yes at once; switching to auto answers yes to all that wait.\n" +
		"A question is the agent's courtesy, not a control: the sandbox is the boundary."
	cl, id, rest, code := a.channelCommand(c, synopsis, args, 2)
	if code >= 0 {
		return code
	}
	var sb api.Sandbox
	var err error
	if len(rest) == 0 {
		sb, err = cl.Get(background(), id)
	} else {
		if rest[0] != store.ApprovalAsk && rest[0] != store.ApprovalAuto {
			return a.usageError(c, synopsis, "the mode must be ask or auto")
		}
		sb, err = cl.SetApprovalMode(background(), id, rest[0])
	}
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(sb)
		return ExitOK
	}
	fmt.Fprintf(a.Stdout, "Approvals: %s\n", sb.ApprovalMode)
	a.printQuestions(sb)
	return ExitOK
}

// printQuestions lists the questions that wait. The prompts are the guest's.
func (a *App) printQuestions(sb api.Sandbox) {
	if len(sb.Approvals) == 0 {
		fmt.Fprintln(a.Stdout, "No question waits.")
		return
	}
	fmt.Fprintln(a.Stdout, "The agent asks (its words):")
	for _, q := range sb.Approvals {
		fmt.Fprintf(a.Stdout, "  %s  %s\n", q.ID, plainText(q.Prompt, 160))
	}
	fmt.Fprintf(a.Stdout, "Answer with: groundstop sandbox approve|deny %s <id>\n", sb.ID)
}

// ---- sandbox approve, deny ----

func (a *App) cmdSandboxApprove(args []string) int { return a.answerQuestion(args, true) }

func (a *App) cmdSandboxDeny(args []string) int { return a.answerQuestion(args, false) }

func (a *App) answerQuestion(args []string, approve bool) int {
	verb := "deny"
	if approve {
		verb = "approve"
	}
	synopsis := "sandbox " + verb + " <sandbox> [id] [--json]"
	c := a.newCommand("sandbox " + verb)
	c.about = "Answers one of the agent's questions. Without an id, the one question that waits."
	cl, id, rest, code := a.channelCommand(c, synopsis, args, 2)
	if code >= 0 {
		return code
	}
	question := ""
	if len(rest) == 1 {
		question = rest[0]
	} else {
		sb, err := cl.Get(background(), id)
		if err != nil {
			return a.fail(c, err)
		}
		switch len(sb.Approvals) {
		case 0:
			return a.fail(c, &api.Error{Code: api.CodeNotFound, Message: "no question of the agent waits"})
		case 1:
			question = sb.Approvals[0].ID
		default:
			ids := make([]string, 0, len(sb.Approvals))
			for _, q := range sb.Approvals {
				ids = append(ids, q.ID)
			}
			return a.fail(c, &api.Error{Code: "ambiguous", Message: fmt.Sprintf(
				"%d questions wait (%s); name one, see: groundstop sandbox approvals %s", len(ids), strings.Join(ids, ", "), id)})
		}
	}
	sb, err := cl.Answer(background(), id, question, approve)
	if err != nil {
		return a.fail(c, err)
	}
	word := "Denied"
	if approve {
		word = "Approved"
	}
	return a.channelDone(c, sb, word+".")
}

// ---- sandbox compact ----

func (a *App) cmdSandboxCompact(args []string) int {
	const synopsis = `sandbox compact <sandbox> [--keep "..."] | --auto on|off [--json]`
	c := a.newCommand("sandbox compact")
	c.about = "Compacts the agent's context now: the older conversation becomes a summary.\n" +
		"--keep says what the summary must keep. --auto turns automatic compaction on or off.\n" +
		"How it went is the agent.compaction event in: groundstop sandbox events <sandbox>"
	keep := c.fs.String("keep", "", "what the summary must keep")
	auto := c.fs.String("auto", "", "on or off: compact by itself when the context nearly fills")
	cl, id, _, code := a.channelCommand(c, synopsis, args, 1)
	if code >= 0 {
		return code
	}
	if *auto != "" {
		if *keep != "" {
			return a.usageError(c, synopsis, "--auto and --keep do not go together")
		}
		if *auto != "on" && *auto != "off" {
			return a.usageError(c, synopsis, "--auto takes on or off")
		}
		sb, err := cl.SetAutoCompaction(background(), id, *auto == "on")
		if err != nil {
			return a.fail(c, err)
		}
		return a.channelDone(c, sb, "Automatic compaction: "+*auto+".")
	}
	sb, err := cl.Compact(background(), id, *keep)
	if err != nil {
		return a.fail(c, err)
	}
	return a.channelDone(c, sb, "Asked the agent to compact its context. See: groundstop sandbox events "+id)
}
