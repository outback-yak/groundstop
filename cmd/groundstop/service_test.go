package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/driver/gondolin"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/webapp"
)

// answers reports whether a daemon answers on the harness's socket.
func (h *harness) answers() bool {
	_, err := h.cl.Version(context.Background())
	return err == nil
}

// Starting and closing Groundstop are one command each (SPEC 3.2). The
// service manager is a stand-in; what it is asked to do is the real thing.
func TestStartAndStopTheDaemon(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n") // never the port of a real web app

	// With no daemon and no service, a command says so and names the remedy.
	_, stderr, code := h.cli("ls")
	if code != cli.ExitNoDaemon || !strings.Contains(stderr, "no service is installed") || !strings.Contains(stderr, "groundstop start") {
		t.Fatalf("ls with nothing running: exit %d, %s", code, stderr)
	}

	// The stand-in driver is never installed as a service.
	stdout, stderr, code := h.cli("start", "--driver", "fake")
	if code != cli.ExitFailure || !strings.Contains(stderr, "no isolation") || !strings.Contains(stderr, "groundstop daemon --driver fake") {
		t.Fatalf("start --driver fake: exit %d, %s%s", code, stdout, stderr)
	}
	if _, _, code := h.cli("start", "--driver", "nothing"); code != cli.ExitFailure {
		t.Fatalf("start with an unknown driver exited %d", code)
	}
	if h.answers() {
		t.Fatal("a refused up started a daemon")
	}

	// up: one command, and the daemon answers when it returns. The notice
	// about the background item comes before the service is installed.
	stdout, stderr, code = h.cli("start")
	if code != cli.ExitOK || !strings.Contains(stdout, "Groundstop is running.") || !strings.Contains(stderr, "TEST NOTICE") {
		t.Fatalf("start: exit %d\n%s%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, h.layout.Root) || !strings.Contains(stdout, "groundstop web start") {
		t.Errorf("start does not say where the state is or what to do next:\n%s", stdout)
	}
	if !h.answers() {
		t.Fatal("start returned before the daemon answered")
	}
	if _, _, code := h.cli("ls"); code != cli.ExitOK {
		t.Fatalf("ls after up exited %d", code)
	}

	// up again changes nothing and says so, without the notice.
	stdout, stderr, code = h.cli("start", "--json")
	again := decode[api.DaemonStarted](t, stdout)
	if code != cli.ExitOK || again.Changed || !again.Service.Installed || !again.Service.Loaded || again.Service.PID == 0 ||
		again.StateDir != h.layout.Root || again.Daemon.API != "v1" || strings.Contains(stderr, "NOTICE") {
		t.Fatalf("second up: exit %d, %s%s", code, stdout, stderr)
	}
	servicePID := again.Service.PID

	// A daemon in the foreground cannot take the state directory, and is
	// told which process holds it and how to stop it.
	_, stderr, code = h.cli("daemon")
	if code != cli.ExitFailure || !strings.Contains(stderr, "already running") ||
		!strings.Contains(stderr, "process ") || !strings.Contains(stderr, "groundstop stop") {
		t.Errorf("foreground daemon beside the service: exit %d, %s", code, stderr)
	}

	// The service's daemon dies: the service is still installed, and the
	// advice is to bring it up, which does.
	kill(t, servicePID)
	h.eventually("the killed daemon to let go", func() bool { return !h.answers() })
	_, stderr, code = h.cli("ls")
	if code != cli.ExitNoDaemon || !strings.Contains(stderr, "installed but not loaded") || !strings.Contains(stderr, "groundstop start") {
		t.Errorf("ls with the service's daemon dead: exit %d, %s", code, stderr)
	}
	stdout, _, code = h.cli("start", "--json")
	if revived := decode[api.DaemonStarted](t, stdout); code != cli.ExitOK || !revived.Changed || revived.Service.PID == servicePID || !h.answers() {
		t.Fatalf("start over a dead daemon: exit %d, %s", code, stdout)
	}

	// down: one command. It also closes the web app.
	stdout, _, code = h.cli("web", "start", "--print")
	if code != cli.ExitOK || !strings.HasPrefix(stdout, "http://127.0.0.1:") || !webapp.Running(h.layout) {
		t.Fatalf("web start --print: exit %d, %s", code, stdout)
	}
	stdout, _, code = h.cli("stop", "--json")
	down := decode[api.DaemonStopped](t, stdout)
	if code != cli.ExitOK || !down.Removed || !down.WebStopped || down.Service.Installed || down.Service.Loaded || down.ForegroundDaemon != 0 {
		t.Fatalf("stop: exit %d, %s", code, stdout)
	}
	if h.answers() || webapp.Running(h.layout) {
		t.Fatal("stop left the daemon or the web app running")
	}
	if _, stderr, code := h.cli("ls"); code != cli.ExitNoDaemon || !strings.Contains(stderr, "no service is installed") {
		t.Errorf("ls after down: exit %d, %s", code, stderr)
	}
	// down with nothing installed succeeds and says that nothing was there.
	stdout, _, code = h.cli("stop")
	if code != cli.ExitOK || !strings.Contains(stdout, "was not running as a service") {
		t.Errorf("second down: exit %d, %s", code, stdout)
	}
}

// A daemon run by hand and the service never serve one state directory
// together, and stopping the service stops no sandbox.
func TestServiceBesideAForegroundDaemon(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))

	stdout, stderr, code := h.cli("start")
	if code != cli.ExitFailure || !strings.Contains(stderr, "foreground") || !strings.Contains(stderr, "process ") {
		t.Fatalf("start beside a foreground daemon: exit %d, %s%s", code, stdout, stderr)
	}
	if files, _ := filepath.Glob(filepath.Join(h.base, "svc", "*.json")); len(files) != 0 {
		t.Fatal("a refused up installed a service")
	}
	// down removes nothing, says that the foreground daemon stays, and
	// counts what is running.
	stdout, _, code = h.cli("stop", "--json")
	down := decode[api.DaemonStopped](t, stdout)
	if code != cli.ExitOK || down.Removed || down.ForegroundDaemon == 0 || down.SandboxesRunning != 1 {
		t.Fatalf("stop beside a foreground daemon: exit %d, %s", code, stdout)
	}
	if !h.answers() {
		t.Fatal("stop stopped a daemon it did not start")
	}

	// The foreground daemon goes; the service's daemon finds the sandbox
	// running, and down leaves it running.
	h.stopDaemon()
	if _, stderr, code := h.cli("start"); code != cli.ExitOK {
		t.Fatalf("start: exit %d, %s", code, stderr)
	}
	if got := h.get(sb.ID); got.Machine != store.MachineRunning {
		t.Fatalf("the sandbox did not survive the change of daemons: %+v", got)
	}
	stdout, _, code = h.cli("stop")
	if code != cli.ExitOK || !strings.Contains(stdout, "1 sandbox keeps running") {
		t.Fatalf("stop: exit %d, %s", code, stdout)
	}
	if st, err := store.ReadState(h.layout.Sandbox(sb.ID)); err != nil || st.Machine != store.MachineRunning || !pidAlive(st.SupervisorPID) {
		t.Fatalf("stop stopped a sandbox: %+v, %v", st, err)
	}
}

