// Package setup installs what the gondolin driver needs to run a machine,
// the parts that are missing and only those, into the data directory. It is
// what "groundstop start" does on a computer that does not have them yet,
// so that one command is enough (SPEC 3.2).
//
// There are three steps, in order, each of which can also be run by hand:
// the engine (Gondolin's engine, the libkrun runner and the guest's kernel:
// scripts/runtime.sh, "make runtime"), the agent ("groundstop image agent")
// and the base disk ("groundstop image build").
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
	Engine = Step{Name: "engine", ByHand: "make runtime"}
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
	if err := Ready(steps); err != nil {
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
// starts: building Gondolin's engine needs git and Rust's cargo.
func Ready(steps []Step) error {
	for _, s := range steps {
		if s != Engine {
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
