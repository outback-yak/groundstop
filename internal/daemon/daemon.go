// Package daemon is the host process that serves the API and keeps the list
// of sandboxes (SPEC sections 3 and 13).
//
// The daemon holds no sandbox state in memory. The list of sandboxes is the
// content of the sandboxes folder, and the state of each one is asked from
// its supervisor or read from its directory at the moment of the request.
// That is what lets sandboxes outlive the daemon and be found again by the
// next one: there is nothing to rebuild.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/accept"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/logfile"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/version"
)

// Options configure a daemon.
type Options struct {
	// Layout is the state directory.
	Layout statedir.Layout
	// Driver is the name of the driver sandboxes are started with. Empty
	// means none: the daemon serves the API but cannot start a sandbox.
	Driver string
	// Exe and ExeArgs start a supervisor: Exe ExeArgs... supervisor --dir D.
	// Exe defaults to the running binary.
	Exe     string
	ExeArgs []string
	// Log receives the daemon's own log. Nil discards it.
	Log *slog.Logger
	// Providers answers whether a model provider is remote. Nil means the
	// providers of the state directory's config.toml.
	Providers sandboxfile.Providers
	// Limits bound what each supervisor reads from its guest. The zero value
	// means the defaults.
	Limits guest.Limits
	// EventLogBytes is the size at which a sandbox's event log rotates.
	// Zero means the default.
	EventLogBytes int64
}

// Daemon serves the API of one state directory.
type Daemon struct {
	opt      Options
	layout   statedir.Layout
	log      *slog.Logger
	driver   *driver.Info // nil when none was chosen and the platform has none
	accepted *accept.Store

	// driverErr says why the driver cannot start a machine yet, such as
	// parts not installed; nil once it can. driverMu guards it.
	driverMu  sync.Mutex
	driverErr error

	// hostReadiness keeps for a while whether agents can run on this
	// computer itself (host_agents.go).
	hostReadiness hostReadiness

	// createMu makes sandbox creation one at a time. It guards no state:
	// it only keeps two requests from racing on the acceptance record.
	createMu sync.Mutex

	// nameMu makes changes of sandbox names one at a time, so that a rename
	// and a first message never both write name.json (naming.go).
	nameMu sync.Mutex

	// routes are the top-level routes of the daemon's features, by the
	// first word of the path after /v1, and sandboxRoutes their routes
	// under one sandbox, by the word after the identifier. Both are filled
	// in New by the register functions of the feature files.
	routes        map[string]func(w http.ResponseWriter, r *http.Request, rest []string)
	sandboxRoutes map[string]func(w http.ResponseWriter, r *http.Request, id string, rest []string)
	started       time.Time

	// models starts and stops the model servers of local providers.
	models *modelrunner.Runner

	// lastUses keeps what was read from the event logs of sandboxes whose
	// record does not say when they were last used (inspect.go).
	lastUses lastUses

	// webMu makes starting the web app one at a time, and codes are
	// the sign-in codes not yet spent (SPEC 13.1).
	webMu sync.Mutex
	codes *signinCodes
}

// driverReady says why the daemon's driver cannot start a machine yet, or
// nil when it can. Until it can, each call looks again, so parts installed
// while the daemon runs are found without restarting it. The daemon must
// have a driver.
func (d *Daemon) driverReady() error {
	d.driverMu.Lock()
	defer d.driverMu.Unlock()
	if d.driverErr == nil {
		return nil
	}
	if _, err := drivers.Open(d.driver.Name); err != nil {
		d.driverErr = err
		return err
	}
	d.driverErr = nil
	d.log.Info("the driver is set up now", "driver", d.driver.Name)
	return nil
}

// notSetUp is what is said while the driver's parts are missing.
func notSetUp(name string, err error) string {
	return fmt.Sprintf("the %s driver is not set up on this computer yet (%v). "+
		"groundstop start sets it up; groundstop doctor shows what is missing", name, err)
}

// driverWarnings are the warnings about the driver that GET /version and
// the host report carry: the stand-in's own, and a driver not set up yet.
func (d *Daemon) driverWarnings() []string {
	if d.driver == nil {
		return nil
	}
	var w []string
	if d.driver.Warning != "" {
		w = append(w, d.driver.Warning)
	}
	if err := d.driverReady(); err != nil {
		w = append(w, notSetUp(d.driver.Name, err))
	}
	return w
}

