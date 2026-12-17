package daemon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
)

// Leftovers are what earlier runs left behind and nothing owns: a sandbox
// folder a crash left half made, a workspace half copied out, a sandbox
// whose record cannot be read, the folder of a model server whose provider
// is gone, and a virtual machine whose supervisor died.
//
// Whether something is owned is decided as everywhere else: by its lock. A
// sandbox folder whose lock is held belongs to a live supervisor, however
// odd it looks, and is never listed. A process is listed only when the
// files it has open place it in a sandbox of this state directory, and that
// sandbox's lock is free; a process whose files are elsewhere is never
// touched, whatever its name.
//
// A leftover's identifier says what it is and where, so that removing one
// lists the leftovers again and removes only what is still on that list.

// Kinds of leftovers.
const (
	leftoverHalfMade   = "half_made_sandbox"
	leftoverCollecting = "collecting_folder"
	leftoverUnreadable = "unreadable_sandbox"
	leftoverModel      = "model_folder"
	leftoverScratch    = "scratch_folder"
	leftoverVM         = "vm_process"
)

// vmPrograms are the names of the programs that run a sandbox's machine.
var vmPrograms = map[string]bool{"gondolind": true, "gondolin-krun-runner": true}

var plainName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// leftover is one entry with what removing it takes.
type leftover struct {
	api.Leftover
	dir string // the folder to remove, or empty for a process
}

func (d *Daemon) leftovers() []api.Leftover {
	out := []api.Leftover{}
	for _, l := range d.findLeftovers() {
		out = append(out, l.Leftover)
	}
	return out
}

func (d *Daemon) findLeftovers() []leftover {
	var out []leftover
	addDir := func(id, kind, detail, dir string) {
		out = append(out, leftover{Leftover: api.Leftover{ID: id, Kind: kind, Detail: detail, Path: dir, Bytes: du(dir)}, dir: dir})
	}

	entries, _ := os.ReadDir(d.layout.Sandboxes())
	for _, e := range entries {
		name := e.Name()
		dir := filepath.Join(d.layout.Sandboxes(), name)
		if !e.IsDir() {
			continue
		}
		if id, ok := strings.CutPrefix(name, ".new-"); ok {
			// Being built right now, if its lock is held.
			if statedir.ValidID(id) && !flock.Held(filepath.Join(dir, store.LockFile)) {
				addDir("new-"+id, leftoverHalfMade, "a sandbox that was never finished being made", dir)
			}
			continue
		}
		if !statedir.ValidID(name) || flock.Held(filepath.Join(dir, store.LockFile)) {
			continue
		}
		if meta, err := store.ReadMeta(dir); err != nil || meta.ID != name {
			addDir("sandbox-"+name, leftoverUnreadable, "a sandbox whose record cannot be read; it cannot be started again", dir)
			continue
		}
		inner, _ := os.ReadDir(dir)
		for _, f := range inner {
			base, ok := strings.CutSuffix(f.Name(), ".collecting")
			if ok && f.IsDir() && plainName.MatchString(base) {
				addDir("collecting-"+name+"-"+base, leftoverCollecting, "a copy of sandbox "+name+"'s "+base+" that was cut off", filepath.Join(dir, f.Name()))
			}
		}
	}

	// A scratch folder whose sandbox was removed. It holds what the agent
	// made, so it is only listed, and removed when the user says so. One
	// made a moment ago may belong to a sandbox still being made.
	inUse := map[string]bool{}
	for _, e := range entries {
		if spec, err := store.ReadSpec(filepath.Join(d.layout.Sandboxes(), e.Name())); err == nil {
			inUse[spec.Workspace.Source] = true
		}
	}
	scratch, _ := os.ReadDir(d.layout.Scratch())
	for _, e := range scratch {
		dir := filepath.Join(d.layout.Scratch(), e.Name())
		info, err := e.Info()
		if !e.IsDir() || !plainName.MatchString(e.Name()) || inUse[dir] || err != nil || time.Since(info.ModTime()) < 2*time.Minute {
			continue
		}
		if real, err := filepath.EvalSymlinks(dir); err == nil && inUse[real] {
			continue
		}
		addDir("scratch-"+e.Name(), leftoverScratch, "the folder of a sandbox started without one, which was removed; what its agent made is in it", dir)
	}

	// A model server's folder holds only its lock, record and output. Once
	// its provider is gone and nothing runs, nothing will read it again.
	// When the configuration cannot be read, no provider is known to be
	// gone, so none is listed.
	if providers, err := provider.All(d.layout.ConfigFile()); err == nil {
		models, _ := os.ReadDir(d.layout.Models())
		for _, e := range models {
			name := e.Name()
			if !e.IsDir() || !provider.ValidName(name) {
				continue
			}
			if _, ok := provider.Find(providers, name); ok || d.models.Busy(name) {
				continue
			}
			addDir("model-"+name, leftoverModel, "the model server folder of "+name+", a provider that no longer exists", filepath.Join(d.layout.Models(), name))
		}
	}

	for _, p := range d.orphanVMs() {
		out = append(out, leftover{Leftover: api.Leftover{
			ID: "process-" + strconv.Itoa(p.pid), Kind: leftoverVM, PID: p.pid,
			Detail: fmt.Sprintf("%s of sandbox %s still runs, but the sandbox has no supervisor", p.program, p.sandbox),
			Path:   p.exe,
		}})
	}
	return out
}

