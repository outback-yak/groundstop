package accept

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRememberIsPerPathAndHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accepted.json")
	s := Open(path)

	if ok, err := s.Accepted("/p/groundstop.toml", "h1"); ok || err != nil {
		t.Fatalf("an empty store accepted something: %v %v", ok, err)
	}
	if err := s.Remember("/p/groundstop.toml", "h1"); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		file, hash string
		want       bool
	}{
		{"/p/groundstop.toml", "h1", true},
		{"/p/groundstop.toml", "h2", false}, // the file changed
		{"/q/groundstop.toml", "h1", false}, // the same content somewhere else
		{"", "h1", false},                   // a request without a file is never remembered
		{"/p/groundstop.toml", "", false},
	}
	for _, c := range checks {
		if ok, err := s.Accepted(c.file, c.hash); err != nil || ok != c.want {
			t.Errorf("Accepted(%q, %q) = %v, %v; want %v", c.file, c.hash, ok, err, c.want)
		}
	}

	// The record is on disk: another store on the same file sees it.
	if ok, _ := Open(path).Accepted("/p/groundstop.toml", "h1"); !ok {
		t.Fatal("acceptance was not written to disk")
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("acceptance record mode: %v %v", fi.Mode().Perm(), err)
	}
}

func TestOldHashesArePruned(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "accepted.json"))
	for i := 0; i < perPath+5; i++ {
		if err := s.Remember("/p/groundstop.toml", fmt.Sprintf("h%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := s.Accepted("/p/groundstop.toml", "h0"); ok {
		t.Fatal("the oldest hash was kept beyond the limit")
	}
	if ok, _ := s.Accepted("/p/groundstop.toml", fmt.Sprintf("h%d", perPath+4)); !ok {
		t.Fatal("the newest hash was dropped")
	}
}
