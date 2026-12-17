package statedir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveOrder(t *testing.T) {
	t.Setenv(EnvVar, "/tmp/explicit")
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg")
	if l, err := Resolve(); err != nil || l.Root != "/tmp/explicit" {
		t.Fatalf("with %s set: %q %v", EnvVar, l.Root, err)
	}
	t.Setenv(EnvVar, "")
	if l, err := Resolve(); err != nil || l.Root != "/tmp/xdg/groundstop" {
		t.Fatalf("with XDG_STATE_HOME set: %q %v", l.Root, err)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/tmp/home")
	if l, err := Resolve(); err != nil || l.Root != "/tmp/home/.local/state/groundstop" {
		t.Fatalf("default: %q %v", l.Root, err)
	}
}

func TestEnsureMakesThePrivateDirectory(t *testing.T) {
	root := filepath.Join(shortTemp(t), "state")
	l := Layout{Root: root}
	if err := l.Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, l.Sandboxes()} {
		fi, err := os.Stat(dir)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: mode %v, err %v; want 0700", dir, fi.Mode().Perm(), err)
		}
	}
	// A directory that was left open to others is closed again.
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := l.Ensure(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(root); fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode after a second Ensure: %v", fi.Mode().Perm())
	}
}

func TestEnsureRefusesWhatCannotWork(t *testing.T) {
	if err := (Layout{Root: "relative/path"}).Ensure(); err == nil {
		t.Fatal("a relative state directory was accepted")
	}
	file := filepath.Join(shortTemp(t), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (Layout{Root: file}).Ensure(); err == nil {
		t.Fatal("a file was accepted as the state directory")
	}
	long := filepath.Join(shortTemp(t), strings.Repeat("d", 90))
	if err := (Layout{Root: long}).Ensure(); err == nil || !strings.Contains(err.Error(), EnvVar) {
		t.Fatalf("a state directory too long for a socket path: %v", err)
	}
}

func TestIDs(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		id, err := NewID()
		if err != nil || !ValidID(id) || seen[id] {
			t.Fatalf("id %q: err %v, repeated %v", id, err, seen[id])
		}
		seen[id] = true
	}
	for _, bad := range []string{"", "a6e776f0c1d", "a6e776f0c1d2a", "A6E776F0C1D2", "a6e776f0c1dg", "../../../etc", "a6e776f0c1d/", ".new-a6e776f", "a6e776f0c1d\n"} {
		if ValidID(bad) {
			t.Errorf("%q passes as an identifier", bad)
		}
	}
}

// shortTemp returns a temporary directory with a path short enough to hold
// a socket.
func shortTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "gr")
	if err != nil || len(dir) > 60 {
		if err == nil {
			os.RemoveAll(dir)
		}
		if dir, err = os.MkdirTemp("/tmp", "gr"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}
