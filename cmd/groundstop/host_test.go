package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/store"
)

// The overview answers everything its page shows in one request, with an
// activity feed made from the end of each sandbox's log.
func TestOverview(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")
	sb := h.started(h.project("name = \"overview-test\"\n"))
	if _, err := h.cl.Send(context.Background(), sb.ID, "hello from the test"); err != nil {
		t.Fatal(err)
	}
	var o api.Overview
	h.eventually("the message in the feed", func() bool {
		var err error
		if o, err = h.cl.Overview(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, a := range o.Activity {
			if a.Type == "user.message" && strings.Contains(a.Text, "hello from the test") {
				return true
			}
		}
		return false
	})
	if o.Sandboxes.Total != 1 || o.Daemon.Driver != "fake" || o.Daemon.Isolation != "none" || o.Daemon.StateDir != h.layout.Root ||
		o.Host.CPUs < 1 || o.Host.Disk.FreeBytes <= 0 || o.Providers == nil {
		t.Errorf("overview: %+v", o)
	}
	for i, a := range o.Activity {
		if a.Sandbox != sb.ID || a.Name != "overview-test" || a.T == "" || a.Type == "" {
			t.Errorf("activity %d: %+v", i, a)
		}
		if i > 0 && a.T > o.Activity[i-1].T {
			t.Error("the feed is not newest first")
		}
	}
}

// The doctor checks, lists what earlier runs left, cleans it after asking,
// and works without a daemon.
func TestDoctor(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")

	stdout, _, _ := h.cli("doctor", "--json")
	report := decode[api.Doctor](t, stdout)
	names := map[string]api.Check{}
	for _, c := range report.Checks {
		names[c.Name] = c
	}
	for _, want := range []string{"state directory", "configuration", "driver", "disk space", "service", "binary", "command line"} {
		if _, ok := names[want]; !ok {
			t.Errorf("no %q check in: %s", want, stdout)
		}
	}
	if !names["state directory"].OK || !names["configuration"].OK || len(report.Leftovers) != 0 {
		t.Errorf("a fresh state directory: %s", stdout)
	}
	// A loose mode is found, with the fix.
	os.Chmod(h.layout.ConfigFile(), 0o644)
	stdout, _, code := h.cli("doctor", "--json")
	if c := checkNamed(decode[api.Doctor](t, stdout), "configuration"); code != cli.ExitFailure || c.OK || !strings.Contains(c.Fix, "chmod 600") {
		t.Errorf("a config.toml others can read: exit %d, %+v", code, c)
	}
	os.Chmod(h.layout.ConfigFile(), 0o600)

	// Leftovers: a half-made sandbox and the folder of a provider that is gone.
	half := filepath.Join(h.layout.Sandboxes(), ".new-0123456789ab")
	gone := filepath.Join(h.layout.Models(), "gone")
	for _, dir := range []string{half, gone} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(half, store.MetaFile), []byte("{}"), 0o600)
	stdout, _, _ = h.cli("doctor")
	if !strings.Contains(stdout, "new-0123456789ab") || !strings.Contains(stdout, "model-gone") {
		t.Errorf("doctor does not list the leftovers:\n%s", stdout)
	}
	// Not without a yes.
	if _, _, code := h.cli("doctor", "--clean", "--json"); code != cli.ExitWaiting {
		t.Errorf("--clean without --yes from a script: exit %d", code)
	}
	if _, _, code := h.cliIn("no\n", t.TempDir(), "doctor", "--clean"); code != cli.ExitWaiting {
		t.Errorf("--clean answered no: exit %d", code)
	}
	if _, err := os.Stat(half); err != nil {
		t.Fatal("a leftover was removed without a yes")
	}
	stdout, _, _ = h.cli("doctor", "--clean", "--yes", "--json")
	if !strings.Contains(stdout, `"removed"`) || !strings.Contains(stdout, "model-gone") {
		t.Errorf("doctor --clean --yes: %s", stdout)
	}
	for _, dir := range []string{half, gone} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s is still there", dir)
		}
	}
	if err := h.cl.RemoveLeftover(context.Background(), "model-gone"); err == nil {
		t.Error("a leftover was removed twice")
	}

	// Without a daemon it still checks, and says the daemon is not running.
	h.stopDaemon()
	os.MkdirAll(gone, 0o700)
	stdout, _, code = h.cli("doctor", "--json")
	offline := decode[api.Doctor](t, stdout)
	if code != cli.ExitFailure || len(offline.Checks) == 0 || offline.Checks[0].Name != "daemon" || offline.Checks[0].OK ||
		len(offline.Leftovers) != 1 || offline.Leftovers[0].ID != "model-gone" {
		t.Errorf("doctor without a daemon: exit %d, %s", code, stdout)
	}
	if _, _, code := h.cli("doctor", "--clean", "--yes"); code == cli.ExitWaiting {
		t.Error("cleaning without a daemon waited")
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Error("cleaning without a daemon left the leftover")
	}
}

func checkNamed(d api.Doctor, name string) api.Check {
	for _, c := range d.Checks {
		if c.Name == name {
			return c
		}
	}
	return api.Check{}
}
