package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/daemon"
	"github.com/outback-yak/groundstop/internal/onboard"
	"github.com/outback-yak/groundstop/internal/setup"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// "groundstop setup": the one command for a new computer. It reads where
// the computer stands (package onboard, the daemon's GET /v1/onboarding),
// says what it would do, asks once, and then runs the same commands a user
// would: start, model pull, model start, run. It can be run again at any
// time; a step that is done is left alone.

func (a *App) cmdSetup(args []string) int {
	const synopsis = "setup [--check] [--yes] [--model <id>|none] [--no-sandbox] [--json]"
	c := a.newCommand("setup")
	c.about = "Sets up a new computer, step by step: checks the computer, starts the daemon as a login service,\n" +
		"installs what sandboxes run on, gets a model that suits this computer's memory and disk, and starts\n" +
		"a first sandbox. It says what it will do and asks once before it changes anything. Run it again at\n" +
		"any time: a step that is done is left alone, and a download goes on from where it stopped.\n\n" +
		"--check only reports. --yes does not ask, for scripts. Without a terminal and without --yes,\n" +
		"nothing is changed: the steps and their commands are printed, and the exit code is 4 when\n" +
		"something is still to do. When a step fails, groundstop doctor says more."
	checkOnly := c.fs.Bool("check", false, "report where this computer stands, and change nothing")
	yes := c.fs.Bool("yes", false, "do every step without asking")
	modelFlag := c.fs.String("model", "", `the model to get instead of the suggested one; "none" leaves the model step out`)
	noSandbox := c.fs.Bool("no-sandbox", false, "do not start a first sandbox")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	report := a.onboarding(layout)

	if *c.json && (*checkOnly || !*yes) {
		a.printJSON(report)
		return setupCode(report)
	}
	out := a.progress(c)
	fmt.Fprintln(out, "Groundstop setup: what a new computer needs before its first sandbox.")
	fmt.Fprintln(out)
	printSteps(out, report, true)

	if computer := report.Step(onboard.StepComputer); computer != nil && computer.State == onboard.Blocked {
		fmt.Fprintln(out, "\nReal sandboxes cannot run on this computer yet. The two-minute demo in docs/DEVELOPMENT.md shows the commands with a")
		fmt.Fprintln(out, "stand-in that isolates nothing: groundstop daemon --driver fake")
		if *c.json {
			a.printJSON(report)
		}
		return ExitFailure
	}

	// Which model: the flag, else the suggestion, and a person may choose.
	model := report.Step(onboard.StepModel)
	want := ""
	if model != nil && model.State != onboard.Done && *modelFlag != "none" {
		want = *modelFlag
		if want == "" && report.Advice != nil {
			want = report.Advice.Pick
		}
		if *modelFlag != "" && !knownModel(report, *modelFlag) {
			return a.fail(c, fmt.Errorf("there is no model named %q; see: groundstop model ls", *modelFlag))
		}
	}

	plan := setupPlan(report, want, *noSandbox, layout)
	leftOut := func(want string) {
		if f := fitOf(report, want); diskShort(f) {
			fmt.Fprintf(out, "\nThe model %s is left out: its download of %s needs %s more free disk space. Free some, then run groundstop setup again;\n"+
				"\"groundstop doctor\" lists what earlier runs left behind.\n", f.ID, onboard.GB(f.DownloadBytes), onboard.GB(f.DiskShortBytes))
		}
	}
	if len(plan) == 0 && diskShort(fitOf(report, want)) {
		leftOut(want)
		return setupCode(report)
	}
	if len(plan) == 0 {
		fmt.Fprintln(out, "\nEverything is set up.")
		printNext(out, report)
		if *c.json {
			a.printJSON(report)
		}
		return ExitOK
	}
	if *checkOnly {
		leftOut(want)
		fmt.Fprintln(out, "\nSetup would:")
		for _, line := range plan {
			fmt.Fprintln(out, "  - "+line.text)
		}
		fmt.Fprintln(out, "\nDo it with: groundstop setup")
		return setupCode(report)
	}

	if !*yes {
		if !a.Interactive {
			fmt.Fprintln(out, "\nNothing was changed: there is no terminal to ask in. Do every step with \"groundstop setup --yes\",")
			fmt.Fprintln(out, "or run the commands above yourself.")
			return ExitWaiting
		}
		if model != nil && model.State != onboard.Done && *modelFlag == "" {
			want = a.chooseModel(report, want)
			plan = setupPlan(report, want, *noSandbox, layout)
		}
		leftOut(want)
		if len(plan) == 0 {
			return setupCode(report)
		}
		fmt.Fprintln(out, "\nSetup will:")
		for _, line := range plan {
			fmt.Fprintln(out, "  - "+line.text)
		}
		fmt.Fprintln(out)
		if !a.ask("Go ahead?", true) {
			fmt.Fprintln(out, "Nothing was changed. The commands above do the steps one by one.")
			return ExitWaiting
		}
	}

	// The steps, as the commands a user would run. With --json their own
	// output goes to the error output, so that the output is the report.
	stdout := a.Stdout
	defer func() { a.Stdout = stdout }()
	if *c.json {
		a.Stdout = a.Stderr
	}
	for _, line := range plan {
		fmt.Fprintf(out, "\n== %s\n", line.title)
		var code int
		switch line.id {
		case onboard.StepDaemon:
			code = a.cmdStart(nil)
		case onboard.StepModel:
			code = a.setupModel(c, report, want)
		case onboard.StepSandbox:
			code = a.cmdSandboxRun([]string{"--scratch", "--task", onboard.FirstTask})
		}
		if code != ExitOK {
			fmt.Fprintf(a.Stderr, "\nSetup stopped at this step. Run \"groundstop doctor\" to see what is wrong, then \"groundstop setup\" to go on from here.\n")
			return code
		}
	}

	report = a.onboarding(layout)
	fmt.Fprintln(out)
	printSteps(out, report, false)
	if report.Ready {
		fmt.Fprintln(out, "\nGroundstop is set up.")
	} else {
		fmt.Fprintln(out, "\nSome steps are still to do. \"groundstop doctor\" says more about what is wrong.")
	}
	printNext(out, report)
	if *c.json {
		a.Stdout = stdout
		a.printJSON(report)
	}
	return setupCode(report)
}

