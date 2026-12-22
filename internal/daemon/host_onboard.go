package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/onboard"
	"github.com/outback-yak/groundstop/internal/setup"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// Onboarding (GET /v1/onboarding): where this computer stands before its
// first sandbox, as steps, and which model suits it. "groundstop setup"
// prints it and does the steps; the web app's welcome page shows it. Like
// the doctor it changes nothing, and it is made of the doctor's checks.

// Onboarding reports on a state directory whose daemon is not running, for
// "groundstop setup" on a computer that has never started one.
func Onboarding(ctx context.Context, layout statedir.Layout) onboard.Report {
	return offline(layout).onboarding(ctx)
}

func (d *Daemon) registerOnboarding() {
	d.routes["onboarding"] = func(w http.ResponseWriter, r *http.Request, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if method(w, r, http.MethodGet) {
			writeJSON(w, http.StatusOK, d.onboarding(r.Context()))
		}
	}
}

func check(c api.Check) onboard.Check {
	return onboard.Check{Name: c.Name, OK: c.OK, Detail: c.Detail, Fix: c.Fix}
}

func (d *Daemon) onboarding(ctx context.Context) onboard.Report {
	running := !d.started.IsZero()
	cfg, cfgCheck := d.checkConfig()
	var out onboard.Report

	// 1. The computer: can it run sandboxes at all, and how much room is there.
	computer := onboard.Step{ID: onboard.StepComputer, Title: "This computer"}
	host := hostinfo.Read()
	platform := onboard.Check{Name: "platform", OK: true, Detail: platformName(host) + ": sandboxes run in virtual machines"}
	vm := drivers.Default() != ""
	if running && d.driver != nil {
		vm = d.driver.Isolation != driver.IsolationNone
		if !vm {
			platform.Detail = fmt.Sprintf("the daemon runs the %s driver, which isolates nothing: for trying the commands only", d.driver.Name)
		}
	}
	if drivers.Default() == "" && !(running && d.driver != nil) {
		platform.OK = false
		platform.Detail = platformName(host) + ": Groundstop has no virtual machine driver for this platform yet. Real sandboxes run on macOS on Apple silicon"
		platform.Fix = "the two-minute demo in docs/DEVELOPMENT.md runs anywhere, with a stand-in that isolates nothing"
	}
	computer.Checks = append(computer.Checks, platform)
	memory := onboard.Check{Name: "memory", OK: true, Detail: "not known"}
	if host.MemoryBytes > 0 {
		memory.Detail = fmt.Sprintf("%s installed, which is %s in the units models are measured in; models may use %s of it (%d%%)",
			onboard.Sold(host.MemoryBytes), onboard.GB(host.MemoryBytes), onboard.GB(host.MemoryBytes*onboard.SharePercent/100), onboard.SharePercent)
	}
	computer.Checks = append(computer.Checks, memory, check(d.checkDisk()))
	if !platform.OK {
		computer.State = onboard.Blocked
	}
	computer.Summary = fmt.Sprintf("%s, %s of memory", platformName(host), onboard.Sold(host.MemoryBytes))
	if disk, err := hostinfo.DiskOf(d.layout.Root); err == nil {
		computer.Summary += fmt.Sprintf(", %s of disk free", onboard.GB(disk.FreeBytes))
	}

	// 2. The daemon, as a login service.
	dmn := onboard.Step{ID: onboard.StepDaemon, Title: "The daemon", Do: "groundstop start"}
	up := onboard.Check{Name: "daemon", OK: running, Detail: "running"}
	if !running {
		up.Detail, up.Fix = "not running", "groundstop start"
	}
	dmn.Checks = append(dmn.Checks, up, check(d.checkStateDir()), check(cfgCheck), check(d.checkService()))
	if running {
		dmn.Checks = append(dmn.Checks, check(d.checkBinary()))
	}
	dmn.Summary = "running, now and at every login"
	for _, c := range dmn.Checks {
		if !c.OK {
			dmn.Summary = c.Detail
			break
		}
	}
	// A daemon someone runs in a terminal is a daemon: the step is done,
	// and its line says that nothing starts it at login.
	if svc := dmn.Checks[3]; running && !svc.OK && dmn.Checks[1].OK && dmn.Checks[2].OK && strings.Contains(svc.Detail, "runs in the foreground") {
		dmn.State, dmn.Do = onboard.Done, ""
		dmn.Summary = "running in a terminal; nothing starts it at login (groundstop start does)"
	}

	// 3. What sandboxes run on: the engine, the agent and the base disk.
	parts := onboard.Step{ID: onboard.StepParts, Title: "What sandboxes run on", Do: "groundstop start"}
	switch {
	case !platform.OK:
		parts.State, parts.Do, parts.Summary = onboard.Blocked, "", "there is no virtual machine driver for this platform"
	case !vm:
		parts.State, parts.Do, parts.Summary = onboard.Done, "", "nothing: the stand-in driver needs no parts"
	default:
		g := cfg.Gondolin
		engine := onboard.Check{Name: "engine", OK: true, Detail: "Gondolin's engine, its runner and the guest's kernel"}
		for _, p := range []struct {
			path string
			kind byte
		}{{g.Gondolind, 'x'}, {g.KrunRunner, 'x'}, {g.Kernel, 'f'}, {g.Initrd, 'f'}} {
			if why := checkPath(p.path, p.kind); why != "" {
				engine.OK, engine.Detail, engine.Fix = false, "not installed yet: "+p.path+" "+why, engineFix()
				break
			}
		}
		if engine.OK && setup.Stale(hostconfig.DefaultRuntime(), g) {
			engine.OK, engine.Detail, engine.Fix = false, "another engine than this release ships", "groundstop start, which installs the release's engine"
		}
		agent := onboard.Check{Name: "agent", OK: true, Detail: "pi, in " + g.AgentDir}
		if why := checkPath(filepath.Join(g.AgentDir, "bin", "pi"), 'f'); why != "" {
			agent.OK, agent.Detail, agent.Fix = false, "pi is not installed yet", "groundstop start, or: groundstop image agent"
		}
		disk := onboard.Check{Name: "base disk", OK: true, Detail: g.BaseDisk}
		if why := checkPath(g.BaseDisk, 'f'); why != "" {
			disk.OK, disk.Detail, disk.Fix = false, "not built yet", "groundstop start, or: groundstop image build"
		}
		parts.Checks = []onboard.Check{engine, agent, disk}
		var missing []string
		for _, c := range parts.Checks {
			if !c.OK {
				missing = append(missing, c.Name)
			}
		}
		parts.Summary = "the engine, the agent and the base disk are installed"
		if len(missing) > 0 {
			parts.Summary = "not installed yet: " + strings.Join(missing, ", ")
		}
	}

	// 4. A model.
	model := onboard.Step{ID: onboard.StepModel, Title: "A model"}
	models, err := d.onboardModels(ctx)
	if err != nil {
		model.State, model.Summary = onboard.Todo, "the models could not be read: "+err.Error()
		model.Do = "groundstop doctor"
	} else {
		free := int64(0)
		if disk, err := hostinfo.DiskOf(existing(d.store().WeightsDir())); err == nil {
			free = disk.FreeBytes
		}
		advice := onboard.Advise(host.MemoryBytes, free, models)
		out.Advice = &advice
		model.State, model.Summary = onboard.Todo, advice.Reason
		var pick *onboard.Fit
		if advice.Pick != "" {
			pick = &advice.Fits[0]
		}
		switch {
		case pick == nil:
			model.Do = "groundstop model ls"
		case pick.Ready:
			model.State, model.Summary = onboard.Done, pick.ID+" is running"
		case pick.Installed:
			model.Summary = pick.ID + " is downloaded and not running"
			model.Do = "groundstop model start " + pick.ID
		case pick.DiskShortBytes > 0:
			model.Summary = fmt.Sprintf("%s suits this computer, but its download of %s needs %s more free disk space",
				pick.ID, onboard.GB(pick.DownloadBytes), onboard.GB(pick.DiskShortBytes))
			model.Do = "groundstop model pull " + pick.ID
		default:
			model.Summary = fmt.Sprintf("%s suits this computer: %s to download, about %s of memory when it runs",
				pick.ID, onboard.GB(pick.DownloadBytes), onboard.GB(pick.MemoryBytes))
			model.Do = "groundstop model pull " + pick.ID
		}
	}

	// 5. A first sandbox.
	first := onboard.Step{ID: onboard.StepSandbox, Title: "A first sandbox", State: onboard.Todo,
		Summary: "none yet", Do: `groundstop run --scratch --task "` + onboard.FirstTask + `"`}
	if entries, err := os.ReadDir(d.layout.Sandboxes()); err == nil {
		n := 0
		for _, e := range entries {
			if e.IsDir() {
				n++
			}
		}
		if n > 0 {
			first.State, first.Do = onboard.Done, ""
			first.Summary = fmt.Sprintf("%d so far; see them with: groundstop ls", n)
		}
	}

	out.Steps = []onboard.Step{computer, dmn, parts, model, first}
	out.Settle()
	return out
}

