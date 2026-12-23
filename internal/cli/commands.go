package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/daemon"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/version"
)

// ---- daemon ----

func (a *App) cmdDaemon(args []string) int {
	const synopsis = "daemon [--driver <name>] [--json]"
	c := a.newCommand("daemon")
	c.about = "Runs the daemon in this terminal until it is interrupted, for development and tests.\n" +
		"For everyday use, groundstop start runs it as a login service instead."
	driverName := c.fs.String("driver", "", "driver to start sandboxes with: \"gondolin\" (virtual machines, the default on macOS on Apple silicon), or \"fake\", a stand-in that provides no isolation")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	var handler slog.Handler = slog.NewTextHandler(a.Stderr, nil)
	if *c.json {
		handler = slog.NewJSONHandler(a.Stderr, nil)
	}
	logger := slog.New(handler)
	d, err := daemon.New(daemon.Options{Layout: layout, Driver: *driverName, Log: logger})
	if err != nil {
		return a.fail(c, err)
	}
	// The fake driver is never used without saying what it is.
	if info, ok := drivers.Lookup(*driverName); ok && info.Warning != "" {
		const advice = "use this driver only to try or test Groundstop itself, never to run an agent you do not trust"
		if *c.json {
			logger.Warn(info.Warning+"; "+advice, "driver", info.Name, "isolation", string(info.Isolation))
		} else {
			fmt.Fprintf(a.Stderr, "\nWARNING: %s.\nWARNING: %s.\n\n", info.Warning, advice)
		}
	}
	if *driverName == "" && drivers.Default() == "" {
		logger.Warn("Groundstop has no virtual machine driver for this platform yet, so this daemon cannot start sandboxes; see docs/DEVELOPMENT.md for --driver fake")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := d.Run(ctx); err != nil {
		if errors.Is(err, daemon.ErrAlreadyRunning) {
			// Say whose it is, so the user knows how to stop it.
			if backend, berr := a.services(); berr == nil {
				if st, serr := backend.Status(instance(layout)); serr == nil && st.Loaded {
					err = fmt.Errorf("%w; the service %s runs it, and groundstop stop stops it", err, st.Name)
				}
			}
		}
		return a.fail(c, err)
	}
	return ExitOK
}

// ---- sandbox run ----

func (a *App) cmdSandboxRun(args []string) int {
	const synopsis = `run [path | --scratch] [--task "..."] [--until 8h|07:30] [--accept <hash>] [--model <provider>] [--allow-tags] [--driver <name>] [--host [--confirm-host <token>]] [--json]`
	c := a.newCommand("run")
	task := c.fs.String("task", "", "first message for the agent; replaces agent.task")
	until := c.fs.String("until", "", `how long the agent works: a duration ("8h") or a clock time ("07:30"); replaces agent.until`)
	scratch := c.fs.Bool("scratch", false, "start in a new, empty folder that Groundstop makes, instead of a folder of yours")
	acceptHash := c.fs.String("accept", "", "hash of the access-widening fields you accept, as printed when the file was refused")
	allowTags := c.fs.Bool("allow-tags", false, "allow an image reference without a digest")
	driverName := c.fs.String("driver", "", "require the daemon to use this driver")
	thinking := c.fs.String("thinking", "", "the agent's thinking level: off, low, medium, high or xhigh")
	approvals := c.fs.String("approvals", "", "auto: the agent's questions are answered yes; ask: they wait for you")
	model := c.fs.String("model", "", "the model provider to use, by name (groundstop provider ls); replaces model.provider")
	onHost := c.fs.Bool("host", false, "run the agent on this computer itself, NOT in a sandbox, in the folder itself; needs groundstop settings host-agents on, and asks every time")
	confirmHost := c.fs.String("confirm-host", "", "with --host: the token printed with the warning, for a run that cannot ask")
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	if *onHost {
		if *driverName != "" {
			return a.usageError(c, synopsis, "--host and --driver cannot go together")
		}
		*driverName = drivers.Host
	} else if *confirmHost != "" {
		return a.usageError(c, synopsis, "--confirm-host goes with --host")
	}
	path := "."
	if len(c.args) == 1 {
		if *scratch {
			return a.usageError(c, synopsis, "--scratch starts in a new folder; leave out the path")
		}
		path = c.args[0]
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return a.fail(c, err)
	}
	req := api.CreateRequest{Path: abs, Accept: *acceptHash, AllowTags: *allowTags, Driver: *driverName, Thinking: *thinking, ApprovalMode: *approvals, Provider: *model, ConfirmHost: *confirmHost}
	if *scratch {
		req.Path, req.Scratch = "", true
	}
	c.fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "task":
			req.Task = task
		case "until":
			req.Until = until
		}
	})
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}

	var sb api.Sandbox
	for attempt := 0; ; attempt++ {
		sb, err = cl.Create(background(), req)
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Code == api.CodeHostConfirmationRequired && apiErr.Host != nil && attempt < 3 {
			token, code := a.confirmHost(c, apiErr, req.ConfirmHost)
			if code >= 0 {
				return code
			}
			req.ConfirmHost = token
			continue
		}
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeAcceptanceRequired || apiErr.Acceptance == nil {
			break
		}
		// The sandbox file asks for more than the sealed default. Only the
		// user can accept that: at a prompt, or by passing the hash.
		acc := apiErr.Acceptance
		if *c.json {
			a.printJSON(api.ErrorBody{Error: apiErr})
			return ExitWaiting
		}
		a.showAcceptance(acc)
		if req.Accept != "" {
			fmt.Fprintf(a.Stderr, "\nThe hash passed with --accept does not match. Nothing was started.\n")
			return ExitWaiting
		}
		if !a.Interactive || attempt >= 3 {
			fmt.Fprintf(a.Stderr, "\nNothing was started. To accept exactly the above, run again with:\n  --accept %s\n", acc.Hash)
			return ExitWaiting
		}
		if !a.confirm("\nAccept these for this sandbox file?") {
			fmt.Fprintln(a.Stderr, "Not accepted. Nothing was started.")
			return ExitWaiting
		}
		req.Accept = acc.Hash
	}
	if err != nil {
		return a.fail(c, err)
	}

	if *c.json {
		a.printJSON(sb)
	} else {
		a.warn(sb.Warnings)
		fmt.Fprintf(a.Stdout, "Started sandbox %s (%s)\n", sb.ID, sb.Name)
		a.printSandbox(sb, false)
		fmt.Fprintf(a.Stdout, "\nTalk to it with: groundstop sandbox chat %s\nFollow it with:  groundstop sandbox events %s --follow\n", sb.ID, sb.ID)
	}
	if sb.State == store.StateFailed {
		return ExitFailure
	}
	return ExitOK
}

