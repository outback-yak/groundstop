// Package eval is Groundstop's evaluation suite: small, realistic tasks
// given to an agent in a sealed sandbox, each graded by a hidden check. It
// drives a running daemon only through its API (package client), so it
// measures the product as a user gets it.
//
// The tasks are data, in the folder tasks/ of this package, one folder per
// task:
//
//	task.json   title, prompt, and optionally "needs" (programs the check
//	            needs on this computer besides python3) and "originals"
//	            (task files the check gets an untouched copy of)
//	files/      the folder the agent gets
//	setup.sh    optional: run in that folder before the sandbox starts
//	            (git history, databases); what it makes is copied in too
//	check.py    the check, run on this computer in the project folder after
//	            the agent's change set is applied to it. CHECK_DIR names its
//	            own folder. Exit 0 passes; the last line printed is the reason
//	check/      extra files for the check (hidden data, mutants)
//	solution/   files that solve the task, and solve.sh, a command that
//	            does: used only by the self-test, which proves each check
//	            fails the untouched folder and passes a right answer
//
// The agent never sees the check: it exists only on this computer, and only
// after the agent has finished.
package eval

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:embed all:tasks
var embedded embed.FS

// Task is one task of the suite.
type Task struct {
	ID     string
	Title  string
	Prompt string
	// Needs names programs the check runs besides python3, such as node
	// and git. A task whose program is missing on this computer is skipped.
	Needs []string
	// Files is the folder the agent gets, by relative path.
	Files map[string][]byte
	// Setup is a shell script run in the project folder before the
	// sandbox starts, or empty.
	Setup string
	// Check is the whole check script: the common head and the task's own
	// lines.
	Check string
	// CheckFiles go into the check's folder beside check.py.
	CheckFiles map[string][]byte
	// Solution and Solve solve the task, for the self-test.
	Solution map[string][]byte
	Solve    string
}

// checkHead starts every check: the helpers its lines use.
const checkHead = `import json, os, subprocess, sys
CHECK_DIR = os.environ.get("CHECK_DIR", os.path.dirname(os.path.abspath(__file__)))
WS = __import__("pathlib").Path.cwd().as_uri()  # the folder under check, for node imports
sys.path.insert(0, os.getcwd())
def fail(msg):
    print("FAIL: " + msg); sys.exit(1)
def ok(msg="passed"):
    print("PASS: " + msg); sys.exit(0)
def run(cmd, **kw):
    return subprocess.run(cmd, shell=True, capture_output=True, text=True, timeout=kw.pop("timeout", 60), **kw)
`

// Tasks returns the suite's tasks, ordered by identifier.
func Tasks() ([]Task, error) {
	sub, err := fs.Sub(embedded, "tasks")
	if err != nil {
		return nil, err
	}
	return LoadTasks(sub)
}

type taskMeta struct {
	Title     string   `json:"title"`
	Prompt    string   `json:"prompt"`
	Needs     []string `json:"needs"`
	Originals []string `json:"originals"`
}

// LoadTasks reads tasks from fsys, one folder per task, in the layout the
// package documentation describes.
func LoadTasks(fsys fs.FS) ([]Task, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var tasks []Task
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t, err := loadTask(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("task %s: %w", e.Name(), err)
		}
		tasks = append(tasks, t)
	}
	if len(tasks) == 0 {
		return nil, errors.New("no tasks found")
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return tasks, nil
}

func loadTask(fsys fs.FS, id string) (Task, error) {
	t := Task{ID: id}
	raw, err := fs.ReadFile(fsys, path.Join(id, "task.json"))
	if err != nil {
		return t, err
	}
	var meta taskMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return t, fmt.Errorf("task.json: %w", err)
	}
	if strings.TrimSpace(meta.Prompt) == "" {
		return t, errors.New("task.json has no prompt")
	}
	t.Title, t.Prompt, t.Needs = meta.Title, meta.Prompt, meta.Needs

	if t.Files, err = readTree(fsys, path.Join(id, "files")); err != nil {
		return t, err
	}
	if t.Solution, err = readTree(fsys, path.Join(id, "solution")); err != nil {
		return t, err
	}
	if t.CheckFiles, err = readTree(fsys, path.Join(id, "check")); err != nil {
		return t, err
	}
	for _, name := range meta.Originals {
		data, ok := t.Files[name]
		if !ok {
			return t, fmt.Errorf("original %q is not one of the task's files", name)
		}
		t.CheckFiles[name] = data
	}
	if t.Setup, err = readOptional(fsys, path.Join(id, "setup.sh")); err != nil {
		return t, err
	}
	if t.Solve, err = readOptional(fsys, path.Join(id, "solve.sh")); err != nil {
		return t, err
	}
	check, err := fs.ReadFile(fsys, path.Join(id, "check.py"))
	if err != nil {
		return t, err
	}
	t.Check = checkHead + string(check)
	if _, clash := t.CheckFiles["check.py"]; clash {
		return t, errors.New("a check file may not be called check.py")
	}
	return t, nil
}

// readTree returns every file under dir by its path relative to dir. A
// folder that does not exist is an empty tree.
func readTree(fsys fs.FS, dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == dir {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		out[strings.TrimPrefix(p, dir+"/")] = data
		return nil
	})
	return out, err
}

func readOptional(fsys fs.FS, name string) (string, error) {
	data, err := fs.ReadFile(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}

// Select returns the tasks named in only, in the suite's order, or all of
// them when only is empty. A name that is no task is an error.
func Select(tasks []Task, only []string) ([]Task, error) {
	if len(only) == 0 {
		return tasks, nil
	}
	want := map[string]bool{}
	for _, id := range only {
		want[id] = true
	}
	var out []Task
	for _, t := range tasks {
		if want[t.ID] {
			out = append(out, t)
			delete(want, t.ID)
		}
	}
	if len(want) > 0 {
		var missing []string
		for id := range want {
			missing = append(missing, id)
		}
		sort.Strings(missing)
		return nil, fmt.Errorf("no task %s; tasks: %s", strings.Join(missing, ", "), strings.Join(IDs(tasks), ", "))
	}
	return out, nil
}

// IDs returns the identifiers of tasks.
func IDs(tasks []Task) []string {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	return ids
}
