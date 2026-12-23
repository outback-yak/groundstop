package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
	"github.com/outback-yak/groundstop/internal/version"
	"github.com/outback-yak/groundstop/internal/workspace"
)

// maxBody is the largest request body the daemon reads, and maxMessageBody
// the largest for a message to an agent, which may carry images: eight of
// five megabytes each, written in base64.
const (
	maxBody        = 2 << 20
	maxMessageBody = 56 << 20
)

// handler routes every request. The standard library's pattern router with
// methods and wildcards needs a newer Go than this module requires, so the
// few routes are matched by hand.
func (d *Daemon) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				d.log.Error("request handler failed", "path", r.URL.Path, "panic", fmt.Sprint(p))
				writeError(w, http.StatusInternalServerError, api.CodeInternal, "internal error")
			}
		}()
		limit := int64(maxBody)
		if strings.HasSuffix(r.URL.Path, "/messages") {
			limit = maxMessageBody
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		path := r.URL.Path
		prefix := "/" + version.API

		// GET /version is named without the prefix in SPEC 13, and every
		// other route is under /v1. Both spellings are served.
		if path == "/version" || path == prefix+"/version" {
			if !method(w, r, http.MethodGet) {
				return
			}
			d.handleVersion(w, r)
			return
		}
		if !strings.HasPrefix(path, prefix+"/") {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		parts := strings.Split(strings.TrimPrefix(path, prefix+"/"), "/")
		switch parts[0] {
		case "sandboxes":
			d.routeSandboxes(w, r, parts[1:])
		case "web":
			d.routeWeb(w, r, parts[1:])
		case "providers":
			d.routeProviders(w, r, parts[1:])
		case "models":
			d.routeModels(w, r, parts[1:])
		case "runtimes":
			if len(parts) == 1 && method(w, r, http.MethodGet) {
				writeJSON(w, http.StatusOK, map[string]any{"runtimes": d.runtimes()})
			} else if len(parts) != 1 {
				writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			}
		case "images":
			notImplemented(w, parts[0])
		default:
			if h, ok := d.routes[parts[0]]; ok {
				h(w, r, parts[1:])
				return
			}
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
		}
	})
}

func (d *Daemon) routeSandboxes(w http.ResponseWriter, r *http.Request, rest []string) {
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			if path := r.URL.Query().Get("project"); path != "" {
				d.handleListProject(w, path)
				return
			}
			writeJSON(w, http.StatusOK, api.SandboxList{Sandboxes: d.list()})
		case http.MethodPost:
			d.handleCreate(w, r)
		default:
			method(w, r, http.MethodGet, http.MethodPost)
		}
		return
	}
	// The identifier becomes part of a path on disk. It is used only if it
	// has exactly the shape of an identifier.
	id := rest[0]
	if !statedir.ValidID(id) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	if len(rest) == 1 {
		switch r.Method {
		case http.MethodGet:
			sb, err := d.inspect(id, true)
			if err != nil {
				writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
				return
			}
			writeJSON(w, http.StatusOK, sb)
		case http.MethodDelete:
			d.handleRemove(w, id)
		default:
			method(w, r, http.MethodGet, http.MethodDelete)
		}
		return
	}
	switch {
	case len(rest) == 2 && rest[1] == "events":
		if method(w, r, http.MethodGet) {
			d.handleEvents(w, r, id)
		}
	case len(rest) == 2 && rest[1] == "stop":
		if method(w, r, http.MethodPost) {
			d.handleStop(w, id)
		}
	case len(rest) == 2 && rest[1] == "start":
		if method(w, r, http.MethodPost) {
			d.handleStart(w, r, id)
		}
	default:
		// The routes of the sandbox's features (channel.go, network.go,
		// workspace.go). The sandbox must exist; what else must hold is the
		// feature's to check.
		if h, ok := d.sandboxRoutes[rest[1]]; ok {
			if fi, err := os.Stat(d.layout.Sandbox(id)); err != nil || !fi.IsDir() {
				writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
				return
			}
			h(w, r, id, rest[2:])
			return
		}
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
	}
}

