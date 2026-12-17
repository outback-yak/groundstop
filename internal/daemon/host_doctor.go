package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/service"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// The doctor (GET /v1/doctor): checks that say what is wrong and how to fix
// it, and the leftovers of earlier runs that nothing owns (host_leftovers.go).

// lowDisk is the free space below which the doctor warns. A sandbox's disk,
// its change sets and a model download all need room.
const lowDisk = 5_000_000_000

// Diagnose runs the doctor on a state directory whose daemon is not
// running, for "groundstop doctor" to say more than "start the daemon".
// It changes nothing.
func Diagnose(ctx context.Context, layout statedir.Layout) api.Doctor {
	return offline(layout).doctor(ctx)
}

// RemoveLeftover removes one leftover of a state directory whose daemon is
// not running.
func RemoveLeftover(layout statedir.Layout, id string) error {
	return offline(layout).removeLeftover(id)
}

// offline is a daemon that serves nothing, for the two functions above.
// It has no driver and no start time.
func offline(layout statedir.Layout) *Daemon {
	return &Daemon{
		opt: Options{Layout: layout}, layout: layout,
		log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		models: &modelrunner.Runner{Dir: layout.Models()},
	}
}

func (d *Daemon) doctor(ctx context.Context) api.Doctor {
	var checks []api.Check
	add := func(c api.Check) { checks = append(checks, c) }

	add(d.checkStateDir())
	cfg, cfgCheck := d.checkConfig()
	add(cfgCheck)
	for _, c := range d.checkDriver(cfg) {
		add(c)
	}
	for _, c := range d.checkProviders(ctx) {
		add(c)
	}
	add(d.checkDisk())
	add(d.checkService())
	if !d.started.IsZero() {
		add(d.checkBinary())
	}
	return api.Doctor{Checks: checks, Leftovers: d.leftovers()}
}

// checkStateDir: the directory and the folders in it that hold sockets and
// sandboxes are the user's alone (SPEC 3.1).
func (d *Daemon) checkStateDir() api.Check {
	c := api.Check{Name: "state directory", OK: true, Detail: d.layout.Root}
	for _, dir := range []string{d.layout.Root, d.layout.Sandboxes(), d.layout.Models()} {
		fi, err := os.Lstat(dir)
		if os.IsNotExist(err) && dir != d.layout.Root {
			continue
		}
		switch {
		case err != nil:
			c.OK, c.Detail, c.Fix = false, err.Error(), "start the daemon once to create it: groundstop start"
		case !fi.IsDir():
			c.OK, c.Detail, c.Fix = false, dir+" is not a folder", "move it away, then: groundstop start"
		case fi.Mode().Perm() != 0o700:
			c.OK, c.Detail, c.Fix = false, fmt.Sprintf("%s has mode %04o; others may read sandboxes and reach the API", dir, fi.Mode().Perm()), "chmod 700 "+dir
		default:
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
				c.OK, c.Detail, c.Fix = false, dir+" belongs to another user", "use a state directory of your own, with "+statedir.EnvVar
			}
		}
		if !c.OK {
			return c
		}
	}
	return c
}

// checkConfig: config.toml reads, and is not open to other users.
func (d *Daemon) checkConfig() (hostconfig.Config, api.Check) {
	path := d.layout.ConfigFile()
	c := api.Check{Name: "configuration", OK: true, Detail: path}
	cfg, err := hostconfig.Load(path)
	if err == nil {
		_, err = provider.All(path)
	}
	fi, statErr := os.Stat(path)
	switch {
	case err != nil:
		c.OK, c.Detail, c.Fix = false, err.Error(), "correct "+path
	case os.IsNotExist(statErr):
		c.Detail = "no " + path + "; the defaults are used"
	case statErr == nil && fi.Mode().Perm()&0o077 != 0:
		c.OK, c.Detail, c.Fix = false, fmt.Sprintf("%s has mode %04o, so other users can read it", path, fi.Mode().Perm()), "chmod 600 "+path
	}
	return cfg, c
}