func pidAlive(pid int) bool { return pid > 1 && syscall.Kill(pid, 0) == nil }

// A stopped sandbox is started again from what it was made of (SPEC 5).
func TestStartAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.startDaemon("--driver", "fake")
	sb := h.start(h.project(""))
	id := sb.ID

	if _, _, code := h.cli("sandbox", "stop", id); code != cli.ExitOK {
		t.Fatalf("stop exited %d", code)
	}
	before := len(h.log(id))
	stdout, stderr, code := h.cli("sandbox", "start", id, "--json")
	started := decode[api.Sandbox](t, stdout)
	if code != cli.ExitOK || started.Machine != store.MachineRunning || started.Supervisor != "running" || started.SupervisorPID == sb.SupervisorPID {
		t.Fatalf("start: exit %d, %s%s", code, stdout, stderr)
	}
	// Starting what is on succeeds and starts nothing new.
	stdout, _, code = h.cli("sandbox", "start", id, "--json")
	if twice := decode[api.Sandbox](t, stdout); code != cli.ExitOK || twice.SupervisorPID != started.SupervisorPID {
		t.Fatalf("start of a running sandbox: exit %d, %s", code, stdout)
	}
	// The event log goes on where it stopped.
	h.eventually("the second life to write events", func() bool { return len(h.log(id)) > before })
	log := h.log(id)
	requireNoGaps(t, log)
	var story []string
	for _, ev := range log {
		if ev.Type == event.TypeSandboxState && ev.Data["source"] == store.SourceHost {
			story = append(story, ev.Data["state"].(string))
		}
	}
	if got := strings.Join(story, " "); got != "starting stopped starting" {
		t.Fatalf("host states in the log: %s", got)
	}

	if stdout, _, code := h.cli("sandbox", "start", "000000000000", "--json"); code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotFound {
		t.Errorf("start of a missing sandbox: exit %d, %s", code, stdout)
	}
	if _, _, code := h.cli("sandbox", "start"); code != cli.ExitUsage {
		t.Errorf("start without an identifier exited %d", code)
	}

	// A daemon that was not started with the stand-in driver does not start
	// a sandbox that was made with it.
	if _, _, code := h.cli("sandbox", "stop", id); code != cli.ExitOK {
		t.Fatalf("stop exited %d", code)
	}
	h.stopDaemon()
	h.startDaemon()
	stdout, _, code = h.cli("sandbox", "start", id, "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeDriverUnavailable {
		t.Errorf("start under a daemon without the driver: exit %d, %s", code, stdout)
	}
	if got := h.get(id); got.State != store.StateStopped || got.Machine != store.MachineOff {
		t.Errorf("a refused start changed the sandbox: %+v", got)
	}
}