func (d *Daemon) handleVersion(w http.ResponseWriter, r *http.Request) {
	v := api.Version{Daemon: version.Version, Build: version.Build(), API: version.API, SandboxFile: version.SandboxFile}
	if d.driver != nil {
		v.Driver, v.Isolation = d.driver.Name, string(d.driver.Isolation)
		v.Warnings = d.driverWarnings()
	}
	ha := d.hostAgents(r.Context())
	v.HostAgents = &ha
	writeJSON(w, http.StatusOK, v)
}

// handleCreate starts a sandbox: POST /v1/sandboxes.
func (d *Daemon) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req api.CreateRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the request body is not a valid create request: "+err.Error())
		return
	}

	// The driver is the daemon's choice, made when it was started. A request
	// may name it, but cannot choose another, except the host driver: the
	// user's own choice to run the agent on this computer, which they
	// confirm on every start (SPEC 14.1, host_agents.go).
	onHost := req.Driver == drivers.Host
	if !onHost {
		if d.driver == nil {
			writeError(w, http.StatusServiceUnavailable, api.CodeDriverUnavailable,
				"Groundstop has no virtual machine driver for this platform yet (it has one for macOS on Apple silicon), "+
					"so it cannot start a real sandbox. To try the process model without any isolation, start the daemon with --driver fake.")
			return
		}
		if req.Driver != "" && req.Driver != d.driver.Name {
			writeError(w, http.StatusBadRequest, api.CodeDriverUnavailable,
				fmt.Sprintf("the daemon was started with the driver %q, not %q", d.driver.Name, req.Driver))
			return
		}
		if err := d.driverReady(); err != nil {
			writeError(w, http.StatusServiceUnavailable, api.CodeDriverUnavailable, notSetUp(d.driver.Name, err))
			return
		}
	} else {
		if req.Network != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "an agent on this computer has no network policy; leave network out")
			return
		}
		// Asked before anything is made, so a refused request leaves no
		// new folder behind.
		if s := d.hostAgents(r.Context()); !s.Allowed || !s.Ready {
			writeAPIError(w, d.checkHostStart(r.Context(), "", "", req.ConfirmHost))
			return
		}
		// A new, empty folder is confirmed as such before it is made.
		if req.Scratch {
			if apiErr := d.checkHostStart(r.Context(), "", "", req.ConfirmHost); apiErr != nil {
				writeAPIError(w, apiErr)
				return
			}
		}
	}

	// Read the sandbox file. It is untrusted input: anything not understood
	// is refused.
	var loaded *sandboxfile.Loaded
	var err error
	scratch := ""
	switch {
	case req.Scratch && (len(req.Spec) > 0 || req.Path != ""):
		err = errors.New("scratch starts in a new folder; pass it without a path or a spec")
	case req.Scratch:
		if scratch, err = d.makeScratch(req.Task); err == nil {
			loaded, err = sandboxfile.Load(scratch)
		}
	case len(req.Spec) > 0 && req.Path != "":
		err = errors.New("pass either path or spec, not both")
	case len(req.Spec) > 0:
		loaded, err = sandboxfile.FromJSON(req.Spec, req.BaseDir)
	case req.Path != "":
		loaded, err = sandboxfile.Load(req.Path)
	default:
		err = errors.New("pass the path of a sandbox file or folder, or a spec")
	}
	if err == nil && req.Task != nil {
		if len(*req.Task) > 64<<10 || !utf8.ValidString(*req.Task) {
			err = errors.New("the task must be valid text of at most 64 KiB")
		} else {
			loaded.File.Agent.Task = *req.Task
		}
	}
	if err == nil && req.Until != nil {
		if *req.Until != "" {
			_, err = sandboxfile.ParseUntil(*req.Until, time.Now())
		}
		if err == nil {
			loaded.File.Agent.Until = *req.Until
		}
	}
	// Resolving puts the folder's name in place of a missing name, so what
	// the sandbox file said is taken first (SPEC 8.1).
	fileName := ""
	if err == nil {
		fileName = loaded.File.Name
		err = loaded.Resolve()
	}
	if err == nil {
		// A sandbox file may not name git's own folder or one of tool
		// configuration as the workspace: from inside it the files lose
		// the names that protect them (SPEC 6.4).
		err = workspace.CheckSource(loaded.Dir, loaded.File.Workspace.Source)
	}
	if err == nil {
		err = loaded.File.CheckImage(req.AllowTags)
	}
	if err == nil && loaded.File.Workspace.Mode == sandboxfile.ModeMount && (onHost || !d.driver.MountMode) {
		if onHost {
			err = errors.New("an agent on this computer works in the folder itself; leave workspace.mode out")
		} else {
			err = fmt.Errorf("the driver %q does not offer workspace.mode = \"mount\"", d.driver.Name)
		}
	}
	if err != nil {
		d.dropScratch(scratch)
		writeError(w, http.StatusBadRequest, api.CodeInvalidSandboxFile, err.Error())
		return
	}

	if err := checkAgentStart(req.Thinking, req.ApprovalMode); err != nil {
		d.dropScratch(scratch)
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return
	}
	// A provider in the request is the user's own choice, like a network
	// policy: the file's model.provider is set aside before anything is
	// asked, so nothing of it needs accepting, and the user's is put in its
	// place once the acceptance is settled (acceptAndCreate).
	if req.Provider != "" {
		if err := d.checkChosenProvider(req.Provider); err != nil {
			d.dropScratch(scratch)
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
			return
		}
		loaded.File.Model.Provider = ""
	}
	// A network policy in the request is the user's own choice. It takes
	// the place of the file's network section, so the file's is put back to
	// the sealed default before anything is asked: nothing of it is used,
	// nothing of it needs accepting, and the acceptance that is remembered
	// for this file never covers a policy the file did not ask for.
	var net *store.NetStatus
	if req.Network != nil {
		chosen, err := supervisor.ChangeNet(store.NetStatus{}, *req.Network)
		if err != nil {
			d.dropScratch(scratch)
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "network: "+err.Error())
			return
		}
		net = &chosen
		loaded.File.Network = sandboxfile.Defaults().Network
	}
	if onHost {
		// Nothing of the file's network or apply settings applies to an
		// agent on this computer, so nothing of them is asked; the folder
		// is what the user confirms, with the warning.
		folder := loaded.File.Workspace.Source
		if scratch != "" {
			folder = ""
		}
		if apiErr := d.checkHostStart(r.Context(), folder, "", req.ConfirmHost); apiErr != nil {
			d.dropScratch(scratch)
			writeAPIError(w, apiErr)
			return
		}
		loaded.File.Network = sandboxfile.Defaults().Network
		net = &store.NetStatus{Mode: store.NetUnrestricted}
		if req.ApprovalMode == "" {
			req.ApprovalMode = store.ApprovalAsk
		}
	}
	mode := d.namingMode()
	name := initialName(fileName, loaded.File.Name, loaded.File.Agent.Task, mode)
	id, apiErr := d.acceptAndCreate(loaded, req.Accept, agentStart{
		Thinking: req.Thinking, ApprovalMode: req.ApprovalMode, Name: name, Net: net, Provider: req.Provider,
		OnHost: onHost,
	})
	if apiErr != nil {
		d.dropScratch(scratch)
		writeAPIError(w, apiErr)
		return
	}
	if onHost {
		d.log.Warn("sandbox created to run on this computer, as the user confirmed", "sandbox", id, "driver", drivers.Host)
	} else {
		d.log.Info("sandbox created", "sandbox", id, "driver", d.driver.Name)
	}
	// A sandbox started with a task is named now, while its machine boots.
	if mode == hostconfig.NamingModel && name.Source == store.NameFromDefault && name.Basis == store.BasisTask {
		go d.generateName(id, loaded.File.Agent.Task)
	}

	// Answer when the machine is up or the start has failed.
	deadline := time.Now().Add(15 * time.Second)
	var sb api.Sandbox
	for {
		sb, err = d.inspect(id, true)
		if err != nil {
			writeError(w, http.StatusInternalServerError, api.CodeInternal, "the sandbox disappeared while starting")
			return
		}
		if sb.Machine == store.MachineRunning || store.Terminal(sb.State) || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	sb.Warnings = append(sb.Warnings, loaded.Warnings...)
	writeJSON(w, http.StatusCreated, sb)
}