func setupCode(r onboard.Report) int {
	if r.Ready {
		return ExitOK
	}
	return ExitWaiting
}

// onboarding reads where this computer stands: from the daemon when it
// runs, and without it otherwise. It adds what only this command can see:
// whether the command is on the PATH, and whether the tools are there that
// installing the engine needs.
func (a *App) onboarding(layout statedir.Layout) onboard.Report {
	report, err := client.New(layout.Socket()).Onboarding(background())
	if err != nil {
		// A daemon that does not run, or an older one without the route.
		report = daemon.Onboarding(background(), layout)
		if !errors.Is(err, client.ErrNotRunning) {
			if s := report.Step(onboard.StepDaemon); s != nil && s.State != onboard.Done && len(s.Checks) > 0 {
				s.State, s.Do = onboard.Todo, "groundstop start"
				s.Summary = "an older build of the daemon is running"
				s.Checks[0].Detail, s.Checks[0].Fix = "it does not know this command's questions yet", "groundstop start, which moves it onto this command; sandboxes keep running"
			}
		}
	}
	computer := report.Step(onboard.StepComputer)
	if computer == nil {
		return report
	}
	path := onboard.Check{Name: "command", OK: true}
	self, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	path.Detail = self
	if found, err := exec.LookPath("groundstop"); err != nil {
		path.OK = false
		path.Detail = "groundstop is not on your PATH; this command is " + self
		path.Fix = fmt.Sprintf(`add its folder to your shell's profile: export PATH="%s:$PATH"`, filepath.Dir(self))
	} else if resolved, err := filepath.EvalSymlinks(found); err == nil && resolved != self {
		path.OK = false
		path.Detail = "the groundstop on your PATH is " + resolved + ", but this command is " + self
		path.Fix = "remove the one you do not use"
	}
	computer.Checks = append(computer.Checks, path)

	if parts := report.Step(onboard.StepParts); parts != nil && parts.State == onboard.Todo {
		if rt, cfg, err := imageParts(); err == nil {
			opt := setup.Options{Runtime: rt, Parts: cfg}
			tools := onboard.Check{Name: "tools", OK: true, Detail: "git and Rust's cargo, to build the engine"}
			if setup.ShippedEngine() != "" {
				tools.Detail = "none needed: the engine came with this release"
			}
			if err := setup.Ready(opt, setup.Missing(opt)); err != nil {
				tools.OK, tools.Detail = false, err.Error()
				tools.Fix = "install them, then: groundstop setup"
			}
			computer.Checks = append(computer.Checks, tools)
		}
	}
	// A warning here does not block the steps after it (Report.Settle), but
	// it is shown as something to do.
	if computer.State == onboard.Done {
		for _, ch := range computer.Checks {
			if !ch.OK {
				computer.State = onboard.Todo
			}
		}
	}
	return report
}