// confirmHost shows the warning of a host_confirmation_required answer and
// asks the user to confirm that the agent runs on this computer itself
// (SPEC 14.1). It returns the token to send again, or an exit code when
// nothing more is to be done. given is the token already sent, if any.
func (a *App) confirmHost(c *command, apiErr *api.Error, given string) (string, int) {
	hc := apiErr.Host
	if *c.json {
		a.printJSON(api.ErrorBody{Error: apiErr})
		return "", ExitWaiting
	}
	folder := "a new, empty folder that Groundstop makes"
	if hc.Folder != "" {
		folder = strconv.Quote(hc.Folder)
	}
	fmt.Fprintf(a.Stderr, "\nWARNING: NOT A SANDBOX.\n%s\n\n  Folder: %s\n", wrap(hc.Warning, 76), folder)
	if given != "" {
		fmt.Fprintf(a.Stderr, "\nThe token passed with --confirm-host does not match this folder. Nothing was started.\n")
		return "", ExitWaiting
	}
	if !a.Interactive {
		fmt.Fprintf(a.Stderr, "\nNothing was started. To confirm exactly the above, run again with:\n  --confirm-host %s\n", hc.Token)
		return "", ExitWaiting
	}
	if !a.confirm("\nRun this agent on this computer, with your rights?") {
		fmt.Fprintln(a.Stderr, "Not confirmed. Nothing was started.")
		return "", ExitWaiting
	}
	return hc.Token, -1
}

