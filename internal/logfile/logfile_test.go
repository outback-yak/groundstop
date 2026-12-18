//go:build unix

package logfile

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTurn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "supervisor.log")
	if err := Turn(path, 100); err != nil {
		t.Fatalf("a log that is not there: %v", err)
	}
	os.WriteFile(path, []byte(strings.Repeat("a", 100)), 0o600)
	if err := Turn(path, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + Previous); err == nil {
		t.Fatal("a log at its size was turned")
	}
	os.WriteFile(path, []byte(strings.Repeat("b", 101)), 0o600)
	if err := Turn(path, 100); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path + Previous); len(b) != 101 {
		t.Fatalf("the earlier file: %d bytes", len(b))
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the log is still there after a turn")
	}
	// The next turn replaces the earlier file: one is kept, not all.
	os.WriteFile(path, []byte(strings.Repeat("c", 200)), 0o600)
	if err := Turn(path, 100); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path + Previous); len(b) != 200 || b[0] != 'c' {
		t.Fatalf("the earlier file after a second turn: %d bytes", len(b))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("files: %v", entries)
	}
}

// A process whose output goes to a file keeps that file within its size,
// with one earlier file, while it runs: what it writes after a turn is in
// the new file. This test runs itself as that process.
func TestKeep(t *testing.T) {
	if path := os.Getenv("GROUNDSTOP_LOGFILE_TEST"); path != "" {
		stop := Keep(path, 4000, 20*time.Millisecond)
		for i := 0; i < 300; i++ {
			fmt.Fprintf(os.Stderr, "line %03d %s\n", i, strings.Repeat("x", 90))
			if i%3 == 0 {
				fmt.Fprintf(os.Stdout, "out  %03d\n", i)
			}
			time.Sleep(2 * time.Millisecond)
		}
		// Once stop returns, no turn can move what is written next into
		// the earlier file.
		stop()
		fmt.Fprintln(os.Stderr, "the last line")
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.log")
	logf, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run", "^TestKeep$")
	cmd.Env = append(os.Environ(), "GROUNDSTOP_LOGFILE_TEST="+path)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	logf.Close()
	now, _ := os.ReadFile(path)
	before, err := os.ReadFile(path + Previous)
	if err != nil {
		t.Fatalf("300 lines of 100 bytes and a size of 4000, and no earlier file: %v", err)
	}
	if !strings.Contains(string(now), "the last line") || strings.Contains(string(before), "the last line") {
		t.Errorf("the last line is not in the new file:\n%s", now)
	}
	// Each file passed its size by what was written between two looks.
	if len(now) > 12000 || len(before) > 12000 {
		t.Errorf("sizes: %d now, %d before", len(now), len(before))
	}
	if !strings.Contains(string(now)+string(before), "out  ") {
		t.Error("standard output was lost")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("files: %v", entries)
	}

	// A process whose output goes elsewhere leaves the file alone.
	other := filepath.Join(dir, "other.log")
	os.WriteFile(other, []byte(strings.Repeat("z", 9000)), 0o600)
	if turned, err := turnOwn(other, 4000); turned || err != nil {
		t.Errorf("a file that is not this process's output was turned: %v %v", turned, err)
	}
}