// printSteps prints the steps, one line each, and under a step that is not
// done what was found wrong and how to fix it.
func printSteps(out interface{ Write([]byte) (int, error) }, r onboard.Report, detail bool) {
	for i, s := range r.Steps {
		mark := map[string]string{onboard.Done: "ok  ", onboard.Todo: "todo", onboard.Blocked: "wait"}[s.State]
		fmt.Fprintf(out, "%d  %-4s  %-22s %s\n", i+1, mark, s.Title, s.Summary)
		if s.State == onboard.Done || !detail {
			continue
		}
		// A check that the step's own command fixes is not listed: the
		// summary said it, and the doctor has the detail.
		for _, ch := range s.Checks {
			if ch.OK || s.Do != "" && strings.HasPrefix(ch.Fix, s.Do) {
				continue
			}
			fmt.Fprintf(out, "         %-22s %s: %s\n", "", ch.Name, ch.Detail)
			if ch.Fix != "" {
				fmt.Fprintf(out, "         %-22s fix: %s\n", "", ch.Fix)
			}
		}
		if s.Do != "" {
			fmt.Fprintf(out, "         %-22s by hand: %s\n", "", s.Do)
		}
	}
}

type planLine struct{ id, title, text string }

// setupPlan says what setup would do, in the order it does it. Starting
// the daemon also installs the parts, as "groundstop start" does.
func setupPlan(r onboard.Report, model string, noSandbox bool, layout statedir.Layout) []planLine {
	var plan []planLine
	state := func(id string) string {
		if s := r.Step(id); s != nil {
			return s.State
		}
		return onboard.Blocked
	}
	const daemonText = "start the daemon as a login service for your user (no administrator rights; its state is kept in %s)"
	partsText := "install what sandboxes run on: the engine, built from source, the agent and the base disk (a few minutes, about 2.5 GB)"
	if setup.ShippedEngine() != "" {
		partsText = "install what sandboxes run on: the engine this release ships, the agent and the base disk (a minute or two, about 2.5 GB)"
	}
	// "groundstop start" does both: it starts the daemon and installs what
	// is missing.
	dmn, parts := state(onboard.StepDaemon), state(onboard.StepParts)
	switch {
	case dmn == onboard.Todo && parts == onboard.Todo:
		plan = append(plan, planLine{onboard.StepDaemon, "The daemon, and what sandboxes run on", fmt.Sprintf(daemonText, layout.Root) + ", and " + partsText})
	case dmn == onboard.Todo:
		plan = append(plan, planLine{onboard.StepDaemon, "The daemon", fmt.Sprintf(daemonText, layout.Root)})
	case parts == onboard.Todo:
		plan = append(plan, planLine{onboard.StepDaemon, "What sandboxes run on", partsText})
	}
	ready := dmn != onboard.Blocked && parts != onboard.Blocked
	if state(onboard.StepModel) != onboard.Done {
		f := fitOf(r, model)
		if f == nil || !f.Starts || diskShort(f) {
			ready = false
		} else {
			text := fmt.Sprintf("start the model %s, which takes about %s of memory", f.ID, onboard.GB(f.MemoryBytes))
			if !f.Installed {
				text = fmt.Sprintf("download the model %s (%s, checked by checksum; it can be stopped and goes on where it stopped) and start it, which takes about %s of memory",
					f.ID, onboard.GB(f.DownloadBytes), onboard.GB(f.MemoryBytes))
			}
			if f.Sandboxes > 0 {
				text += fmt.Sprintf(" and leaves about %s for sandboxes", onboard.GB(f.RoomBytes))
			}
			plan = append(plan, planLine{onboard.StepModel, "A model: " + f.ID, text})
		}
	}
	if state(onboard.StepSandbox) != onboard.Done && !noSandbox && ready {
		plan = append(plan, planLine{onboard.StepSandbox, "A first sandbox",
			"start a first sandbox in a new, empty folder, with the network sealed, and give its agent a small task"})
	}
	return plan
}

func fitOf(r onboard.Report, id string) *onboard.Fit {
	if r.Advice == nil || id == "" {
		return nil
	}
	for i := range r.Advice.Fits {
		if r.Advice.Fits[i].ID == id {
			return &r.Advice.Fits[i]
		}
	}
	return nil
}

func knownModel(r onboard.Report, id string) bool { return fitOf(r, id) != nil }