// agentStart is what a new sandbox starts with besides its sandbox file:
// the agent's settings, the sandbox's name (naming.go), and the network
// policy the user chose in place of the file's, if any.
type agentStart struct {
	Thinking, ApprovalMode string
	Name                   store.Name
	Net                    *store.NetStatus
	// Provider is the model provider the user chose, in place of the
	// sandbox file's.
	Provider string
	// OnHost runs the agent on this computer itself, as the user confirmed
	// (SPEC 14.1).
	OnHost bool
}

// checkChosenProvider checks a provider the user chose for a new sandbox:
// one this computer has, and a local one, the only kind a sandbox can use.
func (d *Daemon) checkChosenProvider(name string) error {
	if !provider.ValidName(name) {
		return fmt.Errorf("provider %q is not a provider name", name)
	}
	list, err := provider.All(d.layout.ConfigFile())
	if err != nil {
		return err
	}
	p, ok := provider.Find(list, name)
	if !ok {
		return fmt.Errorf("this computer has no model provider named %q; see: groundstop provider ls", name)
	}
	if p.Remote {
		return fmt.Errorf("the provider %q is remote; sandboxes can use only local providers until the gateway handles secrets", name)
	}
	return nil
}

func checkAgentStart(thinking, mode string) error {
	if thinking != "" && !slices.Contains(store.ThinkingLevels, thinking) {
		return fmt.Errorf("thinking must be one of: %s", strings.Join(store.ThinkingLevels, ", "))
	}
	if mode != "" && mode != store.ApprovalAuto && mode != store.ApprovalAsk {
		return errors.New(`approval_mode must be "auto" or "ask"`)
	}
	return nil
}

