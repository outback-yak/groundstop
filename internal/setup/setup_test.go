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
	err := Ready([]Step{Engine, Agent})
	if err == nil || !strings.Contains(err.Error(), "cargo") || !strings.Contains(err.Error(), "git") || !strings.Contains(err.Error(), "groundstop start") {
		t.Errorf("ready without git and cargo: %v", err)
	}
	if err := Ready([]Step{Agent, BaseDisk}); err != nil {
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
	if err := Ready([]Step{Engine}); err == nil || strings.Contains(err.Error(), "cargo") {
		t.Errorf("ready with rustup's cargo and no git: %v", err)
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
