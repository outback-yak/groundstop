package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/daemon"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/version"
)

// The commands of this file are specified in docs/API.md and SPEC section 12.

// ---- provider download ----

func (a *App) cmdProviderDownload(args []string) int {
	const synopsis = "provider download <name> [--cancel] [--no-wait] [--json]"
	c := a.newCommand("provider download")
	c.about = "Downloads a local provider's model files with the download command its configuration names, and\n" +
		"shows how far it is. The download runs on its own: stopping this command (Ctrl-C) leaves it\n" +
		"running, and running it again resumes or follows it. --cancel stops it and keeps what was downloaded."
	cancelIt := c.fs.Bool("cancel", false, "stop the download; what was downloaded is kept")
	noWait := c.fs.Bool("no-wait", false, "return at once instead of following the download")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	name, code := a.providerName(c, synopsis, c.args[0])
	if code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	if *cancelIt {
		p, err := cl.CancelDownload(background(), name)
		if err != nil {
			return a.fail(c, err)
		}
		if *c.json {
			a.printJSON(p)
		} else {
			fmt.Fprintf(a.Stdout, "The download of %s is stopped; %s are kept, and the next download resumes from there.\n", name, size(downloaded(p)))
		}
		return ExitOK
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p, err := cl.DownloadProvider(ctx, name, hubToken())
	if err != nil {
		return a.fail(c, err)
	}
	if !*noWait && p.Download != nil && p.Download.State == api.DownloadRunning {
		if !*c.json {
			fmt.Fprintf(a.Stderr, "Downloading the model files of %s. Ctrl-C stops following it; the download goes on.\n", name)
		}
		last := ""
		for p.Download != nil && p.Download.State == api.DownloadRunning {
			select {
			case <-ctx.Done():
				if !*c.json {
					fmt.Fprintf(a.Stderr, "\nStopped following. The download goes on; see it with: groundstop provider ls, or stop it with: groundstop provider download %s --cancel\n", name)
				}
				return ExitOK
			case <-time.After(time.Second):
			}
			if p, err = cl.Provider(ctx, name); err != nil {
				if ctx.Err() != nil {
					return ExitOK
				}
				return a.fail(c, err)
			}
			if line := progress(p.Download); !*c.json && line != last && p.Download.State == api.DownloadRunning {
				fmt.Fprintf(a.Stderr, "\r%-72s", line)
				last = line
			}
		}
		if !*c.json && last != "" {
			fmt.Fprintln(a.Stderr)
		}
	}
	if p.Download != nil && p.Download.State == api.DownloadFailed {
		return a.fail(c, &api.Error{Code: "download_failed", Message: p.Download.Error})
	}
	if *c.json {
		a.printJSON(p)
		return ExitOK
	}
	switch {
	case p.Installed:
		fmt.Fprintf(a.Stdout, "The model files of %s are all there. Start it with: groundstop provider start %s\n", name, name)
	case p.Download != nil && p.Download.State == api.DownloadRunning:
		fmt.Fprintf(a.Stdout, "The model files of %s are downloading: %s. Follow it with: groundstop provider download %s\n", name, progress(p.Download), name)
	default:
		fmt.Fprintf(a.Stdout, "The download of %s ended, but not every model file is there.\n", name)
		return ExitFailure
	}
	return ExitOK
}

func downloaded(p api.Provider) int64 {
	if p.Download == nil {
		return 0
	}
	return p.Download.BytesDone
}

// ---- doctor ----

func (a *App) cmdDoctor(args []string) int {
	const synopsis = "doctor [--clean] [--yes] [--json]"
	c := a.newCommand("doctor")
	c.about = "Checks the installation: the state directory, the driver and its parts, the model providers,\n" +
		"disk space and the login service, and says how to fix what is wrong. It also lists what earlier\n" +
		"runs left behind that nothing owns. --clean removes those, after asking; --yes answers yes in advance.\n" +
		"It works without the daemon too, with fewer checks."
	clean := c.fs.Bool("clean", false, "remove the leftovers it lists, after asking")
	yes := c.fs.Bool("yes", false, "with --clean, remove without asking")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	cl := client.New(layout.Socket())
	running := true
	report, err := cl.Doctor(background())
	switch {
	case errors.Is(err, client.ErrNotRunning):
		// The doctor matters most when the daemon will not start.
		running = false
		report = daemon.Diagnose(background(), layout)
		report.Checks = append([]api.Check{{Name: "daemon", OK: false, Detail: a.notRunning()}}, report.Checks...)
	case err != nil:
		return a.fail(c, err)
	default:
		report.Checks = append(report.Checks, a.checkCommandLine(cl))
	}

	removed := []string{}
	if *clean && len(report.Leftovers) > 0 {
		if !*yes {
			if *c.json || !a.Interactive {
				if *c.json {
					a.printJSON(report)
				}
				fmt.Fprintf(a.Stderr, "groundstop doctor: %d leftovers would be removed; add --yes to remove them without being asked\n", len(report.Leftovers))
				return ExitWaiting
			}
			a.printDoctor(report)
			if !a.confirm(fmt.Sprintf("Remove these %d leftovers? This cannot be undone.", len(report.Leftovers))) {
				fmt.Fprintln(a.Stderr, "Nothing was removed.")
				return ExitWaiting
			}
		}
		for _, l := range report.Leftovers {
			if running {
				err = cl.RemoveLeftover(background(), l.ID)
			} else {
				err = daemon.RemoveLeftover(layout, l.ID)
			}
			if err != nil {
				fmt.Fprintf(a.Stderr, "groundstop doctor: could not remove %s: %s\n", l.ID, client.Describe(err))
				continue
			}
			removed = append(removed, l.ID)
		}
	}

	if *c.json {
		if *clean {
			a.printJSON(struct {
				api.Doctor
				Removed []string `json:"removed"`
			}{report, removed})
		} else {
			a.printJSON(report)
		}
	} else {
		if !*clean || *yes {
			a.printDoctor(report)
		}
		if *clean {
			fmt.Fprintf(a.Stdout, "\nRemoved %d of %d leftovers.\n", len(removed), len(report.Leftovers))
		}
	}
	for _, check := range report.Checks {
		if !check.OK {
			return ExitFailure
		}
	}
	if *clean && len(removed) < len(report.Leftovers) {
		return ExitFailure
	}
	return ExitOK
}

func (a *App) printDoctor(report api.Doctor) {
	for _, check := range report.Checks {
		mark := "ok  "
		if !check.OK {
			mark = "FAIL"
		}
		fmt.Fprintf(a.Stdout, "%s  %-18s %s\n", mark, check.Name, check.Detail)
		if !check.OK && check.Fix != "" {
			fmt.Fprintf(a.Stdout, "      %-18s fix: %s\n", "", check.Fix)
		}
	}
	if len(report.Leftovers) == 0 {
		fmt.Fprintln(a.Stdout, "\nNothing was left behind by earlier runs.")
		return
	}
	fmt.Fprintln(a.Stdout, "\nLeft behind by earlier runs (remove them with: groundstop doctor --clean):")
	for _, l := range report.Leftovers {
		where := l.Path
		if l.PID != 0 {
			where = fmt.Sprintf("process %d", l.PID)
		}
		extra := ""
		if l.Bytes > 0 {
			extra = ", " + size(l.Bytes)
		}
		fmt.Fprintf(a.Stdout, "  %s: %s (%s%s)\n", l.ID, l.Detail, where, extra)
	}
}

// checkCommandLine compares the groundstop on the user's PATH with the
// program running this command, and with the daemon's version: after an
// install, an old daemon or an old binary earlier on the PATH is a common
// reason for a command to behave unlike its documentation.
func (a *App) checkCommandLine(cl *client.Client) api.Check {
	c := api.Check{Name: "command line", OK: true}
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	onPath, err := exec.LookPath("groundstop")
	if err == nil {
		onPath, _ = filepath.Abs(onPath)
		onPath, _ = filepath.EvalSymlinks(onPath)
	}
	v, verr := cl.Version(background())
	switch {
	case err != nil:
		c.OK, c.Detail, c.Fix = false, "groundstop is not on your PATH; this command is "+self, "add the folder of "+self+" to PATH"
	case onPath != self:
		c.OK, c.Detail, c.Fix = false, "the groundstop on your PATH is "+onPath+", but this command is "+self, "remove the one you do not use"
	case verr == nil && v.Daemon != version.Version:
		c.OK, c.Detail, c.Fix = false, fmt.Sprintf("the daemon is version %s and this command %s", v.Daemon, version.Version), "groundstop start, to move the daemon onto this binary"
	case verr == nil && !sameBinary(v):
		c.OK, c.Detail, c.Fix = false, "the daemon runs another build of this version than this command", "groundstop start, to move the daemon onto this binary"
	default:
		c.Detail = self
	}
	return c
}