// acceptAndCreate checks the user's acceptance of a sandbox file and, if it
// holds, creates the sandbox. One request at a time passes through it.
func (d *Daemon) acceptAndCreate(loaded *sandboxfile.Loaded, accept string, start agentStart) (string, *api.Error) {
	d.createMu.Lock()
	defer d.createMu.Unlock()
	internal := func(what string, err error) *api.Error {
		return &api.Error{Status: http.StatusInternalServerError, Code: api.CodeInternal, Message: what + err.Error()}
	}

	// A sandbox file is a request, not a grant (SPEC 4.1). Fields that widen
	// access take effect only if the user accepted exactly these values:
	// with this request, or earlier for this file.
	acceptedHash := ""
	if fields := loaded.Widening(d.opt.Providers); len(fields) > 0 && !start.OnHost {
		hash := loaded.Hash(d.opt.Providers)
		ok := accept == hash
		if !ok && accept == "" {
			var err error
			if ok, err = d.accepted.Accepted(loaded.Path, hash); err != nil {
				return "", internal("read the acceptance record: ", err)
			}
		}
		if !ok {
			msg := "this sandbox file asks for more than the sealed default; the user has to accept it"
			if accept != "" {
				msg = "the accepted hash does not match what this sandbox file asks for now"
			}
			return "", &api.Error{
				Status: http.StatusConflict, Code: api.CodeAcceptanceRequired, Message: msg,
				Acceptance: &api.Acceptance{File: loaded.Path, Hash: hash, Fields: fields},
			}
		}
		if accept == hash {
			if err := d.accepted.Remember(loaded.Path, hash); err != nil {
				return "", internal("write the acceptance record: ", err)
			}
		}
		acceptedHash = hash
	}

	if start.Provider != "" {
		loaded.File.Model.Provider = start.Provider
	}
	id, err := d.createSandbox(loaded, acceptedHash, start)
	if err != nil {
		return "", internal("", err)
	}
	return id, nil
}

