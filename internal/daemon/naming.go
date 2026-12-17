package daemon

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// Names of sandboxes (SPEC 8.1). A sandbox file rarely names its sandbox,
// and a folder's name is the same for every sandbox of a project, so a
// sandbox without a name is named after the first words of its task, or of
// the user's first message when it was started without one, and then, as
// the [naming] table of config.toml says, by its own model (naming_model.go).
// The user can rename a sandbox; a name the user or the sandbox file gave
// is never replaced.
//
// The name and where it came from are kept in name.json, which only the
// daemon writes. The sandbox.named event goes into the event log through
// whoever is its writer at the moment: the supervisor while it lives, or
// the daemon holding the sandbox's lock.

// namingMode is the [naming] mode of config.toml, read when it is needed so
// that a change applies to the next sandbox. A config.toml that does not
// read gives the default, as the doctor reports.
func (d *Daemon) namingMode() string {
	cfg, err := hostconfig.Load(d.layout.ConfigFile())
	if err != nil {
		return hostconfig.Defaults().Naming.Mode
	}
	return cfg.Naming.Mode
}

// initialName is the name a new sandbox starts with. fileName is the
// sandbox file's own name, before the folder's was put in its place;
// folder is the folder's name as a label; mode is the [naming] mode.
func initialName(fileName, folder, task, mode string) store.Name {
	n := store.Name{V: 1, Name: fileName, Source: store.NameFromFile, Set: store.Now()}
	if fileName != "" {
		return n
	}
	n.Name, n.Source, n.Basis = folder, store.NameFromDefault, store.BasisFolder
	if strings.TrimSpace(task) != "" {
		// A task is the agent's first message, so a later message never
		// renames the sandbox, even when the task has no words to use.
		n.Basis = store.BasisTask
		if words := scratchWords(task); words != "" && mode != hostconfig.NamingFolder {
			n.Name = words
		}
	}
	return n
}

// sandboxName reads a sandbox's name and its source. A sandbox made before
// name.json was written for every sandbox has only spec.json: its name is
// the folder's when it equals it, and the sandbox file's otherwise.
func sandboxName(dir string, spec *sandboxfile.File) (name, source string) {
	if n, err := store.ReadName(dir); err == nil && n.Name != "" {
		return n.Name, n.Source
	}
	if spec == nil {
		return "", ""
	}
	if spec.Name == sandboxfile.Label(filepath.Base(spec.Workspace.Source)) {
		return spec.Name, store.NameFromDefault
	}
	return spec.Name, store.NameFromFile
}

// nameFromMessage names a sandbox after the user's first message when it
// was started without a task and so still has its folder's name.
func (d *Daemon) nameFromMessage(id, text string) {
	d.nameMu.Lock()
	defer d.nameMu.Unlock()
	dir := d.layout.Sandbox(id)
	n, err := store.ReadName(dir)
	if err != nil || n.Source != store.NameFromDefault || n.Basis != store.BasisFolder {
		return
	}
	mode := d.namingMode()
	words := scratchWords(text)
	if mode == hostconfig.NamingFolder {
		words = ""
	}
	n.Basis, n.Set = store.BasisMessage, store.Now()
	if words != "" {
		n.Name = words
	}
	if err := store.WriteName(dir, n); err != nil {
		d.log.Warn("name a sandbox after its first message", "sandbox", id, "err", err)
		return
	}
	if words != "" {
		d.recordNamed(id, n, nil)
	}
	if mode == hostconfig.NamingModel {
		go d.generateName(id, text)
	}
}

func (d *Daemon) registerNaming() {
	d.sandboxRoutes["name"] = func(w http.ResponseWriter, r *http.Request, id string, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if method(w, r, http.MethodPost) {
			d.handleRename(w, r, id)
		}
	}
}

// handleRename gives a sandbox a name of the user's own:
// POST /v1/sandboxes/{id}/name. A sandbox can be renamed whether its
// machine is on or off.
func (d *Daemon) handleRename(w http.ResponseWriter, r *http.Request, id string) {
	var req api.NameRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if !decodeBody(w, r, &req, false) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, api.CodeInvalidName, "a sandbox's name cannot be empty")
		return
	}
	if err := sandboxfile.CheckName(name); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeInvalidName, err.Error())
		return
	}
	dir := d.layout.Sandbox(id)
	if _, err := store.ReadMeta(dir); err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}

	d.nameMu.Lock()
	spec, _ := store.ReadSpec(dir)
	cur, source := sandboxName(dir, spec)
	if cur != name || source != store.NameFromUser {
		n := store.Name{V: 1, Name: name, Source: store.NameFromUser, Set: store.Now()}
		if err := store.WriteName(dir, n); err != nil {
			d.nameMu.Unlock()
			writeError(w, http.StatusInternalServerError, api.CodeInternal, "keep the name: "+err.Error())
			return
		}
		d.recordNamed(id, n, nil)
	}
	d.nameMu.Unlock()
	d.answerSandbox(w, id)
}

// recordNamed writes a sandbox.named event, after the model.call event of
// call when it is not nil; a name that is empty writes only the call.
// name.json is already written and is what counts, so a failure here is
// logged and not returned.
func (d *Daemon) recordNamed(id string, n store.Name, call map[string]any) {
	dir := d.layout.Sandbox(id)
	// A supervisor that is starting or stopping has neither its socket nor
	// its lock free for a moment; try again until one of them answers.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := supervisor.NewClient(dir, controlTimeout).RecordName(n.Name, n.Source, call)
		if err == nil {
			return
		}
		if !errors.Is(err, supervisor.ErrNoSupervisor) && !errors.Is(err, supervisor.ErrStopping) {
			d.log.Warn("record a sandbox's new name", "sandbox", id, "err", err)
			return
		}
		done, err := d.recordNamedLocked(dir, id, n, call)
		if err != nil {
			d.log.Warn("record a sandbox's new name", "sandbox", id, "err", err)
			return
		}
		if done {
			return
		}
		if time.Now().After(deadline) {
			d.log.Warn("record a sandbox's new name: the sandbox is starting or stopping", "sandbox", id)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// recordNamedLocked writes the event into the log of a sandbox that has no
// supervisor. It reports false when the sandbox's lock is held, by a
// supervisor that is starting or stopping.
func (d *Daemon) recordNamedLocked(dir, id string, n store.Name, call map[string]any) (bool, error) {
	lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
	if errors.Is(err, flock.ErrLocked) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	log, err := event.Open(dir, id, event.Options{MaxBytes: d.opt.EventLogBytes})
	if err != nil {
		return false, err
	}
	if call != nil {
		_, err = log.Append(event.TypeModelCall, call, nil)
	}
	if err == nil && n.Name != "" {
		_, err = log.Append(event.TypeSandboxNamed, supervisor.NamedEvent(n.Name, n.Source), nil)
	}
	seq := log.Seq()
	log.Close()
	if err != nil {
		return false, err
	}
	st, err := store.ReadState(dir)
	if err != nil {
		return true, nil // the event is written; a sandbox without state.json has nothing to update
	}
	if seq > st.LastSeq {
		st.LastSeq, st.Updated = seq, store.Now()
		return true, store.WriteState(dir, st)
	}
	return true, nil
}
