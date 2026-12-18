package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/daemon"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/driver/gondolin"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/service"
	"github.com/outback-yak/groundstop/internal/setup"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/version"
	"github.com/outback-yak/groundstop/internal/webapp"
)

// ---- start (the daemon) ----

// daemonPatience is how long "start" waits for the daemon the service started.
const daemonPatience = 15 * time.Second

// sameBinary reports whether a daemon runs the binary this command is: the
// same version and, since two builds of one source tree share a version,
// the same file.
func sameBinary(v api.Version) bool {
	return v.Daemon == version.Version && v.Build == version.Build()
}

func (a *App) cmdStart(args []string) int {
	const synopsis = "start [--driver <name>] [--json]"
	c := a.newCommand("start")
	c.about = "Starts the daemon as a login service for your user: it runs now, at every login, and again whenever\n" +
		"it exits. It needs no administrator rights. Running it again restarts the daemon if anything about it\n" +
		"changed (the driver, or the binary after an upgrade), and otherwise only says that it is running.\n" +
		"To start a sandbox, see: groundstop run"
	driverName := c.fs.String("driver", "", "driver the daemon starts sandboxes with (default: this platform's virtual machine driver, gondolin on macOS on Apple silicon)")
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	if len(c.args) > 0 {
		return a.usageError(c, synopsis, "this starts the daemon and takes no sandbox; to start a sandbox, use: groundstop sandbox start "+c.args[0])
	}
	// The stand-in is never installed as a service (SPEC 3.2).
	if *driverName != "" {
		info, ok := drivers.Lookup(*driverName)
		if !ok {
			return a.fail(c, fmt.Errorf("this build has no driver named %q", *driverName))
		}
		if info.Isolation == driver.IsolationNone {
			return a.fail(c, fmt.Errorf("the driver %q provides no isolation, so it is never installed as a service; "+
				"to try it, run it in the foreground with: groundstop daemon --driver %s", info.Name, info.Name))
		}
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	// The state directory must be one a daemon can serve before a service
	// is pointed at it: launchd would otherwise start a daemon that fails,
	// over and over.
	if err := layout.Ensure(); err != nil {
		return a.fail(c, err)
	}
	if _, err := hostconfig.Load(layout.ConfigFile()); err != nil {
		return a.fail(c, err)
	}
	backend, err := a.services()
	if err != nil {
		return a.fail(c, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return a.fail(c, err)
	}
	cl := client.New(layout.Socket())
	v, verr := cl.Version(background())
	// Without --driver, a daemon that runs keeps a driver it was given:
	// moving it onto a new build must not leave it unable to start
	// sandboxes. Its platform's default it gets without being told.
	if *driverName == "" && verr == nil && v.Driver != "" && v.Driver != drivers.Default() && v.Isolation != string(driver.IsolationNone) {
		*driverName = v.Driver
	}
	spec := service.Spec{
		Instance: instance(layout),
		Exe:      exe,
		Args:     []string{"daemon"},
		StateDir: layout.Root,
		DataDir:  hostconfig.DataDir(),
		LogPath:  layout.DaemonLog(),
	}
	if *driverName != "" {
		spec.Args = append(spec.Args, "--driver", *driverName)
	}
	st, err := backend.Status(spec.Instance)
	if err != nil {
		return a.fail(c, err)
	}

	// A daemon someone started in a terminal holds the state directory. The
	// service's daemon could never take it over; it would only be started
	// and refused again and again.
	if pid, running := daemon.Holder(layout); running && !(st.Loaded && (st.PID == 0 || st.PID == pid)) {
		who := "a daemon"
		if pid > 0 {
			who = fmt.Sprintf("a daemon (process %d)", pid)
		}
		return a.fail(c, fmt.Errorf("%s is already running in the foreground on this state directory; stop it first, then run groundstop start again. "+
			"Its sandboxes keep running and the service's daemon finds them", who))
	}

	// Nothing to do when the service is there, unchanged, and its daemon
	// answers as this very binary. A daemon still running an older build,
	// after an upgrade, is restarted onto the new one.
	changed := false
	if !(st.Installed && st.Loaded && backend.Current(spec) && verr == nil && sameBinary(v)) {
		changed = true
		if !st.Installed && !*c.json {
			if notice := backend.Notice(); notice != "" {
				fmt.Fprintf(a.Stderr, "%s\n\n", notice)
			}
		}
		if err := backend.Install(spec); err != nil {
			return a.fail(c, err)
		}
		deadline := time.Now().Add(daemonPatience)
		for {
			if v, verr = cl.Version(background()); verr == nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if verr != nil {
			return a.fail(c, fmt.Errorf("the service is installed, but its daemon did not answer within %s. Its log, %s, ends with: %s",
				daemonPatience, layout.DaemonLog(), tail(layout.DaemonLog(), 3)))
		}
		if st, err = backend.Status(spec.Instance); err != nil {
			return a.fail(c, err)
		}
	}

	if !*c.json {
		if changed {
			fmt.Fprintln(a.Stdout, "Groundstop is running.")
		} else {
			fmt.Fprintln(a.Stdout, "Groundstop is already running. Nothing was changed.")
		}
		a.printService(st, layout, exe, v)
	}

	// The gondolin driver gets the parts it is missing, so that start is
	// the one command a new computer needs (SPEC 3.2). The daemon finds
	// them at the next request, without a restart.
	if v.Driver == gondolin.Name {
		rt, parts, err := imageParts()
		if err != nil {
			return a.fail(c, err)
		}
		opt := setup.Options{Runtime: rt, Parts: parts, Out: a.progress(c)}
		if steps := setup.Missing(opt); len(steps) > 0 {
			names := make([]string, len(steps))
			for i, s := range steps {
				names[i] = s.Name
			}
			fmt.Fprintf(opt.Out, "\nThe gondolin driver is not set up on this computer yet. Setting up: %s, in %s.\n", strings.Join(names, ", "), rt.Root)
			if steps[0] == setup.Engine && setup.ShippedEngine() == "" {
				fmt.Fprintln(opt.Out, "Gondolin's engine is built from source, which takes a few minutes the first time.")
			}
			ctx, cancel := interruptible()
			err := a.runSetup(ctx, opt)
			cancel()
			if err != nil {
				return a.fail(c, fmt.Errorf("Groundstop is running, but its driver is not set up yet: %w. Run groundstop start again to go on from there", err))
			}
			fmt.Fprintln(opt.Out, "\nThe gondolin driver is set up.")
			// The daemon looks for the parts again when it is asked, and
			// drops its warning.
			if again, err := cl.Version(background()); err == nil {
				v = again
			}
		}
	}

	if *c.json {
		a.printJSON(api.DaemonStarted{Service: serviceJSON(st), StateDir: layout.Root, Changed: changed, Daemon: v})
		return ExitOK
	}
	a.warn(v.Warnings)
	if v.Driver == "" {
		fmt.Fprintln(a.Stdout, "\nGroundstop has no virtual machine driver for this platform yet, so this daemon cannot start sandboxes.")
	}
	fmt.Fprintln(a.Stdout, "\nOpen the web app with: groundstop web start\nStop the daemon with: groundstop stop")
	return ExitOK
}

func (a *App) printService(st service.Status, layout statedir.Layout, exe string, v api.Version) {
	fmt.Fprintf(a.Stdout, "  service    %s (%s)\n", st.Name, st.Kind)
	fmt.Fprintf(a.Stdout, "  file       %s\n", st.File)
	fmt.Fprintf(a.Stdout, "  runs       %s\n", exe)
	fmt.Fprintf(a.Stdout, "  state      %s\n", layout.Root)
	fmt.Fprintf(a.Stdout, "  log        %s\n", layout.DaemonLog())
	d := "daemon " + v.Daemon
	if st.PID > 0 {
		d += fmt.Sprintf(" (process %d)", st.PID)
	}
	if v.Driver != "" {
		d += fmt.Sprintf(", driver %s (isolation: %s)", v.Driver, v.Isolation)
	} else {
		d += ", no driver"
	}
	fmt.Fprintf(a.Stdout, "  daemon     %s\n", strings.TrimPrefix(d, "daemon "))
}

func serviceJSON(st service.Status) api.Service {
	return api.Service{Kind: st.Kind, Name: st.Name, File: st.File, Installed: st.Installed, Loaded: st.Loaded, PID: st.PID}
}

// tail returns the last lines of a small log file as one line of text.
func tail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return "(nothing)"
	}
	if len(b) > 16<<10 {
		b = b[len(b)-16<<10:]
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// ---- stop (the daemon) ----

func (a *App) cmdStop(args []string) int {
	const synopsis = "stop [--json]"
	c := a.newCommand("stop")
	c.about = "Stops the daemon: its login service is stopped and removed, and the web app with it. Sandboxes keep running;\n" +
		"other commands exit with code 3 until a daemon is back (groundstop start)."
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	if len(c.args) > 0 {
		return a.usageError(c, synopsis, "this stops the daemon and takes no sandbox; to stop a sandbox, use: groundstop sandbox stop "+c.args[0])
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	backend, err := a.services()
	if err != nil {
		return a.fail(c, err)
	}
	inst := instance(layout)
	st, err := backend.Status(inst)
	if err != nil {
		return a.fail(c, err)
	}
	out := api.DaemonStopped{StateDir: layout.Root}

	// Count what keeps running while there is still a daemon to ask.
	if list, err := client.New(layout.Socket()).List(background()); err == nil {
		for _, sb := range list {
			if sb.Machine == store.MachineRunning {
				out.SandboxesRunning++
			}
		}
	}
	// The same for model servers: they outlive the daemon too, and a
	// loaded model is too large to leave running without a word.
	if list, err := client.New(layout.Socket()).Providers(background()); err == nil {
		for _, p := range list {
			if p.PID != 0 {
				out.ModelServersRunning = append(out.ModelServersRunning, p.Name)
			}
		}
	}
	holder, running := daemon.Holder(layout)
	ofService := st.Loaded && (st.PID == 0 || st.PID == holder)

	if st.Installed || st.Loaded {
		if err := backend.Remove(inst); err != nil {
			return a.fail(c, err)
		}
		out.Removed = true
		// The daemon lets go of the state directory a moment after the
		// service manager has let go of the daemon.
		for deadline := time.Now().Add(5 * time.Second); running && ofService && time.Now().Before(deadline); {
			if _, still := daemon.Holder(layout); !still {
				running = false
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	if running && !(ofService && out.Removed) {
		out.ForegroundDaemon = max(holder, 1)
	} else if running {
		return a.fail(c, fmt.Errorf("the service was removed, but its daemon (process %d) has not stopped", holder))
	}
	// Closing Groundstop closes the web app with it: a session would
	// otherwise outlive the daemon it talks to.
	if out.WebStopped, err = webapp.Stop(layout); err != nil {
		return a.fail(c, err)
	}
	if st, err = backend.Status(inst); err != nil {
		return a.fail(c, err)
	}
	out.Service = serviceJSON(st)

	if *c.json {
		a.printJSON(out)
		return ExitOK
	}
	if out.Removed {
		fmt.Fprintf(a.Stdout, "Groundstop is stopped. The service %s was stopped and removed.\n", st.Name)
	} else {
		fmt.Fprintln(a.Stdout, "Groundstop was not running as a service. Nothing was removed.")
	}
	if out.WebStopped {
		fmt.Fprintln(a.Stdout, "The web app was stopped; every browser is signed out.")
	}
	if out.ForegroundDaemon > 0 {
		fmt.Fprintf(a.Stdout, "A daemon started in the foreground (process %d) is still running; stop does not end it.\n", holder)
	}
	for _, name := range out.ModelServersRunning {
		fmt.Fprintf(a.Stdout, "The model server of %s keeps running. Stop it with: groundstop provider stop %s\n", name, name)
	}
	switch out.SandboxesRunning {
	case 0:
	case 1:
		fmt.Fprintln(a.Stdout, "1 sandbox keeps running. Bring the daemon back with: groundstop start")
	default:
		fmt.Fprintf(a.Stdout, "%d sandboxes keep running. Bring the daemon back with: groundstop start\n", out.SandboxesRunning)
	}
	return ExitOK
}

// ---- web start ----

func (a *App) cmdWebStart(args []string) int {
	const synopsis = "web start [sandbox] [--print] [--json]"
	c := a.newCommand("web start")
	c.about = "Signs your browser in to the web app and opens it: at the sandbox given, else at this folder's\n" +
		"most recently active sandbox, else at the overview. The sign-in address works once, for 60 seconds."
	print := c.fs.Bool("print", false, "print the sign-in address instead of opening it, for a browser you pick")
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	id := ""
	if len(c.args) == 1 {
		var code int
		if id, code = a.sandbox(c, cl, synopsis, c.args[0]); code >= 0 {
			return code
		}
	} else {
		id = pickSandbox(cl)
	}
	signin, err := cl.Signin(background(), api.SigninRequest{Sandbox: id})
	if err != nil {
		return a.fail(c, err)
	}
	if *print {
		if *c.json {
			a.printJSON(signin)
		} else {
			fmt.Fprintln(a.Stdout, signin.URL)
		}
		return ExitOK
	}
	open := a.OpenURL
	if open == nil {
		open = openInBrowser
	}
	if err := open(signin.URL); err != nil {
		return a.fail(c, fmt.Errorf("the browser could not be opened (%v). Open the address yourself within %d seconds; print it with: groundstop web start --print",
			err, signin.ExpiresIn))
	}
	if *c.json {
		a.printJSON(api.WebStarted{Opened: true, Web: signin.Web, Sandbox: id})
		return ExitOK
	}
	at := ""
	if id != "" {
		at = " at sandbox " + id
	}
	fmt.Fprintf(a.Stdout, "The web app is open%s in your browser, signed in: %s\n", at, signin.Web)
	fmt.Fprintln(a.Stdout, "You stay signed in until the browser closes, you sign out, or you run: groundstop web stop")
	return ExitOK
}

// pickSandbox finds the sandbox "groundstop" alone would carry on with
// (SPEC 12.1): the most recently active one of this folder's project. It
// returns "" when there is none, or when the folder cannot be read as a
// project; the web app then opens at the overview.
func pickSandbox(cl *client.Client) string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	list, err := cl.ListProject(background(), sandboxfile.Find(dir))
	if err != nil || len(list) == 0 {
		return ""
	}
	return list[0].ID
}

// openInBrowser hands an address to the system's opener.
func openInBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			return fmt.Errorf("%w: %s", err, text)
		}
		return err
	}
	return nil
}

// ---- web serve, web stop ----

// cmdWebServe is the web app's own process. The daemon starts it when a
// sign-in is asked for; run by hand, it serves in this terminal.
func (a *App) cmdWebServe(args []string) int {
	const synopsis = "web serve [--json]"
	c := a.newCommand("web serve")
	c.about = "Runs the web app in this terminal, for development. The daemon runs it for you on groundstop web start."
	lockFD := c.fs.Int("lock-fd", -1, "file descriptor that holds the web app's lock (used by the daemon)")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	if err := layout.Ensure(); err != nil {
		return a.fail(c, err)
	}
	cfg, err := hostconfig.Load(layout.ConfigFile())
	if err != nil {
		return a.fail(c, err)
	}
	opt := webapp.Options{Layout: layout, Config: cfg.Web, Log: slog.New(slog.NewTextHandler(a.Stderr, nil))}
	if *lockFD >= 0 {
		if opt.Lock, err = flock.Adopt(uintptr(*lockFD), filepath.Base(layout.WebLock())); err != nil {
			return a.fail(c, err)
		}
	}
	// A hang-up is ignored: the web app has no terminal to lose.
	signal.Ignore(syscall.SIGHUP)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := webapp.Run(ctx, opt); err != nil {
		if errors.Is(err, webapp.ErrAlreadyRunning) {
			if info, ierr := webapp.ReadInfo(layout); ierr == nil {
				err = fmt.Errorf("%w (process %d, %s)", err, info.PID, webapp.Address(info.Port))
			}
		}
		return a.fail(c, err)
	}
	return ExitOK
}

func (a *App) cmdWebStop(args []string) int {
	const synopsis = "web stop [--json]"
	c := a.newCommand("web stop")
	c.about = "Stops the web app at once. Every browser signed in to it is signed out."
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	stopped, err := webapp.Stop(layout)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(api.WebStopped{Stopped: stopped})
	} else if stopped {
		fmt.Fprintln(a.Stdout, "The web app was stopped; every browser is signed out.")
	} else {
		fmt.Fprintln(a.Stdout, "The web app is not running.")
	}
	return ExitOK
}

// ---- status ----

func (a *App) cmdStatus(args []string) int {
	const synopsis = "status [--json]"
	c := a.newCommand("status")
	c.about = "Says what is running: the daemon and its login service, the web app, and how many sandboxes.\n" +
		"It exits with code 3 when the daemon is not running."
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	out := api.Status{StateDir: layout.Root}
	cl := client.New(layout.Socket())
	if v, err := cl.Version(background()); err == nil {
		out.Daemon = &v
		out.DaemonPID, _ = daemon.Holder(layout)
		if list, err := cl.List(background()); err == nil {
			out.Sandboxes.Total = len(list)
			for _, sb := range list {
				if sb.Machine == store.MachineRunning {
					out.Sandboxes.Running++
				}
			}
		}
	}
	if backend, err := a.services(); err == nil {
		if st, err := backend.Status(instance(layout)); err == nil {
			svc := serviceJSON(st)
			out.Service = &svc
		}
	}
	if webapp.Running(layout) {
		if info, err := webapp.ReadInfo(layout); err == nil {
			out.Web.Running, out.Web.Address, out.Web.PID = true, webapp.Address(info.Port), info.PID
		}
	}

	code := ExitOK
	if out.Daemon == nil {
		code = ExitNoDaemon
	}
	if *c.json {
		a.printJSON(out)
		return code
	}
	row := func(k, v string) { fmt.Fprintf(a.Stdout, "%-10s %s\n", k, v) }
	switch {
	case out.Daemon == nil:
		row("daemon", "not running (start it with: groundstop start)")
	default:
		d := "running, version " + out.Daemon.Daemon
		if out.DaemonPID > 0 {
			d = fmt.Sprintf("running (process %d), version %s", out.DaemonPID, out.Daemon.Daemon)
		}
		if out.Daemon.Driver != "" {
			d += fmt.Sprintf(", driver %s (isolation: %s)", out.Daemon.Driver, out.Daemon.Isolation)
		} else {
			d += ", no driver"
		}
		row("daemon", d)
		if !sameBinary(*out.Daemon) {
			row("", "it runs another build than this command; move it onto this one with: groundstop start")
		}
	}
	switch svc := out.Service; {
	case svc == nil:
	case svc.Loaded:
		row("service", "installed and loaded ("+svc.Name+")")
	case svc.Installed:
		row("service", "installed but not loaded ("+svc.Name+")")
	case out.Daemon != nil:
		row("service", "not installed: this daemon was started in a terminal")
	default:
		row("service", "not installed")
	}
	if out.Web.Running {
		row("web app", "running at "+out.Web.Address+" (open it with: groundstop web start)")
	} else {
		row("web app", "not running")
	}
	if out.Daemon != nil {
		row("sandboxes", fmt.Sprintf("%d, of which %d running", out.Sandboxes.Total, out.Sandboxes.Running))
		a.warn(out.Daemon.Warnings)
	}
	row("state", layout.Root)
	return code
}