// New checks the options and prepares the state directory.
func New(opt Options) (*Daemon, error) {
	d := &Daemon{opt: opt, layout: opt.Layout, log: opt.Log}
	// Which binary this is, read now: the file may be replaced while the
	// daemon runs, and it is still the old one then.
	version.Build()
	if d.log == nil {
		d.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	// Without --driver, the daemon uses its platform's virtual machine
	// driver (SPEC 14).
	if d.opt.Driver == "" {
		d.opt.Driver = drivers.Default()
	}
	if d.opt.Driver != "" {
		info, ok := drivers.Lookup(d.opt.Driver)
		if !ok {
			return nil, fmt.Errorf("this build has no driver named %q", d.opt.Driver)
		}
		d.driver = &info
		// A driver that cannot work on this computer yet, its parts not
		// installed, says so now. The daemon serves all the same and
		// refuses sandboxes, saying why, until the parts are there: a login
		// service that failed at every start would only be restarted.
		if _, err := drivers.Open(d.opt.Driver); err != nil {
			d.driverErr = err
			d.log.Warn("the driver is not set up on this computer yet, so sandboxes are refused until it is",
				"driver", d.opt.Driver, "err", err)
		}
	}
	if d.opt.Exe == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		d.opt.Exe = exe
	}
	if d.opt.Providers == nil {
		// The host's own list, read anew each time it is asked.
		d.opt.Providers = provider.File(d.layout.ConfigFile())
	}
	d.models = &modelrunner.Runner{Dir: d.layout.Models()}
	d.opt.Limits = d.opt.Limits.Normalized()
	if d.opt.EventLogBytes <= 0 {
		d.opt.EventLogBytes = event.DefaultMaxBytes
	}
	if err := d.layout.Ensure(); err != nil {
		return nil, err
	}
	if err := statedir.CheckSocketPath(d.layout.Socket()); err != nil {
		return nil, err
	}
	d.accepted = accept.Open(d.layout.AcceptedFile())
	d.codes = newSigninCodes(time.Now)
	d.started = time.Now()
	d.routes = map[string]func(http.ResponseWriter, *http.Request, []string){}
	d.sandboxRoutes = map[string]func(http.ResponseWriter, *http.Request, string, []string){}
	d.registerChannel()
	d.registerNetwork()
	d.registerWorkspace()
	d.registerNaming()
	d.registerHost()
	d.registerOnboarding()
	return d, nil
}

// ErrAlreadyRunning means another daemon serves this state directory.
var ErrAlreadyRunning = errors.New("a daemon is already running on this state directory")

// Holder reports whether a daemon holds the lock of a state directory, and
// which process it is (0 if the lock does not say). It is how a second
// daemon, and the commands that install the service, name the first.
func Holder(layout statedir.Layout) (pid int, running bool) {
	if !flock.Held(layout.DaemonLock()) {
		return 0, false
	}
	if b, err := os.ReadFile(layout.DaemonLock()); err == nil {
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	return pid, true
}

// Run serves the API on the Unix socket until ctx is done. Stopping the
// daemon stops no sandbox.
func (d *Daemon) Run(ctx context.Context) error {
	// The daemon's log is the file the service points its output at. It is
	// kept within a size, with one earlier file, for as long as the daemon
	// runs; a daemon started in a terminal writes to the terminal.
	stopLog := logfile.Keep(d.layout.DaemonLog(), logfile.DaemonMax, time.Minute)
	defer stopLog()
	lock, err := flock.TryLock(d.layout.DaemonLock())
	if errors.Is(err, flock.ErrLocked) {
		// Say which process it is (SPEC 3.2).
		if pid, _ := Holder(d.layout); pid > 0 {
			return fmt.Errorf("%w (process %d)", ErrAlreadyRunning, pid)
		}
		return ErrAlreadyRunning
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	// The lock file names its holder. The lock itself is what counts; the
	// number is only read while the lock is held.
	if err := lock.Truncate(0); err == nil {
		_, _ = lock.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}

	// Whether an agent can run on this computer itself is found out now,
	// when that is switched on: it runs the user's login shell, which
	// GET /version would otherwise wait for.
	go d.hostAgents(ctx)

	// The lock is ours, so a socket file found here belongs to a daemon
	// that is gone.
	sock := d.layout.Socket()
	if err := os.Remove(sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The API is served on this Unix socket and nowhere else. There is no
	// TCP listener (SPEC 13): access to the socket is the authentication.
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	// The socket is created inside a directory only the user can enter, so
	// the moment before this chmod is not reachable by anyone else.
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		return err
	}

	srv := &http.Server{
		Handler:           d.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// No write timeout: event streams stay open.
		ErrorLog: slog.NewLogLogger(d.log.Handler(), slog.LevelWarn),
	}

	found := d.list()
	running := 0
	for _, sb := range found {
		if sb.Supervisor == supervisorRunning {
			running++
		}
	}
	d.log.Info("daemon started", "socket", sock, "driver", d.opt.Driver,
		"sandboxes_found", len(found), "sandboxes_running", running)

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		srv.Close() // open event streams do not end by themselves
	}
	d.log.Info("daemon stopped; sandboxes keep running")
	return nil
}

// spawnSupervisor starts the supervisor process of a sandbox. lock is the
// sandbox lock, held by the caller; the supervisor inherits it.
func (d *Daemon) spawnSupervisor(dir string, lock *os.File) error {
	return startSupervisor(d.opt.Exe, d.opt.ExeArgs, d.layout.Root, dir, lock)
}
