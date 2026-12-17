package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/store"
)

// ---- sandbox send ----

func (a *App) cmdSandboxSend(args []string) int {
	const synopsis = `sandbox send <sandbox> "message" [--image file]... [--no-wait] [--json]`
	c := a.newCommand("sandbox send")
	c.about = "Sends the agent one message and prints what it does until it is idle again.\n" +
		"With --json it prints the events of that turn, one per line.\n" +
		"--image attaches a PNG, JPEG, GIF or WebP picture of at most 5 MiB; up to 8."
	noWait := c.fs.Bool("no-wait", false, "return once the message is handed over, without waiting for the answer")
	var files imageFiles
	c.fs.Var(&files, "image", "a picture to attach (again for more)")
	if code := a.parse(c, synopsis, args, 2, 64); code >= 0 {
		return code
	}
	images, err := readImages(files)
	if err != nil {
		return a.usageError(c, synopsis, err.Error())
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	id, code := a.sandbox(c, cl, synopsis, c.args[0])
	if code >= 0 {
		return code
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	msg := api.ChannelMessageRequest{Text: strings.Join(c.args[1:], " "), Images: images}
	return a.turn(ctx, c, cl, id, msg, !*noWait, false)
}

// imageFiles is the list of --image flags.
type imageFiles []string

func (f *imageFiles) String() string     { return strings.Join(*f, ", ") }
func (f *imageFiles) Set(v string) error { *f = append(*f, v); return nil }

// readImages reads the pictures to attach and checks them as the daemon
// will, so a mistake is told before anything is sent.
func readImages(files []string) ([]api.Image, error) {
	if len(files) > guest.MaxImages {
		return nil, guest.ErrImageTooLarge
	}
	var out []api.Image
	var check []guest.Image
	for _, name := range files {
		fi, err := os.Stat(name)
		if err != nil {
			return nil, err
		}
		if fi.Size() > guest.MaxImageBytes {
			return nil, fmt.Errorf("%s is larger than %d MiB", name, guest.MaxImageBytes>>20)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		im := api.Image{Mime: http.DetectContentType(data), Data: base64.StdEncoding.EncodeToString(data)}
		out = append(out, im)
		check = append(check, guest.Image{Mime: im.Mime, Data: im.Data})
	}
	if err := guest.CheckImages(check); err != nil {
		return nil, err
	}
	return out, nil
}

// turn sends one message and, if asked, follows the agent until it reports
// idle again. It returns the exit code.
// With live set, the answer is printed as the agent writes it.
func (a *App) turn(ctx context.Context, c *command, cl *client.Client, id string, msg api.ChannelMessageRequest, wait, live bool) int {
	before, err := cl.Get(ctx, id)
	if err != nil {
		return a.fail(c, err)
	}
	turnCtx, done := context.WithCancel(ctx)
	defer done()
	var view *liveView
	if live && wait && !*c.json {
		view = &liveView{out: a.Stdout}
		connected := make(chan struct{})
		go func() {
			_ = cl.Live(turnCtx, id, func(ev client.LiveEvent) error {
				view.event(ev)
				if ev.Name == "snapshot" {
					select {
					case <-connected:
					default:
						close(connected)
					}
				}
				return nil
			})
		}()
		// What the agent writes is shown from the start, if the stream
		// opens soon; otherwise the whole answer comes from the log.
		select {
		case <-connected:
		case <-time.After(2 * time.Second):
		}
	}
	sb, err := cl.SendMessage(ctx, id, msg)
	if err != nil {
		return a.fail(c, err)
	}
	if !wait {
		if *c.json {
			a.printJSON(sb)
		} else {
			fmt.Fprintf(a.Stdout, "Sent. Follow the agent with: groundstop sandbox events %s --follow\n", id)
		}
		return ExitOK
	}
	// The turn is over when the agent says it is idle after having said it
	// is working, or when the machine is off.
	working, failed := false, false
	err = cl.Events(turnCtx, id, before.LastSeq, true, func(ev client.Event) error {
		var e event.Event
		if json.Unmarshal(ev.Raw, &e) != nil {
			return nil
		}
		switch {
		case *c.json:
			fmt.Fprintf(a.Stdout, "%s\n", ev.Raw)
		case view != nil && e.Type == event.TypeAgentMessage:
			text, _ := e.Data[event.GuestKey].(map[string]any)["text"].(string)
			view.message(text)
		case view != nil:
			var b strings.Builder
			printTurnEvent(&b, e)
			view.line(b.String())
		default:
			printTurnEvent(a.Stdout, e)
		}
		if e.Type != event.TypeSandboxState {
			return nil
		}
		guest, _ := e.Data[event.GuestKey].(map[string]any)
		switch state, _ := guest["state"].(string); {
		case state == "working":
			working = true
		case state == "idle" && working:
			done()
		}
		if host, _ := e.Data["state"].(string); store.Terminal(host) {
			failed = host == store.StateFailed
			done()
		}
		return nil
	})
	if err != nil && ctx.Err() == nil && turnCtx.Err() == nil {
		return a.fail(c, err)
	}
	if ctx.Err() != nil {
		fmt.Fprintf(a.Stderr, "\nStopped following; the agent goes on. See: groundstop sandbox events %s --follow\n", id)
		return ExitFailure
	}
	if failed {
		return ExitFailure
	}
	return ExitOK
}

// printTurnEvent shows one event of a turn to a person. Everything under
// "guest" was written by the guest: it is shown as text, with anything that
// could act on the terminal made visible instead.
func printTurnEvent(w io.Writer, e event.Event) {
	guest, _ := e.Data[event.GuestKey].(map[string]any)
	str := func(key string) string { s, _ := guest[key].(string); return s }
	switch e.Type {
	case event.TypeAgentMessage:
		fmt.Fprintf(w, "\n%s\n", plainText(str("text"), 0))
	case event.TypeAgentTool:
		fmt.Fprintf(w, "  · %s %s\n", plainText(str("name"), 40), plainText(str("input"), 160))
	case event.TypeAgentApproval:
		fmt.Fprintf(w, "  · the agent asks: %s [%v]\n", plainText(str("prompt"), 160), e.Data["approval"])
	case "approval.answered":
		word := "denied"
		if e.Data["approve"] == true {
			word = "approved"
		}
		fmt.Fprintf(w, "  · %s (%v) [%v]\n", word, e.Data["by"], e.Data["approval"])
	case "agent.tool.result":
		if e.Data["ok"] == false {
			fmt.Fprintf(w, "  · %s failed: %s\n", plainText(str("name"), 40), plainText(str("output"), 160))
		}
	case "agent.compaction":
		if e.Data["ok"] == true {
			fmt.Fprintf(w, "  · the context was compacted: %v → about %v tokens\n", guest["tokens_before"], guest["tokens_after"])
		} else {
			fmt.Fprintf(w, "  · the context was not compacted: %s\n", plainText(str("error"), 160))
		}
	case event.TypeLimitHit:
		fmt.Fprintf(w, "  · some of the agent's output was dropped (%v)\n", e.Data["bound"])
	case event.TypeSandboxState:
		if host, _ := e.Data["state"].(string); store.Terminal(host) {
			fmt.Fprintf(w, "\nThe sandbox is %s. %v\n", host, e.Data["error"])
		}
	}
}

// plainText makes guest text safe to print: line breaks and tabs stay, and
// every other control or invisible character is shown as an escape. max
// cuts the text to one line of about that length; 0 leaves it whole.
func plainText(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case max > 0 && (r == '\n' || r == '\t'):
			b.WriteByte(' ')
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r) || !unicode.IsPrint(r) && !unicode.IsSpace(r):
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			b.WriteRune(r)
		}
		if max > 0 && b.Len() >= max {
			b.WriteString("…")
			break
		}
	}
	return b.String()
}