// onboardModels lists the models the advice chooses from: every recipe,
// and every local provider that is not a recipe's, which is a server the
// user runs.
func (d *Daemon) onboardModels(ctx context.Context) ([]onboard.Model, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return nil, err
	}
	list, _, providers, err := d.modelList(r)
	if err != nil {
		return nil, err
	}
	var out []onboard.Model
	recipes := map[string]bool{}
	for _, m := range list.Models {
		recipes[m.Recipe.ID] = true
		o := onboard.Model{
			ID: m.Recipe.ID, Label: m.Recipe.Label, Bytes: m.Bytes, MemoryBytes: m.Memory,
			Builtin: m.Recipe.Source == "builtin", Default: m.Provider.Default, Prefer: m.Recipe.Prefer,
			Installed: m.Provider.Installed && m.Verified,
			Ready:     m.Provider.State == modelrunner.Ready || m.Provider.State == modelrunner.External,
		}
		if dl := m.Provider.Download; dl != nil {
			o.Have = dl.BytesDone
		}
		// A runtime that is not installed yet is what "model pull" brings;
		// any other problem keeps the model from starting.
		if m.Problem != "" && !strings.Contains(m.Problem, "is not installed") {
			o.Problem = m.Problem
		}
		out = append(out, o)
	}
	for _, p := range d.describeAll(ctx, providers) {
		if recipes[p.Name] || p.Remote || p.Recipe != "" {
			continue
		}
		out = append(out, onboard.Model{
			ID: p.Name, Label: p.Label, Default: p.Default, Installed: p.Installed,
			Ready: p.State == modelrunner.Ready || p.State == modelrunner.External,
			Bytes: p.DownloadBytes, MemoryBytes: p.MemoryBytes,
		})
	}
	return out, nil
}

// existing returns the nearest folder at or above path that exists, to ask
// for the space of a volume a download will be written to.
func existing(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

func platformName(host hostinfo.Info) string {
	switch {
	case host.OS == "darwin" && host.Arch == "arm64":
		return "macOS on Apple silicon"
	case host.OS == "darwin":
		return "macOS on Intel"
	case host.OS == "linux":
		return "Linux on " + host.Arch
	}
	return runtime.GOOS + " on " + runtime.GOARCH
}

// engineFix says how the engine gets installed: copied from what this
// release ships, or else built from source.
func engineFix() string {
	if setup.ShippedEngine() != "" {
		return "groundstop start, which installs the engine this release ships"
	}
	return "groundstop start, which builds it from source (a few minutes; it needs git and Rust's cargo)"
}
