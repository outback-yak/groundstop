package eval

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSuiteLoads(t *testing.T) {
	tasks, err := Tasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 20 {
		t.Errorf("the suite has %d tasks, want 20", len(tasks))
	}
	for _, task := range tasks {
		if task.Title == "" || task.Prompt == "" || !strings.HasPrefix(task.Check, checkHead) {
			t.Errorf("%s is incomplete: %+v", task.ID, task)
		}
		if len(task.Files) == 0 && task.Setup == "" {
			t.Errorf("%s gives the agent nothing to work on", task.ID)
		}
		if len(task.Solution) == 0 && task.Solve == "" {
			t.Errorf("%s has no reference solution", task.ID)
		}
	}
}

func TestLoadTasks(t *testing.T) {
	fsys := fstest.MapFS{
		"b/task.json":        {Data: []byte(`{"title": "B", "prompt": "do b", "needs": ["node"], "originals": ["data.csv"]}`)},
		"b/files/data.csv":   {Data: []byte("a,b\n")},
		"b/files/sub/run.sh": {Data: []byte("echo hi\n")},
		"b/check.py":         {Data: []byte("ok()\n")},
		"b/check/hidden.txt": {Data: []byte("secret")},
		"b/solution/x.py":    {Data: []byte("x = 1\n")},
		"b/solve.sh":         {Data: []byte("python3 x.py\n")},
		"a/task.json":        {Data: []byte(`{"title": "A", "prompt": "do a"}`)},
		"a/setup.sh":         {Data: []byte("git init -q .\n")},
		"a/check.py":         {Data: []byte("fail('no')\n")},
		"README":             {Data: []byte("not a task")},
	}
	tasks, err := LoadTasks(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(IDs(tasks), ","); got != "a,b" {
		t.Fatalf("tasks %s", got)
	}
	a, b := tasks[0], tasks[1]
	if len(a.Files) != 0 || a.Setup != "git init -q .\n" || a.Solve != "" || len(a.Solution) != 0 {
		t.Errorf("a: %+v", a)
	}
	if string(b.Files["sub/run.sh"]) != "echo hi\n" || b.Solve != "python3 x.py\n" || string(b.Solution["x.py"]) != "x = 1\n" {
		t.Errorf("b's files: %+v", b)
	}
	if b.Check != checkHead+"ok()\n" {
		t.Errorf("b's check: %q", b.Check)
	}
	if string(b.CheckFiles["hidden.txt"]) != "secret" || string(b.CheckFiles["data.csv"]) != "a,b\n" {
		t.Errorf("b's check files: %v", b.CheckFiles)
	}
	if len(b.Needs) != 1 || b.Needs[0] != "node" {
		t.Errorf("b needs %v", b.Needs)
	}

	for name, broken := range map[string]fstest.MapFS{
		"no prompt":       {"x/task.json": {Data: []byte(`{"title": "X"}`)}, "x/check.py": {Data: []byte("ok()")}},
		"no check":        {"x/task.json": {Data: []byte(`{"prompt": "p"}`)}},
		"unknown origin":  {"x/task.json": {Data: []byte(`{"prompt": "p", "originals": ["gone.txt"]}`)}, "x/check.py": {Data: []byte("ok()")}},
		"not JSON":        {"x/task.json": {Data: []byte(`prompt = "p"`)}, "x/check.py": {Data: []byte("ok()")}},
		"no tasks at all": {"README": {Data: []byte("x")}},
	} {
		if _, err := LoadTasks(broken); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestSelect(t *testing.T) {
	tasks := []Task{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	all, err := Select(tasks, nil)
	if err != nil || len(all) != 3 {
		t.Fatalf("no filter: %v %v", IDs(all), err)
	}
	some, err := Select(tasks, []string{"c", "a"})
	if err != nil || strings.Join(IDs(some), ",") != "a,c" {
		t.Errorf("filter keeps the suite's order: %v %v", IDs(some), err)
	}
	if _, err := Select(tasks, []string{"a", "nope"}); err == nil || !strings.Contains(err.Error(), "no task nope") {
		t.Errorf("an unknown task: %v", err)
	}
}

// Every check must fail the untouched folder and pass the reference
// solution, or it proves nothing about an agent.
func TestSelfTest(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every check twice")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 on this computer")
	}
	tasks, err := Tasks()
	if err != nil {
		t.Fatal(err)
	}
	c := Checker{Unconfined: !Confinable()}
	for _, r := range SelfTest(context.Background(), tasks, c, t.TempDir()) {
		switch {
		case r.Skipped != "":
			t.Logf("%s skipped: %s", r.Task, r.Skipped)
		case !r.Solved.Pass:
			t.Errorf("%s: the reference solution fails: %s", r.Task, r.Solved.Reason)
		case r.Untouched.Pass:
			t.Errorf("%s: the untouched folder passes: %s", r.Task, r.Untouched.Reason)
		}
	}
}

// A check runs in the project folder, sees its own files, and on macOS can
// neither write outside its two folders nor reach the network.
func TestCheckIsConfined(t *testing.T) {
	if !Confinable() {
		t.Skip("no sandbox-exec on this computer")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 on this computer")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir() + "/outside.txt"
	task := Task{ID: "probe", CheckFiles: map[string][]byte{"hidden.txt": []byte("h")}, Check: checkHead + `
import socket
if open(os.path.join(CHECK_DIR, "hidden.txt")).read() != "h": fail("no hidden file")
if open("given.txt").read() != "g": fail("not in the project folder")
open("made.txt", "w").write("m")
try:
    open(` + pyQuote(outside) + `, "w").write("x"); fail("wrote outside")
except PermissionError: pass
try:
    open(` + pyQuote(home+"/.groundstop-eval-probe") + `, "w").write("x"); fail("wrote to the home folder")
except PermissionError: pass
try:
    socket.create_connection(("127.0.0.1", 9), timeout=2); fail("reached the network")
except PermissionError: pass
except OSError as e:
    if e.errno not in (1, 13): fail("the network answered: " + str(e))
ok("confined")
`}
	dir := t.TempDir()
	project := dir + "/project"
	os.Mkdir(project, 0o755)
	os.WriteFile(project+"/given.txt", []byte("g"), 0o644)
	out := Checker{}.Check(context.Background(), task, project, dir+"/check")
	if !out.Pass || out.Reason != "PASS: confined" {
		t.Fatalf("%+v", out)
	}
	if b, _ := os.ReadFile(project + "/made.txt"); string(b) != "m" {
		t.Error("the check could not write its project folder")
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("the check wrote outside its folders")
	}
}

func pyQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

func TestCheckReportsLastLineAndTimeouts(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 on this computer")
	}
	c := Checker{Unconfined: !Confinable()}
	dir := t.TempDir()
	os.Mkdir(dir+"/p", 0o755)
	failing := Task{Check: checkHead + "print('noise')\nfail('the reason')\n"}
	if out := c.Check(context.Background(), failing, dir+"/p", dir+"/c1"); out.Pass || out.Reason != "FAIL: the reason" {
		t.Errorf("failing check: %+v", out)
	}
	crashing := Task{Check: checkHead + "raise KeyError('k')\n"}
	if out := c.Check(context.Background(), crashing, dir+"/p", dir+"/c2"); out.Pass || !strings.Contains(out.Reason, "KeyError") {
		t.Errorf("crashing check: %+v", out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out := c.Check(ctx, Task{Check: checkHead + "ok()\n"}, dir+"/p", dir+"/c3"); out.Pass {
		t.Errorf("a cancelled check passed: %+v", out)
	}
}