// wrap breaks text into lines of at most width characters, at spaces.
func wrap(text string, width int) string {
	var b strings.Builder
	line := 0
	for _, word := range strings.Fields(text) {
		if line > 0 && line+1+len(word) > width {
			b.WriteByte('\n')
			line = 0
		} else if line > 0 {
			b.WriteByte(' ')
			line++
		}
		b.WriteString(word)
		line += len(word)
	}
	return b.String()
}

// showAcceptance prints what a sandbox file asks for. The values come from
// a file that may be someone else's, so each is printed quoted: it cannot
// move the cursor or recolor the terminal.
func (a *App) showAcceptance(acc *api.Acceptance) {
	fmt.Fprintln(a.Stderr, "This sandbox file asks for more than the sealed default:")
	if acc.File != "" {
		fmt.Fprintf(a.Stderr, "  %s\n", strconv.Quote(acc.File))
	}
	fmt.Fprintln(a.Stderr)
	for _, f := range acc.Fields {
		fmt.Fprintf(a.Stderr, "  %s = %s\n      %s\n", f.Field, strconv.Quote(f.Value), f.Why)
	}
}

// ---- sandbox ls ----

func (a *App) cmdSandboxLs(args []string) int {
	const synopsis = "ls [--json]"
	c := a.newCommand("ls")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	list, err := cl.List(background())
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(api.SandboxList{Sandboxes: list})
		return ExitOK
	}
	if len(list) == 0 {
		fmt.Fprintln(a.Stdout, "No sandboxes.")
		return ExitOK
	}
	var warnings []string
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tSTATE\tNETWORK\tCHANGES\tISOLATION")
	for _, sb := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", sb.ID, sb.Name, stateText(sb), sb.NetworkMode, sb.PendingChanges, sb.Isolation)
		warnings = append(warnings, sb.Warnings...)
	}
	tw.Flush()
	a.warn(warnings)
	return ExitOK
}

// stateText shows a state together with who says so. A state the agent
// reports about itself is a claim, and is shown as one (SPEC 9).
func stateText(sb api.Sandbox) string {
	s := sb.State
	if sb.StateSource == store.SourceAgent {
		s += " (agent says)"
	}
	if sb.Supervisor == "unresponsive" {
		s += " (supervisor not answering)"
	}
	return s
}

// ---- sandbox show ----

func (a *App) cmdSandboxShow(args []string) int {
	const synopsis = "sandbox show <sandbox> [--json]"
	c := a.newCommand("sandbox show")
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
	if *c.json {
		a.printJSON(sb)
		return ExitOK
	}
	a.warn(sb.Warnings)
	fmt.Fprintf(a.Stdout, "Sandbox %s (%s)\n", sb.ID, sb.Name)
	a.printSandbox(sb, true)
	return ExitOK
}

func (a *App) printSandbox(sb api.Sandbox, detail bool) {
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(tw, "  %s\t%s\n", k, v) }
	row("state", stateText(sb))
	if sb.Error != "" {
		row("error", sb.Error)
	}
	row("machine", sb.Machine)
	row("network", sb.NetworkMode)
	row("driver", fmt.Sprintf("%s (isolation: %s)", sb.Driver, sb.Isolation))
	if detail {
		sup := sb.Supervisor
		if sb.SupervisorPID != 0 {
			sup += fmt.Sprintf(" (pid %d)", sb.SupervisorPID)
		}
		row("supervisor", sup)
		row("created", sb.Created)
		row("last used", sb.LastUsed)
		row("events", fmt.Sprint(sb.LastSeq))
		row("pending changes", fmt.Sprint(sb.PendingChanges))
		if sb.File != "" {
			row("sandbox file", sb.File)
		}
		if sb.AcceptedHash != "" {
			row("accepted hash", sb.AcceptedHash)
		}
		if sb.Spec != nil {
			row("workspace", fmt.Sprintf("%s (%s, apply %s)", sb.Spec.Workspace.Source, sb.Spec.Workspace.Mode, sb.Spec.Workspace.Apply))
			row("resources", fmt.Sprintf("%d cpus, %s memory, %s disk", sb.Spec.Resources.CPUs, sb.Spec.Resources.Memory, sb.Spec.Resources.Disk))
			row("agent", sb.Spec.Agent.Adapter)
		}
		if g := sb.GuestInput; g != nil {
			row("guest input", fmt.Sprintf("%d lines: %d accepted, %d dropped, %d ignored", g.Lines, g.Accepted, g.Dropped, g.Ignored))
		}
	}
	tw.Flush()
}