// createSandbox writes a sandbox's directory and starts its supervisor.
func (d *Daemon) createSandbox(loaded *sandboxfile.Loaded, acceptedHash string, start agentStart) (string, error) {
	id, err := statedir.NewID()
	if err != nil {
		return "", err
	}
	// Build the directory under a name that is not a sandbox identifier, and
	// give it its real name once it is complete and locked. A listing never
	// sees half a sandbox.
	final := d.layout.Sandbox(id)
	building := filepath.Join(d.layout.Sandboxes(), ".new-"+id)
	if err := os.Mkdir(building, 0o700); err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(building)
		}
	}()
	lock, err := flock.TryLock(filepath.Join(building, store.LockFile))
	if err != nil {
		return "", err
	}
	defer lock.Close() // the supervisor holds its own reference by then

	driverName := drivers.Host
	if !start.OnHost {
		driverName = d.driver.Name
	}
	meta := store.Meta{
		V: 1, ID: id, Created: store.Now(), Driver: driverName,
		File: loaded.Path, AcceptedHash: acceptedHash,
		Limits: d.opt.Limits, EventLogBytes: d.opt.EventLogBytes,
		Thinking: start.Thinking, ApprovalMode: start.ApprovalMode,
	}
	if err := store.WriteJSON(filepath.Join(building, store.SpecFile), loaded.File); err != nil {
		return "", err
	}
	if err := store.WriteJSON(filepath.Join(building, store.MetaFile), meta); err != nil {
		return "", err
	}
	if err := store.WriteName(building, start.Name); err != nil {
		return "", err
	}
	// The supervisor keeps a policy it finds in the state, as it keeps one
	// the user changed while the sandbox was stopped.
	if err := store.WriteState(building, store.State{
		State: store.StateStarting, StateSource: store.SourceHost, Machine: store.MachineOff, Updated: store.Now(),
		Net: start.Net,
	}); err != nil {
		return "", err
	}
	if err := os.Rename(building, final); err != nil {
		return "", err
	}
	ok = true
	if err := d.spawnSupervisor(final, lock); err != nil {
		// The directory stays, with the reason, for the user to see.
		_ = store.WriteState(final, store.State{
			State: store.StateFailed, StateSource: store.SourceHost, Machine: store.MachineOff,
			Error: err.Error(), Updated: store.Now(),
		})
		return id, nil
	}
	return id, nil
}

// handleStop stops a sandbox: POST /v1/sandboxes/{id}/stop. Stopping a
// sandbox that is already off succeeds.
func (d *Daemon) handleStop(w http.ResponseWriter, id string) {
	sb, err := d.inspect(id, false)
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	dir := d.layout.Sandbox(id)
	if sb.Supervisor != supervisorGone {
		err := supervisor.NewClient(dir, 2*controlTimeout).Stop()
		if err != nil && !errors.Is(err, supervisor.ErrNoSupervisor) {
			d.log.Warn("ask the supervisor to stop", "sandbox", id, "err", err)
		}
		if !d.waitGone(dir, id, supervisor.StopGrace+7*time.Second) {
			// The supervisor does not stop. Its lock is still held, so the
			// process that wrote the state file is still that supervisor.
			// Ending it ends the machine with it.
			if st, err := store.ReadState(dir); err == nil && st.SupervisorPID > 1 {
				if p, err := os.FindProcess(st.SupervisorPID); err == nil {
					d.log.Warn("supervisor did not stop; ending it", "sandbox", id, "pid", st.SupervisorPID)
					_ = p.Kill()
				}
			}
			if !d.waitGone(dir, id, 5*time.Second) {
				writeError(w, http.StatusInternalServerError, api.CodeInternal, "the supervisor did not stop")
				return
			}
		}
	}
	sb, err = d.inspect(id, true)
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	writeJSON(w, http.StatusOK, sb)
}

