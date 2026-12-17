package eval

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// checkTimeout bounds one check. The slowest check, perf-dedupe, stops
// itself after 5 seconds.
const checkTimeout = 3 * time.Minute

// WriteFiles writes files into dir, making folders as needed. A file whose
// name ends in .sh can be run.
func WriteFiles(dir string, files map[string][]byte) error {
	for name, data := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(file, data, mode); err != nil {
			return err
		}
		// WriteFile keeps the mode of a file that exists.
		if err := os.Chmod(file, mode); err != nil {
			return err
		}
	}
	return nil
}

// Prepare fills dir with the task's folder and runs its setup. With solved
// it then writes the reference solution and runs its command, as the
// self-test does.
func Prepare(ctx context.Context, dir string, t Task, solved bool) error {
	if err := WriteFiles(dir, t.Files); err != nil {
		return err
	}
	if t.Setup != "" {
		if err := shell(ctx, dir, t.Setup); err != nil {
			return fmt.Errorf("setup: %w", err)
		}
	}
	if !solved {
		return nil
	}
	if err := WriteFiles(dir, t.Solution); err != nil {
		return err
	}
	if t.Solve != "" {
		if err := shell(ctx, dir, t.Solve); err != nil {
			return fmt.Errorf("solve: %w", err)
		}
	}
	return nil
}

// shell runs a task's own script in dir. git is kept from the user's own
// configuration, which may sign commits or run hooks.
func shell(ctx context.Context, dir, script string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, lastLine(string(out)))
	}
	return nil
}

// Outcome is what a check said.
type Outcome struct {
	Pass   bool
	Reason string
}

// Checker runs checks on this computer.
//
// A check imports and runs what the agent wrote, so on macOS it runs under
// sandbox-exec: no network, no way to reach other programs' services or to
// signal other processes, and writes only to the project folder and the
// check's own. Elsewhere there is no such confinement, and the runner asks
// for Unconfined to be set on purpose.
type Checker struct {
	// Unconfined runs checks without sandbox-exec.
	Unconfined bool
}

// confineProfile is the sandbox-exec profile of a check. WS and CHECK are
// the only folders it may write; /dev is for /dev/null and the terminal.
const confineProfile = `(version 1)
(allow default)
(deny network*)
(deny mach-lookup)
(deny signal (target others))
(deny file-write*)
(allow file-write* (subpath (param "WS")) (subpath (param "CHECK")) (subpath "/dev"))
`

// Confinable reports whether checks can be confined on this computer.
func Confinable() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := os.Stat("/usr/bin/sandbox-exec")
	return err == nil
}

// Check runs t's check against project, the folder as the agent left it.
// The check's files are written to checkDir, which must be outside project
// and is the check's own scratch space.
func (c Checker) Check(ctx context.Context, t Task, project, checkDir string) Outcome {
	out, err := c.check(ctx, t, project, checkDir)
	if err != nil {
		return Outcome{Reason: "harness: " + err.Error()}
	}
	return out
}

func (c Checker) check(ctx context.Context, t Task, project, checkDir string) (Outcome, error) {
	if err := os.MkdirAll(filepath.Join(checkDir, "tmp"), 0o700); err != nil {
		return Outcome{}, err
	}
	files := map[string][]byte{"check.py": []byte(t.Check)}
	for name, data := range t.CheckFiles {
		files[name] = data
	}
	if err := WriteFiles(checkDir, files); err != nil {
		return Outcome{}, err
	}
	// sandbox-exec compares real paths: /tmp is /private/tmp on macOS.
	ws, err := filepath.EvalSymlinks(project)
	if err != nil {
		return Outcome{}, err
	}
	own, err := filepath.EvalSymlinks(checkDir)
	if err != nil {
		return Outcome{}, err
	}
	argv := []string{"python3", filepath.Join(own, "check.py")}
	if !c.Unconfined {
		if !Confinable() {
			return Outcome{}, errors.New("checks cannot be confined on this computer (no sandbox-exec); run them unconfined only on purpose")
		}
		argv = append([]string{"/usr/bin/sandbox-exec", "-p", confineProfile, "-D", "WS=" + ws, "-D", "CHECK=" + own}, argv...)
	}

	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = ws
	cmd.Env = append(os.Environ(), "CHECK_DIR="+own, "TMPDIR="+filepath.Join(own, "tmp"), "PYTHONDONTWRITEBYTECODE=1")
	// A check may start programs of its own: on a timeout, all of them end.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	reason := lastLine(output.String())
	var exit *exec.ExitError
	switch {
	case err == nil:
		return Outcome{Pass: true, Reason: reason}, nil
	case ctx.Err() != nil:
		return Outcome{Reason: fmt.Sprintf("the check ran for more than %s", checkTimeout)}, nil
	case errors.As(err, &exit):
		if reason == "" {
			reason = fmt.Sprintf("the check exited with %d and said nothing", exit.ExitCode())
		}
		return Outcome{Reason: reason}, nil
	default:
		return Outcome{}, err
	}
}

// lastLine is the last line of text that is not blank.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

// SelfResult is the self-test's verdict on one task.
type SelfResult struct {
	Task string
	// Untouched and Solved are the check's outcomes on the task's folder
	// as given and with the reference solution.
	Untouched, Solved Outcome
	// Skipped says why the task was not tried.
	Skipped string
}

// Good reports whether the check tells the two folders apart.
func (r SelfResult) Good() bool { return r.Skipped == "" && r.Solved.Pass && !r.Untouched.Pass }

// SelfTest proves, on this computer and without a sandbox or a model, that
// each task's check fails the untouched folder and passes the reference
// solution. scratch is a folder for the work; what is made in it is
// removed.
func SelfTest(ctx context.Context, tasks []Task, c Checker, scratch string) []SelfResult {
	var out []SelfResult
	for _, t := range tasks {
		r := SelfResult{Task: t.ID}
		switch {
		case len(t.Solution) == 0 && t.Solve == "":
			r.Skipped = "no reference solution"
		case MissingPrograms(t) != "":
			r.Skipped = MissingPrograms(t)
		default:
			r.Untouched = selfCheck(ctx, t, c, scratch, false)
			r.Solved = selfCheck(ctx, t, c, scratch, true)
		}
		out = append(out, r)
	}
	return out
}

func selfCheck(ctx context.Context, t Task, c Checker, scratch string, solved bool) Outcome {
	dir, err := os.MkdirTemp(scratch, t.ID+"-")
	if err != nil {
		return Outcome{Reason: "harness: " + err.Error()}
	}
	defer os.RemoveAll(dir)
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0o755); err != nil {
		return Outcome{Reason: "harness: " + err.Error()}
	}
	if err := Prepare(ctx, project, t, solved); err != nil {
		return Outcome{Reason: "harness: " + err.Error()}
	}
	return c.Check(ctx, t, project, filepath.Join(dir, "check"))
}

// MissingPrograms names the programs t's check needs that this computer
// lacks, as a reason to skip it, or returns "".
func MissingPrograms(t Task) string {
	var missing []string
	for _, p := range append([]string{"python3"}, t.Needs...) {
		if _, err := exec.LookPath(p); err != nil {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return "this computer has no " + strings.Join(missing, ", ") + " for the check"
}