// checkDriver: the driver the daemon runs, and the parts of the Gondolin
// driver that host configuration names.
func (d *Daemon) checkDriver(cfg hostconfig.Config) []api.Check {
	c := api.Check{Name: "driver", OK: true}
	g := cfg.Gondolin
	// The parts are checked when the daemon uses them, and when the engine
	// is installed, which says that this computer is meant to.
	_, engineErr := os.Stat(g.Gondolind)
	configured := engineErr == nil
	switch {
	case d.started.IsZero():
		c.Detail = "not known: the daemon is not running"
	case d.driver == nil:
		c.OK, c.Detail = false, "Groundstop has no virtual machine driver for this platform yet, so the daemon cannot start sandboxes"
	case d.driver.Isolation == driver.IsolationNone:
		c.Detail = d.driver.Name + ": sandboxes run without a virtual machine (" + d.driver.Warning + ")"
	default:
		c.Detail = d.driver.Name
		if err := d.driverReady(); err != nil {
			c.OK, c.Detail = false, d.driver.Name+", not set up yet: "+err.Error()
			c.Fix = "groundstop start, which installs the missing parts (the checks below say which they are)"
		}
		configured = configured || d.driver.Name == "gondolin"
	}
	out := []api.Check{c}
	if !configured {
		return out
	}

	parts := api.Check{Name: "gondolin", OK: true, Detail: "every part is in place"}
	if missing := g.Missing(); len(missing) > 0 {
		parts.OK = false
		parts.Detail = "config.toml does not say where these are: " + strings.Join(missing, ", ")
		parts.Fix = "set them in the [gondolin] table of " + d.layout.ConfigFile() + ", or leave them out to use the data directory"
	}
	type part struct {
		name, path string
		kind       byte // x: a program, f: a file, d: a folder
	}
	var problems []string
	for _, p := range []part{
		{"gondolind", g.Gondolind, 'x'}, {"krun_runner", g.KrunRunner, 'x'},
		{"kernel", g.Kernel, 'f'}, {"initrd", g.Initrd, 'f'},
	} {
		if p.path == "" {
			continue
		}
		if why := checkPath(p.path, p.kind); why != "" {
			problems = append(problems, p.name+" ("+p.path+") "+why)
		}
	}
	if len(problems) > 0 {
		parts.OK = false
		parts.Detail = strings.Join(problems, "; ")
		parts.Fix = "install Gondolin's parts with \"groundstop start\", or correct their paths in the [gondolin] table of " + d.layout.ConfigFile()
	}
	out = append(out, parts)

	if g.AgentDir != "" {
		agent := api.Check{Name: "agent", OK: true, Detail: "pi, in " + g.AgentDir}
		if why := checkPath(filepath.Join(g.AgentDir, "bin", "pi"), 'f'); why != "" {
			agent.OK, agent.Detail, agent.Fix = false, "pi "+why+" in "+g.AgentDir, "groundstop image agent"
		}
		out = append(out, agent)
	}

	disk := api.Check{Name: "base disk", OK: true, Detail: g.BaseDisk}
	if g.BaseDisk == "" {
		disk.OK, disk.Detail, disk.Fix = false, "config.toml does not name the base disk", "set base_disk in the [gondolin] table of "+d.layout.ConfigFile()
	} else if why := checkPath(g.BaseDisk, 'f'); why != "" {
		disk.OK, disk.Detail, disk.Fix = false, g.BaseDisk+" "+why, "groundstop image build"
	} else if fi, err := os.Stat(g.BaseDisk); err == nil {
		disk.Detail = fmt.Sprintf("%s (%s)", g.BaseDisk, gigabytes(fi.Size()))
	}
	return append(out, disk)
}

// checkPath says what is wrong with a part, or nothing.
func checkPath(path string, kind byte) string {
	if !filepath.IsAbs(path) {
		return "is not an absolute path"
	}
	fi, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		return "does not exist"
	case err != nil:
		return err.Error()
	case kind == 'd' && !fi.IsDir():
		return "is not a folder"
	case kind != 'd' && !fi.Mode().IsRegular():
		return "is not a file"
	case kind == 'x' && fi.Mode().Perm()&0o111 == 0:
		return "is not executable (chmod +x " + path + ")"
	}
	return ""
}