// ---- sandbox chat ----

func (a *App) cmdSandboxChat(args []string) int {
	const synopsis = "sandbox chat <sandbox>"
	c := a.newCommand("sandbox chat")
	c.about = "Talks to the agent in this terminal: each line you type is one message.\n" +
		"An empty line or the end of input leaves; the agent and its sandbox keep running."
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	id, code := a.sandbox(c, cl, synopsis, c.args[0])
	if code >= 0 {
		return code
	}
	sb, err := cl.Get(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	a.warn(sb.Warnings)
	// Which sandbox this is and what it can reach, before anything is said
	// (SPEC 12.1).
	fmt.Fprintf(a.Stdout, "Sandbox %s (%s): %s, network %s, isolation %s. An empty line leaves.\n",
		sb.ID, plainText(sb.Name, 60), sb.Project, sb.NetworkMode, sb.Isolation)
	in := bufio.NewReader(a.Stdin)
	for {
		fmt.Fprint(a.Stdout, "\n> ")
		line, err := in.ReadString('\n')
		text := strings.TrimSpace(line)
		if text == "" {
			fmt.Fprintln(a.Stdout)
			return ExitOK
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := a.turn(ctx, c, cl, id, api.ChannelMessageRequest{Text: text}, true, true)
		cancel()
		if code != ExitOK || err != nil {
			return code
		}
	}
}

// liveView prints the answer as the agent writes it, from GET live, and
// the rest of it when the whole message arrives in the log. The two streams
// are not in step: whichever comes first, the answer is printed once.
type liveView struct {
	mu    sync.Mutex
	out   io.Writer
	cur   string   // what was printed of the piece being written
	done  []string // pieces printed whole whose message has not arrived
	skip  bool     // the message came first: ignore the rest of its piece
	shown bool     // something of the current piece is on the screen
	held  []string // lines that came while a piece was being written
}

// line prints a line about the turn, or holds it until the piece being
// written is done, so it does not cut the answer in two.
func (v *liveView) line(s string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s == "" {
		return
	}
	if v.cur != "" && !v.skip || len(v.done) > 0 {
		v.held = append(v.held, s)
		return
	}
	fmt.Fprint(v.out, s)
}

func (v *liveView) event(ev client.LiveEvent) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var data struct {
		Delta string `json:"delta"`
		Text  string `json:"text"`
	}
	_ = json.Unmarshal(ev.Data, &data)
	switch ev.Name {
	case "text":
		if !v.skip {
			v.print(data.Delta)
		}
	case "snapshot":
		// After a loss the snapshot holds the piece so far.
		if !v.skip && strings.HasPrefix(data.Text, v.cur) {
			v.print(data.Text[len(v.cur):])
		}
	case "reset":
		if v.skip {
			v.skip = false
		} else if v.cur != "" {
			v.done = append(v.done, v.cur)
		}
		v.cur = ""
	}
}

func (v *liveView) print(s string) {
	if s == "" {
		return
	}
	if !v.shown {
		fmt.Fprintln(v.out)
		v.shown = true
	}
	fmt.Fprint(v.out, plainText(s, 0))
	v.cur += s
}

// message prints what is left of a whole message from the log.
func (v *liveView) message(text string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	shown := ""
	if len(v.done) > 0 {
		shown, v.done = v.done[0], v.done[1:]
	} else {
		shown, v.cur, v.skip = v.cur, "", true
	}
	switch {
	case shown != "" && strings.HasPrefix(text, shown):
		fmt.Fprintln(v.out, plainText(text[len(shown):], 0))
	default:
		if shown != "" {
			fmt.Fprintln(v.out)
		}
		fmt.Fprintf(v.out, "\n%s\n", plainText(text, 0))
	}
	v.shown = false
	for _, l := range v.held {
		fmt.Fprint(v.out, l)
	}
	v.held = nil
}