// handleStart starts a stopped or failed sandbox again:
// POST /v1/sandboxes/{id}/start (SPEC 5). The machine boots from the same
// disk with the sandbox file stored at creation, so nothing is asked again.
// Starting a sandbox that is already on succeeds.
func (d *Daemon) handleStart(w http.ResponseWriter, r *http.Request, id string) {
	// The body is optional: only an agent on this computer needs one.
	var req api.StartRequest
	if r.ContentLength != 0 {
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "the request body is not a valid start request: "+err.Error())
			return
		}
	}
	dir := d.layout.Sandbox(id)
	meta, err := store.ReadMeta(dir)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	if err != nil || meta.ID != id {
		writeError(w, http.StatusConflict, api.CodeInternal, "the sandbox record cannot be read; the sandbox cannot be started, only removed")
		return
	}
	// The driver is the daemon's choice (SPEC 14). A sandbox made with
	// another driver is not started behind the user's back, least of all
	// one made with the driver that isolates nothing. An agent on this
	// computer starts only with the setting on and the user's confirmation,
	// again (SPEC 14.1).
	if meta.Driver == drivers.Host {
		lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
		if err == nil {
			lock.Close() // off: it is asked below whether it may start
			spec, err := store.ReadSpec(dir)
			if err != nil {
				writeError(w, http.StatusConflict, api.CodeInternal, "the sandbox file cannot be read; the sandbox cannot be started, only removed")
				return
			}
			if apiErr := d.checkHostStart(r.Context(), spec.Workspace.Source, id, req.ConfirmHost); apiErr != nil {
				writeAPIError(w, apiErr)
				return
			}
		}
	} else if d.driver == nil || d.driver.Name != meta.Driver {
		have := "no driver"
		if d.driver != nil {
			have = fmt.Sprintf("the driver %q", d.driver.Name)
		}
		writeError(w, http.StatusServiceUnavailable, api.CodeDriverUnavailable,
			fmt.Sprintf("this sandbox was made with the driver %q, and the daemon was started with %s", meta.Driver, have))
		return
	}
	if meta.Driver != drivers.Host {
		if err := d.driverReady(); err != nil {
			writeError(w, http.StatusServiceUnavailable, api.CodeDriverUnavailable, notSetUp(d.driver.Name, err))
			return
		}
	}
	lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
	switch {
	case errors.Is(err, flock.ErrLocked):
		// It has a supervisor: it is on, or on its way.
	case err != nil:
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	default:
		// The lock is ours, so the sandbox is off. Say that it is starting
		// before the supervisor does, so no reader takes the old "stopped"
		// for the outcome of this start.
		// What the sandbox's features kept (its network policy, the
		// agent's settings, the counts) stays. The old supervisor's
		// process number goes: the next supervisor would otherwise take
		// this "starting" for a supervisor that died.
		prev, _ := store.ReadState(dir)
		starting := prev
		starting.State, starting.StateSource, starting.Machine = store.StateStarting, store.SourceHost, store.MachineOff
		starting.Error, starting.Updated = "", store.Now()
		starting.SupervisorPID, starting.SupervisorStarted = 0, ""
		starting.Approvals, starting.Activity = nil, ""
		_ = store.WriteState(dir, starting)
		_ = os.Remove(filepath.Join(dir, store.ControlSocket))
		err := d.spawnSupervisor(dir, lock)
		lock.Close() // the supervisor holds its own reference by now
		if err != nil {
			failed := starting
			failed.State, failed.Error, failed.Updated = store.StateFailed, err.Error(), store.Now()
			_ = store.WriteState(dir, failed)
		} else {
			d.log.Info("sandbox started again", "sandbox", id, "driver", meta.Driver)
		}
	}
	// Answer when the machine is up or the start has failed.
	deadline := time.Now().Add(15 * time.Second)
	for {
		sb, err := d.inspect(id, true)
		if err != nil {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
			return
		}
		if sb.Machine == store.MachineRunning || store.Terminal(sb.State) || time.Now().After(deadline) {
			writeJSON(w, http.StatusOK, sb)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// handleListProject lists the sandboxes of one project, most recently
// active first: GET /v1/sandboxes?project=<path> (SPEC 13). The path is
// resolved as a sandbox file or folder is, so any spelling of a folder
// finds its project.
func (d *Daemon) handleListProject(w http.ResponseWriter, path string) {
	loaded, err := sandboxfile.Load(path)
	if err == nil {
		err = loaded.Resolve()
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeInvalidSandboxFile, err.Error())
		return
	}
	project := loaded.File.Workspace.Source
	type entry struct {
		sb     api.Sandbox
		active time.Time
	}
	var found []entry
	for _, sb := range d.list() {
		if sb.Project != project {
			continue
		}
		// A sandbox was last active when its latest event was written.
		e := entry{sb: sb}
		if fi, err := os.Stat(filepath.Join(d.layout.Sandbox(sb.ID), event.CurrentFile)); err == nil {
			e.active = fi.ModTime()
		}
		found = append(found, e)
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].active.After(found[j].active) })
	out := make([]api.Sandbox, 0, len(found))
	for _, e := range found {
		out = append(out, e.sb)
	}
	writeJSON(w, http.StatusOK, api.SandboxList{Sandboxes: out})
}

