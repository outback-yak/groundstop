// Package setup installs what the gondolin driver needs to run a machine,
// the parts that are missing and only those, into the data directory. It is
// what "groundstop start" does on a computer that does not have them yet,
// so that one command is enough (SPEC 3.2).
//
// There are three steps, in order, each of which can also be run by hand:
// the engine (Gondolin's engine, the libkrun runner and the guest's kernel:
// scripts/runtime.sh, "make runtime"), the agent ("groundstop image agent")
// and the base disk ("groundstop image build").
//
// A release of Groundstop ships the engine already built, beside the binary
// in libexec/groundstop/engine (scripts/dist.sh). The engine step then copies
// it, and needs neither git nor cargo; without it, the step builds the engine
// from source.
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/image"
	"github.com/outback-yak/groundstop/scripts"
)

// Step is one step of the setup.
type Step struct {
	// Name says what the step installs: "engine", "agent" or "base disk".
	Name string
	// ByHand is the command that runs the step alone.
	ByHand string
}

var (
	// Engine installs Gondolin's engine, the libkrun runner, and the
	// guest's kernel, initrd and stock root file system.
	Engine = Step{Name: "engine", ByHand: "groundstop start"}
	// Agent installs pi into the agent's folder.
	Agent = Step{Name: "agent", ByHand: "groundstop image agent"}
	// BaseDisk builds the disk every sandbox starts from.
	BaseDisk = Step{Name: "base disk", ByHand: "groundstop image build"}
)

// Options says where the parts go and where the progress goes.
type Options struct {
	// Runtime is the data directory, where every step installs.
	Runtime hostconfig.Runtime
	// Parts are where the driver looks for its parts: the data directory,
	// unless config.toml names other places.
	Parts hostconfig.Gondolin
	// Out takes the progress of every step.
	Out io.Writer
	// Shipped is the engine a release ships beside the binary; "" looks for
	// it there (ShippedEngine). Tests name one.
	Shipped string
}

func (opt Options) shipped() string {
	if opt.Shipped != "" {
		return opt.Shipped
	}
	return ShippedEngine()
}

// ShippedEngine returns the folder of the engine a release of Groundstop
// ships, libexec/groundstop/engine beside the folder of the binary (a
// symbolic link to the binary, as Homebrew makes, is followed), or
// $GROUNDSTOP_ENGINE_DIR. It returns "" for a binary built from a checkout,
// which ships none.
func ShippedEngine() string {
	if dir := os.Getenv("GROUNDSTOP_ENGINE_DIR"); dir != "" {
		return dir
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(exe)), "libexec", "groundstop", "engine")
	if !exists(filepath.Join(dir, "ENGINE")) || !exists(filepath.Join(dir, "gondolind")) {
		return ""
	}
	return dir
}

// Stale says whether the engine in the data directory of rt is another one
// than this release ships, so that "groundstop start" installs it again.
func Stale(rt hostconfig.Runtime, parts hostconfig.Gondolin) bool {
	return stale(Options{Runtime: rt, Parts: parts})
}

// stale says whether the engine in the data directory is another one than
// the release ships: an older release's, or one built from source. Only an
// engine in the data directory is replaced; one config.toml places
// elsewhere is the user's.
func stale(opt Options) bool {
	shipped := opt.shipped()
	if shipped == "" || opt.Parts.Gondolind != opt.Runtime.Gondolin().Gondolind {
		return false
	}
	want, err := os.ReadFile(filepath.Join(shipped, "ENGINE"))
	if err != nil {
		return false
	}
	have, err := os.ReadFile(filepath.Join(opt.Runtime.Engine(), "ENGINE"))
	return err != nil || string(have) != string(want)
}