// diskShort says a model's download does not fit on the disk, so setup does
// not start it.
func diskShort(f *onboard.Fit) bool { return f != nil && !f.Installed && f.DiskShortBytes > 0 }

// chooseModel shows how each model sits on this computer and asks which
// one to get. Enter takes the suggestion.
func (a *App) chooseModel(r onboard.Report, suggested string) string {
	if r.Advice == nil || len(r.Advice.Fits) == 0 {
		return suggested
	}
	fmt.Fprintf(a.Stderr, "\nModels, for this computer: %s of memory, which is %s in the units below; models may use %s of it. %s of disk is free.\n",
		onboard.Sold(r.Advice.MemoryBytes), onboard.GB(r.Advice.MemoryBytes), onboard.GB(r.Advice.ShareBytes), onboard.GB(r.Advice.DiskFreeBytes))
	for i, f := range r.Advice.Fits {
		note := ""
		if f.ID == suggested {
			note = "  (suggested)"
		}
		fmt.Fprintf(a.Stderr, "  %d  %s%s\n", i+1, f.Why, note)
	}
	fmt.Fprintln(a.Stderr, "  0  none for now: I run a model server myself, or will choose later")
	if suggested == "" {
		fmt.Fprintln(a.Stderr, "\n"+r.Advice.Reason+".")
	}
	for attempt := 0; attempt < 3; attempt++ {
		def := "0"
		if suggested != "" {
			def = suggested
		}
		answer := a.readAnswer(fmt.Sprintf("Which model? [%s] ", def))
		switch {
		case answer == "":
			return suggested
		case answer == "0" || answer == "none":
			return ""
		}
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(r.Advice.Fits) {
			answer = r.Advice.Fits[n-1].ID
		}
		if f := fitOf(r, answer); f != nil {
			if !f.Starts {
				fmt.Fprintf(a.Stderr, "%s.\n", f.Why)
				continue
			}
			return f.ID
		}
		fmt.Fprintf(a.Stderr, "There is no model %q in the list.\n", answer)
	}
	return suggested
}

// setupModel downloads a model's files and starts it. The download is the
// daemon's: while it runs, a first-time user gets the short tour.
func (a *App) setupModel(c *command, r onboard.Report, id string) int {
	f := fitOf(r, id)
	if f == nil {
		return ExitOK
	}
	if !f.Installed {
		if code := a.cmdModelPull([]string{id, "--no-wait"}); code != ExitOK {
			return code
		}
		if !*c.json {
			fmt.Fprintf(a.progress(c), "\nThe download runs in the daemon: Ctrl-C stops following it, not the download, and\n"+
				"\"groundstop setup\" goes on from here. While it runs, this is what you are setting up.\n\n%s\n", tourText)
		}
		if code := a.cmdModelPull([]string{id}); code != ExitOK {
			return code
		}
	}
	return a.cmdProviderStart([]string{id})
}

// printNext ends setup with what to do now: the most useful lines last.
func printNext(out interface{ Write([]byte) (int, error) }, r onboard.Report) {
	fmt.Fprintln(out, "\nNext:")
	if r.Ready {
		fmt.Fprintln(out, `  groundstop run . --task "..."   start a sandbox on a copy of the folder you are in`)
		fmt.Fprintln(out, "  groundstop ls                   the sandboxes; \"groundstop sandbox chat <sandbox>\" talks to one")
		fmt.Fprintln(out, "  groundstop web start            the same in your browser, signed in")
	}
	fmt.Fprintln(out, "  groundstop help tour            what the parts are and what crosses the line, in two minutes")
	fmt.Fprintln(out, "  groundstop help extend          your own models, sandbox files, instructions and skills")
	fmt.Fprintln(out, "  groundstop doctor               when something does not work")
}

// ask asks a yes-or-no question whose answer, with Enter alone, is def.
func (a *App) ask(question string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	switch strings.ToLower(a.readAnswer(question + " " + hint + " ")) {
	case "":
		return def
	case "y", "yes":
		return true
	}
	return false
}

// readAnswer prints a prompt and reads one line, a byte at a time so that
// nothing after the line is taken from the input.
func (a *App) readAnswer(prompt string) string {
	fmt.Fprint(a.Stderr, prompt)
	var line strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := a.Stdin.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				break
			}
			if line.Len() < 128 {
				line.WriteByte(buf[0])
			}
		}
		if err != nil {
			break
		}
	}
	return strings.TrimSpace(line.String())
}
