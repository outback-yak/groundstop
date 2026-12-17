package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/eval"
)

func call(args ...string) (string, string, int) {
	var out, errOut strings.Builder
	code := run(context.Background(), args, &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestCommands(t *testing.T) {
	if out, _, code := call(); code != 0 || !strings.Contains(out, "Commands:") {
		t.Errorf("no arguments: %d %q", code, out)
	}
	if _, errOut, code := call("frob"); code != 2 || !strings.Contains(errOut, `unknown command "frob"`) {
		t.Errorf("unknown command: %d %q", code, errOut)
	}
	if out, _, code := call("list"); code != 0 || !strings.Contains(out, "py-pagination") || !strings.Contains(out, "no-kit           thinking medium, kit off") {
		t.Errorf("list: %d %q", code, out)
	}
	if _, errOut, code := call("list", "extra"); code != 2 || !strings.Contains(errOut, `unexpected argument "extra"`) {
		t.Errorf("list with an argument: %d %q", code, errOut)
	}
	if _, errOut, code := call("toolcalls"); code != 2 || !strings.Contains(errOut, "--server is required") {
		t.Errorf("toolcalls without a server: %d %q", code, errOut)
	}
	if _, errOut, code := call("run", "--configs", "turbo"); code != 2 || !strings.Contains(errOut, "no config turbo") {
		t.Errorf("an unknown config: %d %q", code, errOut)
	}
	if _, errOut, code := call("run", "--only", "nope"); code != 2 || !strings.Contains(errOut, "no task nope") {
		t.Errorf("an unknown task: %d %q", code, errOut)
	}
	if _, _, code := call("run", "-h"); code != 0 {
		t.Errorf("help of a command: %d", code)
	}
}

func TestSummary(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(eval.Record{Task: "py-pagination", Config: "kit", Run: 1, Pass: true, WallMS: 4000})
	os.WriteFile(filepath.Join(dir, eval.ResultsFile), append(b, '\n'), 0o644)
	out, _, code := call("summary", dir)
	if code != 0 || !strings.Contains(out, "1/1 (100%)") {
		t.Errorf("%d %q", code, out)
	}
	if _, errOut, code := call("summary"); code != 2 || !strings.Contains(errOut, "name the output folder") {
		t.Errorf("summary without a folder: %d %q", code, errOut)
	}
}

func TestSelftestOneTask(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 on this computer")
	}
	args := []string{"selftest", "--only", "py-pagination"}
	if !eval.Confinable() {
		args = append(args, "--unconfined-checks")
	}
	out, errOut, code := call(args...)
	if code != 0 || !strings.Contains(out, "ok   py-pagination") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
}