// waitGone waits until a sandbox has no supervisor.
func (d *Daemon) waitGone(dir, id string, patience time.Duration) bool {
	deadline := time.Now().Add(patience)
	for {
		lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
		if err == nil {
			lock.Close()
			d.settle(dir, id)
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// handleRemove deletes a stopped sandbox: DELETE /v1/sandboxes/{id}.
func (d *Daemon) handleRemove(w http.ResponseWriter, id string) {
	dir := d.layout.Sandbox(id)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	// Holding the lock proves that no supervisor, and so no machine, is
	// using the directory.
	lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
	if errors.Is(err, flock.ErrLocked) {
		writeError(w, http.StatusConflict, api.CodeSandboxRunning, "the sandbox is running; stop it first")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	defer lock.Close()
	if meta, err := store.ReadMeta(dir); err == nil {
		if drv, err := drivers.Open(meta.Driver); err == nil {
			cfg := driver.Config{ID: id, Dir: dir, DiskPath: filepath.Join(dir, "disk.img")}
			if err := drv.Destroy(context.Background(), cfg); err != nil {
				d.log.Warn("destroy the machine", "sandbox", id, "err", err)
			}
		}
	}
	// Removing a sandbox deletes its directory (SPEC 5). Change sets that
	// were never applied go with it; the command line asks before it calls.
	if err := os.RemoveAll(dir); err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	d.lastUses.forget(id)
	d.log.Info("sandbox removed", "sandbox", id)
	writeJSON(w, http.StatusOK, api.Removed{ID: id, Removed: true})
}

// handleEvents streams a sandbox's event log as server-sent events:
// GET /v1/sandboxes/{id}/events?after=<seq>. The stream stays open and
// delivers new events as they are written; with follow=false it ends at the
// end of the log.
func (d *Daemon) handleEvents(w http.ResponseWriter, r *http.Request, id string) {
	dir := d.layout.Sandbox(id)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such sandbox")
		return
	}
	q := r.URL.Query()
	after := uint64(0)
	raw := q.Get("after")
	if raw == "" {
		raw = r.Header.Get("Last-Event-ID") // how a browser resumes a stream
	}
	if raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "after must be a sequence number")
			return
		}
		after = n
	}
	follow := true
	if v := q.Get("follow"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "follow must be true or false")
			return
		}
		follow = b
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "streaming is not supported on this connection")
		return
	}
	// Make sure the record is true before showing it: a supervisor that
	// died is noted in the log first.
	_, _ = d.inspect(id, false)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var mu sync.Mutex // the stream has two writers: events and keep-alives
	ctx := r.Context()
	if follow {
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					mu.Lock()
					_, err := io.WriteString(w, ": keep-alive\n\n")
					flusher.Flush()
					mu.Unlock()
					if err != nil {
						return
					}
				}
			}
		}()
	}
	// One event per message. The event name is a type chosen by the host;
	// the data is the line exactly as it sits in the log, which has no line
	// break inside it.
	_ = event.Follow(ctx, dir, after, follow, func(l event.Line) error {
		mu.Lock()
		defer mu.Unlock()
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", l.Seq, sseName(l.Type), l.Raw); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
}

// sseName keeps an event name to the characters event types are made of.
func sseName(typ string) string {
	for i := 0; i < len(typ); i++ {
		c := typ[i]
		if !(c >= 'a' && c <= 'z' || c == '.' || c == '_') {
			return "event"
		}
	}
	if typ == "" {
		return "event"
	}
	return typ
}

// ---- answers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeAPIError(w, &api.Error{Status: status, Code: code, Message: message})
}

func writeAPIError(w http.ResponseWriter, e *api.Error) {
	writeJSON(w, e.Status, api.ErrorBody{Error: e})
}

// method answers 405 unless the request uses one of the allowed methods.
func method(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, m := range allowed {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeError(w, http.StatusMethodNotAllowed, api.CodeMethodNotAllowed, "this route does not accept "+r.Method)
	return false
}

// notImplemented answers for the routes of SPEC 13 that this milestone
// does not build. They exist so a client can tell "not yet" from "no such
// route".
func notImplemented(w http.ResponseWriter, what string) {
	writeError(w, http.StatusNotImplemented, api.CodeNotImplemented, what+" is not built yet in this version of Groundstop")
}