// The command line explains itself, and has one structure: the daemon at
// the top, then one group each for the web app, sandboxes and providers
// (SPEC 12).
func TestHelpAndStructure(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	stdout, _, code := h.cli("help")
	for _, want := range []string{
		"start [--driver", "stop ", "status ", "web start", "web stop", "sandbox show <sandbox>", "sandbox stop <sandbox>",
		"provider add <name>", "provider start <name>", "Exit codes",
	} {
		if code != cli.ExitOK || !strings.Contains(stdout, want) {
			t.Errorf("help (exit %d) does not mention %q", code, want)
		}
	}
	// Every command and every group has help of its own.
	for args, want := range map[string]string{
		"help start":            "Usage: groundstop start [--driver <name>]",
		"start --help":          "--driver <name>",
		"help web":              "Usage: groundstop web <command>",
		"web --help":            "start [sandbox] [--print]",
		"help web start":        "Usage: groundstop web start [sandbox] [--print]",
		"help sandbox":          "Usage: groundstop sandbox <command>",
		"sandbox stop -h":       "Usage: groundstop sandbox stop <sandbox>",
		"help provider add":     "-- /path/to/start-model-server",
		"provider start --help": "--no-wait",
		"help status":           "Usage: groundstop status",
	} {
		stdout, _, code := h.cli(strings.Fields(args)...)
		if code != cli.ExitOK || !strings.Contains(stdout, want) || !strings.Contains(stdout, "Usage:") {
			t.Errorf("groundstop %s: exit %d, want it to mention %q\n%s", args, code, want, stdout)
		}
	}
	// A mistyped command gets a short answer, not the whole manual.
	for args, want := range map[string]string{
		"stat":           `did you mean "start"?`,
		"web stat":       `did you mean "start"?`,
		"sandbox shwo x": `did you mean "show"?`,
		"provider list":  `groundstop help provider`,
		"frobnicate":     `groundstop help`,
	} {
		stdout, stderr, code := h.cli(strings.Fields(args)...)
		if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, want) || strings.Count(stderr, "\n") > 3 {
			t.Errorf("groundstop %s: exit %d\n%s", args, code, stderr)
		}
	}
	if stdout, _, code := h.cli("web", "stat", "--json"); code != cli.ExitUsage || decode[api.ErrorBody](t, stdout).Error.Code != "usage" {
		t.Errorf("mistyped command with --json: exit %d, %s", code, stdout)
	}
	// A command that had another name says where it went.
	for old, now := range map[string]string{
		"up": "groundstop start", "down": "groundstop stop", "open": "groundstop web start",
		"show": "groundstop sandbox show", "events": "groundstop sandbox events", "rm": "groundstop sandbox rm",
		"chat": "groundstop sandbox chat", "send": "groundstop sandbox send",
	} {
		if _, stderr, code := h.cli(old); code != cli.ExitUsage || !strings.Contains(stderr, `is now "`+now+`"`) {
			t.Errorf("groundstop %s: exit %d, %s", old, code, stderr)
		}
	}
	// "start" and "stop" are the daemon's. With a sandbox after them they
	// do nothing and say which command was meant.
	for _, verb := range []string{"start", "stop"} {
		_, stderr, code := h.cli(verb, "0123456789ab")
		if code != cli.ExitUsage || !strings.Contains(stderr, "groundstop sandbox "+verb+" 0123456789ab") {
			t.Errorf("groundstop %s <sandbox>: exit %d, %s", verb, code, stderr)
		}
	}
	if h.answers() {
		t.Fatal("a command with a usage error started a daemon")
	}
	// A command of the specification that is not built says so.
	for _, args := range [][]string{{"image", "pull"}, {"image", "rm", "x"}} {
		_, stderr, code := h.cli(args...)
		if code != cli.ExitFailure || !strings.Contains(stderr, "not built yet") {
			t.Errorf("groundstop %v: exit %d, %s", args, code, stderr)
		}
	}
	if stdout, _, code := h.cli("image", "pull", "--json"); code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotImplemented {
		t.Errorf("image pull --json: exit %d, %s", code, stdout)
	}
	// --json is accepted before the command too, and before a group's.
	for _, args := range [][]string{{"--json", "ls"}, {"sandbox", "--json", "ls"}, {"--json", "sandbox", "ls"}, {"--json", "provider", "ls"}} {
		if stdout, _, code := h.cli(args...); code != cli.ExitNoDaemon || decode[api.ErrorBody](t, stdout).Error.Code != "daemon_not_running" {
			t.Errorf("groundstop %v: exit %d, %s", args, code, stdout)
		}
	}
	if stdout, _, code := h.cli("--json"); code != cli.ExitUsage || decode[api.ErrorBody](t, stdout).Error.Code != "usage" {
		t.Errorf("--json alone: exit %d, %s", code, stdout)
	}
	for _, args := range [][]string{
		{"start", "a", "b"}, {"status", "extra"}, {"web"}, {"sandbox"}, {"provider"}, {"web", "start", "a", "b"},
		{"web", "start", "../x"}, {"web", "stop", "extra"}, {"provider", "add", "x"}, {"provider", "rm"}, {"provider", "rm", "Bad Name"},
	} {
		if _, _, code := h.cli(args...); code != cli.ExitUsage {
			t.Errorf("groundstop %v exited %d, want 2", args, code)
		}
	}
	// Stopping a web app that is not running succeeds.
	if stdout, _, code := h.cli("web", "stop"); code != cli.ExitOK || !strings.Contains(stdout, "not running") {
		t.Errorf("web stop with no web app: exit %d, %s", code, stdout)
	}
	if _, err := os.Stat(h.layout.WebFile()); err == nil {
		t.Error("web stop left a web.json behind")
	}
}