func (d *Daemon) handleRemoveLeftover(w http.ResponseWriter, id string) {
	switch err := d.removeLeftover(id); {
	case errors.Is(err, errNoLeftover):
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such leftover; see: groundstop doctor")
	case err != nil:
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
	default:
		writeJSON(w, http.StatusOK, api.Removed{ID: id, Removed: true})
	}
}

var errNoLeftover = errors.New("no such leftover")

// removeLeftover lists the leftovers again and removes the one with id, if
// it is still one.
func (d *Daemon) removeLeftover(id string) error {
	for _, l := range d.findLeftovers() {
		if l.ID != id {
			continue
		}
		if l.dir == "" {
			if err := stopProcess(l.PID); err != nil {
				return err
			}
			d.log.Info("leftover process stopped", "pid", l.PID)
			return nil
		}
		// What is removed is inside this state directory, and a folder of
		// its own, never a link that leads elsewhere.
		rel, err := filepath.Rel(d.layout.Root, l.dir)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("%s is not inside the state directory; nothing was removed", l.dir)
		}
		if fi, err := os.Lstat(l.dir); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s is not a folder; nothing was removed", l.dir)
		}
		if err := os.RemoveAll(l.dir); err != nil {
			return err
		}
		d.log.Info("leftover removed", "path", l.dir)
		return nil
	}
	return errNoLeftover
}

// stopProcess ends a process: first politely, then not.
func stopProcess(pid int) error {
	if pid <= 1 {
		return fmt.Errorf("refusing to signal process %d", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return nil
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return nil
		}
	}
	return fmt.Errorf("process %d did not stop", pid)
}

// du is the space a folder takes on disk.
func du(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
			size := fi.Size()
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int64(st.Blocks)*512 < size {
				size = int64(st.Blocks) * 512
			}
			total += size
		}
		return nil
	})
	return total
}

// orphanVM is a machine process whose sandbox has no supervisor.
type orphanVM struct {
	pid          int
	program, exe string
	sandbox      string
}

// orphanVMs finds the machine processes of this state directory's
// sandboxes that no supervisor owns.
func (d *Daemon) orphanVMs() []orphanVM {
	programs := map[string]bool{}
	if cfg, err := hostconfig.Load(d.layout.ConfigFile()); err == nil {
		for _, p := range []string{cfg.Gondolin.Gondolind, cfg.Gondolin.KrunRunner} {
			if p != "" {
				programs[p] = true
			}
		}
	}
	// The state directory as the system names it in a process's open
	// files: with every link resolved (/tmp is /private/tmp on macOS).
	roots := []string{d.layout.Sandboxes()}
	if real, err := filepath.EvalSymlinks(d.layout.Sandboxes()); err == nil && real != roots[0] {
		roots = append(roots, real)
	}

	var out []orphanVM
	for _, p := range listProcesses() {
		if p.pid <= 1 || p.pid == os.Getpid() || !(vmPrograms[filepath.Base(p.exe)] || programs[p.exe]) {
			continue
		}
		sandboxes := map[string]bool{}
		for _, path := range openPaths(p.pid) {
			for _, root := range roots {
				rel, ok := strings.CutPrefix(path, root+string(filepath.Separator))
				if !ok {
					continue
				}
				id, _, _ := strings.Cut(rel, string(filepath.Separator))
				if statedir.ValidID(id) {
					sandboxes[id] = true
				}
			}
		}
		// Nothing of this state directory: not ours to judge. Two
		// sandboxes at once: not a machine Groundstop made.
		if len(sandboxes) != 1 {
			continue
		}
		id := sortedKeys(sandboxes)[0]
		if flock.Held(filepath.Join(d.layout.Sandbox(id), store.LockFile)) {
			continue // its supervisor lives
		}
		out = append(out, orphanVM{pid: p.pid, program: filepath.Base(p.exe), exe: p.exe, sandbox: id})
	}
	return out
}

type process struct {
	pid int
	exe string
}

// listProcesses lists this user's processes and the program each runs,
// from ps, which macOS and Linux both have.
func listProcesses() []process {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-x", "-o", "pid=", "-o", "uid=", "-o", "command=").Output()
	if err != nil {
		return nil
	}
	uid := os.Getuid()
	var list []process
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		owner, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || owner != uid {
			continue
		}
		list = append(list, process{pid: pid, exe: f[2]})
	}
	return list
}

// openPaths lists the files and the working folder a process has open.
func openPaths(pid int) []string {
	if runtime.GOOS == "linux" {
		var paths []string
		if cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil {
			paths = append(paths, cwd)
		}
		fds, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
		for _, fd := range fds {
			if target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name())); err == nil {
				paths = append(paths, target)
			}
		}
		return paths
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-n", "-P", "-p", strconv.Itoa(pid), "-Fn").Output()
	if len(out) == 0 && err != nil {
		return nil
	}
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if path, ok := strings.CutPrefix(line, "n"); ok && filepath.IsAbs(path) {
			paths = append(paths, path)
		}
	}
	return paths
}