// ---- sandbox stop ----

func (a *App) cmdSandboxStop(args []string) int {
	const synopsis = "sandbox stop <sandbox> [--json]"
	c := a.newCommand("sandbox stop")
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
	sb, err := cl.Stop(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(sb)
	} else {
		fmt.Fprintf(a.Stdout, "Sandbox %s is %s.\n", sb.ID, sb.State)
		if sb.Error != "" {
			fmt.Fprintf(a.Stdout, "  %s\n", sb.Error)
		}
	}
	return ExitOK
}

// ---- sandbox start ----

func (a *App) cmdSandboxStart(args []string) int {
	const synopsis = "sandbox start <sandbox> [--confirm-host <token>] [--json]"
	c := a.newCommand("sandbox start")
	c.about = "Starts a stopped or failed sandbox again, from the same disk and the sandbox file stored when it was made. " +
		"A sandbox whose agent runs on this computer itself asks for confirmation again."
	confirmHost := c.fs.String("confirm-host", "", "for an agent on this computer: the token printed with the warning, for a start that cannot ask")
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
	req := api.StartRequest{ConfirmHost: *confirmHost}
	var sb api.Sandbox
	for attempt := 0; ; attempt++ {
		sb, err = cl.StartWith(background(), id, req)
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Code != api.CodeHostConfirmationRequired || apiErr.Host == nil || attempt >= 3 {
			break
		}
		token, code := a.confirmHost(c, apiErr, req.ConfirmHost)
		if code >= 0 {
			return code
		}
		req.ConfirmHost = token
	}
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(sb)
	} else {
		a.warn(sb.Warnings)
		fmt.Fprintf(a.Stdout, "Sandbox %s is %s.\n", sb.ID, stateText(sb))
		if sb.Error != "" {
			fmt.Fprintf(a.Stdout, "  %s\n", sb.Error)
		}
	}
	if sb.State == store.StateFailed {
		return ExitFailure
	}
	return ExitOK
}

// ---- sandbox rm ----

func (a *App) cmdSandboxRm(args []string) int {
	const synopsis = "sandbox rm <sandbox> [--yes] [--json]"
	c := a.newCommand("sandbox rm")
	yes := c.fs.Bool("yes", false, "do not ask; remove the sandbox and everything in it")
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
	// Removing a sandbox deletes change sets that were never applied, so
	// the command says so and asks (SPEC 5).
	if !*yes {
		const lost = "its disk, its event log and any change sets that were not applied are deleted and cannot be recovered"
		if !a.Interactive || *c.json {
			msg := fmt.Sprintf("removing sandbox %s is final: %s. Pass --yes to confirm.", id, lost)
			if *c.json {
				a.printJSON(api.ErrorBody{Error: &api.Error{Code: "confirmation_required", Message: msg}})
			} else {
				fmt.Fprintf(a.Stderr, "groundstop sandbox rm: %s\n", msg)
			}
			return ExitWaiting
		}
		fmt.Fprintf(a.Stderr, "Removing sandbox %s (%s) is final: %s.\n", id, sb.Name, lost)
		if !a.confirm("Remove it?") {
			fmt.Fprintln(a.Stderr, "Not removed.")
			return ExitWaiting
		}
	}
	if err := cl.Remove(background(), id); err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(api.Removed{ID: id, Removed: true})
	} else {
		fmt.Fprintf(a.Stdout, "Removed sandbox %s.\n", id)
	}
	return ExitOK
}