// status says what is running, and a sandbox can be named by the start of
// its identifier or by its name.
func TestStatusAndShortReferences(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")

	stdout, _, code := h.cli("status", "--json")
	st := decode[api.Status](t, stdout)
	if code != cli.ExitNoDaemon || st.Daemon != nil || st.Web.Running || st.StateDir != h.layout.Root || st.Service == nil || st.Service.Installed {
		t.Fatalf("status with nothing running: exit %d, %s", code, stdout)
	}
	if stdout, _, code := h.cli("status"); code != cli.ExitNoDaemon || !strings.Contains(stdout, "groundstop start") {
		t.Errorf("status with nothing running: exit %d\n%s", code, stdout)
	}

	h.startDaemon("--driver", "fake")
	one := h.project("")
	h.writeFile(one, "name = \"alpha\"\n")
	a := h.start(one)
	b := h.start(h.project(""))
	if _, _, code := h.cli("web", "start", "--print"); code != cli.ExitOK {
		t.Fatalf("web start --print exited %d", code)
	}
	stdout, _, code = h.cli("status", "--json")
	st = decode[api.Status](t, stdout)
	if code != cli.ExitOK || st.Daemon == nil || st.Daemon.Driver != "fake" || st.DaemonPID == 0 || !st.Web.Running ||
		!strings.HasPrefix(st.Web.Address, "http://127.0.0.1:") || st.Sandboxes.Total != 2 || st.Sandboxes.Running != 2 {
		t.Fatalf("status with everything running: exit %d, %s", code, stdout)
	}
	stdout, _, _ = h.cli("status")
	for _, want := range []string{"daemon", "started in a terminal", "web app", "running at http://127.0.0.1:", "2, of which 2 running"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("status does not mention %q:\n%s", want, stdout)
		}
	}

	// The whole identifier, the start of it, or the name.
	show := func(ref string) (api.Sandbox, int) {
		stdout, _, code := h.cli("sandbox", "show", ref, "--json")
		if code != cli.ExitOK {
			return api.Sandbox{}, code
		}
		return decode[api.Sandbox](t, stdout), code
	}
	prefix := a.ID[:4]
	for strings.HasPrefix(b.ID, prefix) {
		prefix = a.ID[:len(prefix)+1]
	}
	for _, ref := range []string{a.ID, prefix, "alpha"} {
		if got, code := show(ref); code != cli.ExitOK || got.ID != a.ID {
			t.Errorf("sandbox show %s: exit %d, got %q, want %s", ref, code, got.ID, a.ID)
		}
	}
	// What matches nothing, or more than one, is an error that says so.
	stdout, _, code = h.cli("sandbox", "show", "zzzz", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotFound {
		t.Errorf("a reference that matches nothing: exit %d, %s", code, stdout)
	}
	h.writeFile(one, "name = \"alpha\"\n[agent]\ntask = \"again\"\n")
	c := h.start(one)
	_, stderr, code := h.cli("sandbox", "stop", "alpha")
	if code != cli.ExitFailure || !strings.Contains(stderr, "matches 2 sandboxes") || !strings.Contains(stderr, a.ID) || !strings.Contains(stderr, c.ID) {
		t.Errorf("a name two sandboxes have: exit %d, %s", code, stderr)
	}
	if got := h.get(a.ID); got.Machine != store.MachineRunning {
		t.Fatal("an ambiguous reference stopped a sandbox")
	}
	// The other commands take the same references.
	if _, _, code := h.cli("sandbox", "stop", prefix); code != cli.ExitOK || h.get(a.ID).Machine != store.MachineOff {
		t.Errorf("sandbox stop by the start of an identifier: exit %d", code)
	}
	if stdout, _, code := h.cli("sandbox", "events", prefix); code != cli.ExitOK || !strings.Contains(stdout, "sandbox.state") {
		t.Errorf("sandbox events by the start of an identifier: exit %d", code)
	}
	if _, _, code := h.cli("sandbox", "start", prefix); code != cli.ExitOK || h.get(a.ID).Machine != store.MachineRunning {
		t.Errorf("sandbox start by the start of an identifier: exit %d", code)
	}
	if stdout, _, code := h.cli("web", "start", prefix, "--print", "--json"); code != cli.ExitOK || decode[api.Signin](t, stdout).Sandbox != a.ID {
		t.Errorf("web start by the start of an identifier: exit %d, %s", code, stdout)
	}
	// "run" and "ls" are the same commands with and without their group.
	short, _, _ := h.cli("ls", "--json")
	long, _, _ := h.cli("sandbox", "ls", "--json")
	if len(decode[api.SandboxList](t, short).Sandboxes) != 3 || len(decode[api.SandboxList](t, long).Sandboxes) != 3 {
		t.Errorf("ls and sandbox ls disagree:\n%s\n%s", short, long)
	}
}