// Missing returns the steps whose parts are not in place, in the order they
// have to run. None means the driver has every part.
func Missing(opt Options) []Step {
	var steps []Step
	agent := !exists(filepath.Join(opt.Parts.AgentDir, "bin", "pi"))
	disk := !exists(opt.Parts.BaseDisk)
	engine := false
	for _, p := range []string{opt.Parts.Gondolind, opt.Parts.KrunRunner, opt.Parts.Kernel, opt.Parts.Initrd} {
		engine = engine || !exists(p)
	}
	// The agent and the disk are made in a machine that boots the stock
	// root file system, which the engine step installs.
	if (agent || disk) && !exists(opt.Runtime.StockRootFS()) {
		engine = true
	}
	engine = engine || stale(opt)
	if engine {
		steps = append(steps, Engine)
	}
	if agent {
		steps = append(steps, Agent)
	}
	if disk {
		steps = append(steps, BaseDisk)
	}
	return steps
}

// Run runs the steps that are missing, in order, and stops at the first
// that fails. Each step can be run again: what an interrupted step left is
// replaced, and a step whose parts are in place is not run.
func Run(ctx context.Context, opt Options) error {
	steps := Missing(opt)
	if len(steps) == 0 {
		return nil
	}
	if err := Ready(opt, steps); err != nil {
		return err
	}
	for i, s := range steps {
		fmt.Fprintf(opt.Out, "\n== Setup %d of %d: %s\n", i+1, len(steps), s.Name)
		var err error
		switch s {
		case Engine:
			err = runEngine(ctx, opt)
		case Agent:
			err = image.InstallAgent(ctx, image.AgentOptions{
				Parts: opt.Parts, StockRootFS: opt.Runtime.StockRootFS(), Version: image.DefaultPi, Out: opt.Out,
			})
		case BaseDisk:
			err = image.Build(ctx, image.BuildOptions{
				Parts: opt.Parts, StockRootFS: opt.Runtime.StockRootFS(), DiskGB: image.DefaultDiskGB,
				Packages: append([]string{}, image.DefaultPackages...), Playwright: image.DefaultPlaywright, Out: opt.Out,
			})
		}
		if err != nil {
			return fmt.Errorf("the %s step failed (by hand: %s): %w", s.Name, s.ByHand, err)
		}
	}
	// A part config.toml places outside the data directory is not
	// installed by any step.
	if left := Missing(opt); len(left) > 0 {
		return fmt.Errorf("the %s step ran, but its parts are still missing where config.toml's [gondolin] table says they are", left[0].Name)
	}
	return nil
}

// Ready says what this computer lacks to run the steps, before any of them
// starts: building Gondolin's engine needs git and Rust's cargo, unless a
// release shipped the engine.
func Ready(opt Options, steps []Step) error {
	for _, s := range steps {
		if s != Engine || opt.shipped() != "" {
			continue
		}
		var lack []string
		if _, err := exec.LookPath("git"); err != nil {
			lack = append(lack, "git (xcode-select --install)")
		}
		if cargo() == "" {
			lack = append(lack, "Rust's cargo (brew install rust, or rustup from https://rustup.rs)")
		}
		if len(lack) > 0 {
			return fmt.Errorf("Gondolin's engine is built from source, which needs %s; install it, then run groundstop start again", strings.Join(lack, " and "))
		}
	}
	return nil
}

// cargo finds Rust's cargo: on the PATH, or where rustup puts it, which a
// shell that has not read rustup's profile does not have on its PATH.
func cargo() string {
	if path, err := exec.LookPath("cargo"); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		if path := filepath.Join(home, ".cargo", "bin", "cargo"); exists(path) {
			return path
		}
	}
	return ""
}

// runEngine runs scripts/runtime.sh, which is part of this binary, with the
// data directory it is to install into.
func runEngine(ctx context.Context, opt Options) error {
	cmd := exec.CommandContext(ctx, "/bin/bash", "-c", scripts.Runtime, "runtime.sh")
	env := append(os.Environ(), "GROUNDSTOP_DATA_DIR="+opt.Runtime.Root, "GROUNDSTOP_SETUP=1")
	if shipped := opt.shipped(); shipped != "" {
		env = append(env, "GONDOLIN_ENGINE_DIR="+shipped)
	}
	if dir := filepath.Dir(cargo()); dir != "." {
		env = append(env, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = opt.Out, opt.Out
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("runtime.sh exited with status %d; its output is above", exit.ExitCode())
		}
		return err
	}
	return nil
}

func exists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