// ---- sandbox events ----

func (a *App) cmdSandboxEvents(args []string) int {
	const synopsis = "sandbox events <sandbox> [--follow] [--after <seq>] [--json]"
	c := a.newCommand("sandbox events")
	follow := c.fs.Bool("follow", false, "keep printing events as they are written")
	after := c.fs.Uint64("after", 0, "print only events with a sequence number above this")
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
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err = cl.Events(ctx, id, *after, *follow, func(ev client.Event) error {
		if *c.json {
			// One event per line, exactly as it is in the log.
			_, err := fmt.Fprintf(a.Stdout, "%s\n", ev.Raw)
			return err
		}
		_, err := fmt.Fprintln(a.Stdout, formatEvent(ev.Raw))
		return err
	})
	if err != nil {
		return a.fail(c, err)
	}
	return ExitOK
}

// formatEvent renders one event for a person. Values under "guest" came
// from the guest: they are labelled as such and printed quoted, so that
// guest text is shown as text and can do nothing to the terminal
// (threat model I11, boundary B8).
func formatEvent(raw []byte) string {
	var ev event.Event
	if err := json.Unmarshal(raw, &ev); err != nil {
		return strconv.Quote(string(raw))
	}
	clock := ev.T
	if len(clock) >= 23 {
		clock = clock[11:23]
	}
	var parts []string
	keys := make([]string, 0, len(ev.Data))
	for k := range ev.Data {
		if k != event.GuestKey {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, k+"="+plain(ev.Data[k]))
	}
	if g, ok := ev.Data[event.GuestKey].(map[string]any); ok {
		gkeys := make([]string, 0, len(g))
		for k := range g {
			gkeys = append(gkeys, k)
		}
		sort.Strings(gkeys)
		for _, k := range gkeys {
			parts = append(parts, "guest."+plain(k)+"="+quoted(g[k]))
		}
	}
	return fmt.Sprintf("%6d  %s  %-14s  %s", ev.Seq, clock, ev.Type, strings.Join(parts, " "))
}

// plain prints a host-made value: bare if it is a simple word, quoted
// otherwise.
func plain(v any) string {
	s, ok := v.(string)
	if !ok {
		b, _ := json.Marshal(v)
		return string(b)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return strconv.Quote(s)
		}
	}
	if s == "" {
		return `""`
	}
	return s
}

// quoted prints a guest value. Strings are always quoted, with every
// control and invisible character escaped.
func quoted(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	b, _ := json.Marshal(v)
	return strconv.Quote(string(b))
}

// ---- version ----

func (a *App) cmdVersion(args []string) int {
	const synopsis = "version [--json]"
	c := a.newCommand("version")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	type out struct {
		Client      string       `json:"client"`
		API         string       `json:"api"`
		SandboxFile int          `json:"sandbox_file"`
		Daemon      *api.Version `json:"daemon"`
	}
	o := out{Client: version.Version, API: version.API, SandboxFile: version.SandboxFile}
	if cl, err := a.connect(); err == nil {
		if v, err := cl.Version(background()); err == nil {
			o.Daemon = &v
		}
	}
	if *c.json {
		a.printJSON(o)
		return ExitOK
	}
	fmt.Fprintf(a.Stdout, "groundstop %s (API %s, sandbox file spec %d)\n", o.Client, o.API, o.SandboxFile)
	switch {
	case o.Daemon == nil:
		fmt.Fprintln(a.Stdout, "daemon: not running")
	case o.Daemon.Driver == "":
		fmt.Fprintf(a.Stdout, "daemon: %s, no driver\n", o.Daemon.Daemon)
	default:
		fmt.Fprintf(a.Stdout, "daemon: %s, driver %s (isolation: %s)\n", o.Daemon.Daemon, o.Daemon.Driver, o.Daemon.Isolation)
		a.warn(o.Daemon.Warnings)
	}
	return ExitOK
}