// start sets up the driver of its platform when its parts are missing, so
// that one command is enough on a new computer (SPEC 3.2). A step that fails
// leaves the daemon running and says how to go on.
func TestStartSetsUpTheDriver(t *testing.T) {
	if drivers.Default() != gondolin.Name {
		t.Skip("the gondolin driver is not this platform's default")
	}
	h := newHarness(t)
	asked := func() string {
		b, _ := os.ReadFile(filepath.Join(h.base, "setup.txt"))
		return string(b)
	}

	stdout, stderr, code := h.cli("start")
	if code != cli.ExitOK || !strings.Contains(stdout, "Setting up: engine, agent, base disk") || !strings.Contains(stdout, "The gondolin driver is set up.") {
		t.Fatalf("start on an empty data directory: exit %d\n%s%s", code, stdout, stderr)
	}
	if got := asked(); got != "engine, agent, base disk\n" {
		t.Errorf("setup was asked for %q", got)
	}

	// With --json the output stays JSON; the setup's progress goes to the
	// error output.
	stdout, stderr, code = h.cli("start", "--json")
	if started := decode[api.DaemonStarted](t, stdout); code != cli.ExitOK || started.Daemon.Driver != gondolin.Name || !strings.Contains(stderr, "Setting up") {
		t.Errorf("start --json: exit %d, %s%s", code, stdout, stderr)
	}

	if err := os.WriteFile(filepath.Join(h.base, "setup-fails"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code = h.cli("start")
	if code != cli.ExitFailure || !strings.Contains(stderr, "Groundstop is running, but its driver is not set up yet") || !strings.Contains(stderr, "groundstop start again") {
		t.Errorf("start whose setup fails: exit %d, %s", code, stderr)
	}
	if !h.answers() {
		t.Error("a failed setup stopped the daemon")
	}
}
