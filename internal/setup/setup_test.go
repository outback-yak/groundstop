package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/scripts"
)

// Missing names the steps whose parts are not there, in order, and asks for
// the engine when the agent or the disk is to be made without the stock
// root file system they boot.
func TestMissing(t *testing.T) {
	rt := hostconfig.Runtime{Root: t.TempDir()}
	opt := Options{Runtime: rt, Parts: rt.Gondolin()}
	put := func(paths ...string) {
		t.Helper()
		for _, p := range paths {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, nil, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := func(steps ...Step) {
		t.Helper()
		if got := Missing(opt); !reflect.DeepEqual(got, steps) && !(len(got) == 0 && len(steps) == 0) {
			t.Errorf("missing %v, want %v", got, steps)
		}
	}
	g := opt.Parts

	want(Engine, Agent, BaseDisk)
	put(g.Gondolind, g.KrunRunner, g.Kernel, g.Initrd)
	want(Engine, Agent, BaseDisk) // no stock root file system to make the rest in
	put(rt.StockRootFS())
	want(Agent, BaseDisk)
	put(filepath.Join(g.AgentDir, "bin", "pi"))
	want(BaseDisk)
	put(g.BaseDisk)
	want()

	// Once the agent and the disk are made, the stock root file system is
	// not needed.
	if err := os.Remove(rt.StockRootFS()); err != nil {
		t.Fatal(err)
	}
	want()
	if err := os.Remove(g.Kernel); err != nil {
		t.Fatal(err)
	}
	want(Engine)
}

// The engine is built from source: without git and cargo, nothing starts,
// and the user is told what to install.
func TestReady(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	err := Ready(Options{}, []Step{Engine, Agent})
	if err == nil || !strings.Contains(err.Error(), "cargo") || !strings.Contains(err.Error(), "git") || !strings.Contains(err.Error(), "groundstop start") {
		t.Errorf("ready without git and cargo: %v", err)
	}
	if err := Ready(Options{}, []Step{Agent, BaseDisk}); err != nil {
		t.Errorf("the agent and the disk need neither: %v", err)
	}
	// rustup's cargo is found where rustup puts it.
	home := os.Getenv("HOME")
	cargoBin := filepath.Join(home, ".cargo", "bin", "cargo")
	if err := os.MkdirAll(filepath.Dir(cargoBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cargoBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Ready(Options{}, []Step{Engine}); err == nil || strings.Contains(err.Error(), "cargo") {
		t.Errorf("ready with rustup's cargo and no git: %v", err)
	}
}

// A release ships the engine: then neither git nor cargo is needed.
func TestReadyShipped(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if err := Ready(Options{Shipped: t.TempDir()}, []Step{Engine, Agent}); err != nil {
		t.Errorf("a shipped engine needs no tools: %v", err)
	}
}

// An engine in the data directory that is not the one the release ships
// (an older release's, or one built from source) is installed again; one
// that config.toml places elsewhere is left alone.
func TestStaleEngine(t *testing.T) {
	rt := hostconfig.Runtime{Root: t.TempDir()}
	shipped := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	g := rt.Gondolin()
	for _, p := range []string{g.Gondolind, g.KrunRunner, g.Kernel, g.Initrd, filepath.Join(g.AgentDir, "bin", "pi"), g.BaseDisk} {
		write(p, "")
	}
	write(filepath.Join(shipped, "ENGINE"), "gondolin new\n")
	opt := Options{Runtime: rt, Parts: g, Shipped: shipped}
	if got := Missing(opt); !reflect.DeepEqual(got, []Step{Engine}) {
		t.Errorf("an engine with no stamp (built from source): missing %v", got)
	}
	write(filepath.Join(rt.Engine(), "ENGINE"), "gondolin old\n")
	if got := Missing(opt); !reflect.DeepEqual(got, []Step{Engine}) {
		t.Errorf("an older release's engine: missing %v", got)
	}
	write(filepath.Join(rt.Engine(), "ENGINE"), "gondolin new\n")
	if got := Missing(opt); len(got) != 0 {
		t.Errorf("the shipped engine, installed: missing %v", got)
	}
	write(filepath.Join(rt.Engine(), "ENGINE"), "gondolin old\n")
	elsewhere := g
	elsewhere.Gondolind = filepath.Join(t.TempDir(), "gondolind")
	write(elsewhere.Gondolind, "")
	if got := Missing(Options{Runtime: rt, Parts: elsewhere, Shipped: shipped}); len(got) != 0 {
		t.Errorf("an engine config.toml places elsewhere: missing %v", got)
	}
}

// The binary carries the script that "make runtime" runs, and the script
// leaves the next steps to start when start runs it.
func TestScriptIsEmbedded(t *testing.T) {
	onDisk, err := os.ReadFile(filepath.Join("..", "..", "scripts", "runtime.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if scripts.Runtime != string(onDisk) || !strings.Contains(scripts.Runtime, "GROUNDSTOP_SETUP") {
		t.Error("the embedded runtime.sh is not scripts/runtime.sh, or does not know it runs under start")
	}
}