// checkProviders: each local provider's model files are there, and some
// local model server answers. A provider that is stopped is not a problem by
// itself: one computer usually runs one model at a time, and providers that
// share an address take turns there. A remote provider is never asked
// anything.
func (d *Daemon) checkProviders(ctx context.Context) []api.Check {
	list, err := provider.All(d.layout.ConfigFile())
	if err != nil {
		return nil // the configuration check says why
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	described := d.describeAll(ctx, list)
	up, local, first := false, 0, ""
	for _, p := range described {
		if p.Remote {
			continue
		}
		local++
		switch p.State {
		case modelrunner.Ready, modelrunner.External, modelrunner.Starting:
			up = true
		}
		if first == "" && p.Startable() && (p.Download == nil || p.Download.State == api.DownloadDone) {
			first = p.Name
		}
	}
	var out []api.Check
	if local > 0 && !up {
		c := api.Check{Name: "model server", Detail: "no local model server runs, so sandboxes have no model to talk to"}
		c.Fix = "start your model server"
		if first != "" {
			c.Fix = "groundstop provider start " + first
		}
		out = append(out, c)
	}
	for i, p := range described {
		c := api.Check{Name: "provider " + p.Name, OK: true}
		switch {
		case p.Remote:
			c.Detail = "remote, at " + p.BaseURL + "; not asked"
		case p.Download != nil && p.Download.State == api.DownloadRunning:
			c.OK, c.Detail = false, fmt.Sprintf("its model is being downloaded (%s of %s)", gigabytes(p.Download.BytesDone), gigabytes(p.Download.BytesTotal))
			c.Fix = "wait for it: groundstop provider download " + p.Name
		case p.Download != nil && p.Download.State != api.DownloadDone:
			c.OK, c.Detail = false, "its model files are not all there: "+strings.Join(missing(list[i].Files), ", ")
			if p.Download.Error != "" {
				c.Detail += "; " + p.Download.Error
			}
			c.Fix = "put them in place"
			if p.Downloadable {
				c.Fix = "groundstop provider download " + p.Name
			}
		case p.State == modelrunner.Ready:
			c.Detail = "ready at " + p.BaseURL
		case p.State == modelrunner.External:
			c.Detail = "a server Groundstop did not start answers at " + p.BaseURL
		case p.State == modelrunner.Starting:
			c.Detail = "its model server is starting"
		case p.ServedBy != "":
			c.Detail = "stopped; it takes turns with " + p.ServedBy + ", which runs at " + p.BaseURL + " (switch with: groundstop provider start " + p.Name + " --switch)"
		case p.Startable():
			c.Detail = "stopped; start it with: groundstop provider start " + p.Name
		default:
			c.Detail = "nothing answers at " + p.BaseURL + ", and Groundstop has no command to start it"
		}
		out = append(out, c)
	}
	return out
}

// checkDisk: free space on the volume of the state directory.
func (d *Daemon) checkDisk() api.Check {
	c := api.Check{Name: "disk space", OK: true}
	disk, err := hostinfo.DiskOf(d.layout.Root)
	if err != nil {
		c.Detail = "not known: " + err.Error()
		return c
	}
	c.Detail = fmt.Sprintf("%s free of %s", gigabytes(disk.FreeBytes), gigabytes(disk.TotalBytes))
	if disk.FreeBytes < lowDisk {
		c.OK = false
		c.Fix = "free some space: remove sandboxes you no longer need (groundstop sandbox rm), and the leftovers below"
	}
	return c
}

// checkService: the login service of this state directory is installed and
// loaded (SPEC 3.2).
func (d *Daemon) checkService() api.Check {
	c := api.Check{Name: "service", OK: true}
	backend, err := service.System()
	if err != nil {
		c.Detail = "this system has no login service Groundstop knows; run the daemon with: groundstop daemon"
		return c
	}
	instance := service.InstanceFor(d.layout.Root)
	if def, err := statedir.Default(); err == nil && def.Root == d.layout.Root {
		instance = ""
	}
	st, err := backend.Status(instance)
	switch {
	case err != nil:
		c.OK, c.Detail = false, "cannot ask the service manager: "+err.Error()
	case !st.Installed:
		c.OK, c.Detail, c.Fix = false, "no login service is installed for this state directory, so nothing starts the daemon at login", "groundstop start"
		if pid := os.Getpid(); !d.started.IsZero() {
			c.Detail += fmt.Sprintf("; this daemon (process %d) runs in the foreground", pid)
		}
	case !st.Loaded:
		c.OK, c.Detail, c.Fix = false, st.Name+" is installed but not loaded", "groundstop start"
	default:
		c.Detail = st.Name + " is installed and loaded"
		if st.PID != 0 && !d.started.IsZero() && st.PID != os.Getpid() {
			c.Detail += fmt.Sprintf("; it runs process %d, but this daemon is process %d", st.PID, os.Getpid())
		}
	}
	return c
}

// checkBinary: the program the daemon runs is still the one it started
// from. Installing a new binary does not move a running daemon onto it.
func (d *Daemon) checkBinary() api.Check {
	exe := d.opt.Exe
	c := api.Check{Name: "binary", OK: true, Detail: exe}
	fi, err := os.Stat(exe)
	switch {
	case err != nil:
		c.OK, c.Detail, c.Fix = false, exe+" is gone since the daemon started", "groundstop start, with the binary you want it to run"
	case fi.ModTime().After(d.started):
		c.OK, c.Detail, c.Fix = false, exe+" was replaced after the daemon started, so the daemon still runs the old one", "groundstop start"
	}
	return c
}

// sortedKeys returns a map's keys in order.
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
