package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// A sandbox started without a folder gets a new, empty one, named after its
// task, without asking for more than the sealed default. Once the sandbox is
// removed, the folder is a leftover that is listed, not removed.
func TestScratchSandbox(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")

	if _, _, code := h.cli("run", t.TempDir(), "--scratch"); code != cli.ExitUsage {
		t.Errorf("run with a path and --scratch: exit %d, want 2", code)
	}
	stdout, stderr, code := h.cli("run", "--scratch", "--task", "Build a voxel pagoda, in pagoda.html!", "--json")
	if code != cli.ExitOK {
		t.Fatalf("run --scratch: exit %d, %s%s", code, stdout, stderr)
	}
	sb := decode[api.Sandbox](t, stdout)
	real, _ := filepath.EvalSymlinks(h.layout.Scratch())
	if filepath.Dir(sb.Project) != real || !strings.HasPrefix(filepath.Base(sb.Project), "build-a-voxel-pagoda-in-pagoda-") || sb.Name != "build-a-voxel-pagoda-in-pagoda" {
		t.Fatalf("the scratch folder: project %q, name %q", sb.Project, sb.Name)
	}
	if entries, err := os.ReadDir(sb.Project); err != nil || len(entries) != 0 {
		t.Fatalf("the scratch folder is not new and empty: %v, %v", entries, err)
	}
	stdout, _, _ = h.cli("sandbox", "show", sb.ID, "--json")
	if shown := decode[api.Sandbox](t, stdout); shown.Spec == nil || shown.Spec.Workspace.Apply != sandboxfile.ApplyManual || shown.Spec.Network.Mode != "sealed" {
		t.Errorf("a scratch sandbox is not the sealed default: %s", stdout)
	}

	// While its sandbox exists, the folder is no leftover.
	old := time.Now().Add(-time.Hour)
	os.Chtimes(sb.Project, old, old)
	if stdout, _, _ := h.cli("doctor", "--json"); strings.Contains(stdout, "scratch-") {
		t.Errorf("the folder of a sandbox that exists is listed as left behind: %s", stdout)
	}
	h.cli("sandbox", "stop", sb.ID)
	if _, stderr, code := h.cli("sandbox", "rm", sb.ID, "--yes"); code != cli.ExitOK {
		t.Fatalf("sandbox rm: exit %d, %s", code, stderr)
	}
	if _, err := os.Stat(sb.Project); err != nil {
		t.Fatalf("removing the sandbox removed its scratch folder: %v", err)
	}
	os.Chtimes(sb.Project, old, old)
	stdout, _, _ = h.cli("doctor", "--json")
	var found bool
	for _, l := range decode[api.Doctor](t, stdout).Leftovers {
		found = found || (l.ID == "scratch-"+filepath.Base(sb.Project) && l.Path == filepath.Join(h.layout.Scratch(), filepath.Base(sb.Project)))
	}
	if !found {
		t.Errorf("the scratch folder of a removed sandbox is not listed: %s", stdout)
	}
}
