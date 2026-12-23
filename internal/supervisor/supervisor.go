// Package supervisor is the host process that owns one sandbox (SPEC
// section 3). There is one supervisor process per sandbox. It holds the
// sandbox lock, runs the machine through a driver, is the only reader of
// bytes from the guest, and is the only writer of the sandbox's event log
// while it lives.
//
// A supervisor never depends on the daemon: it is started by it, detached
// from it, and keeps its sandbox running when the daemon is gone.
package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/gateway"
	"github.com/outback-yak/groundstop/internal/guest"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/workspace"
)

// StopGrace is how long a machine gets to shut down in an orderly way
// before it is turned off by force.
const StopGrace = 3 * time.Second

// collectGrace is how long copying the workspace out may take before a stop
// goes on without it.
const collectGrace = 5 * time.Second

// Status is what a supervisor reports about its sandbox on its control
// socket.
type Status struct {
	store.State
	GuestInput guest.Stats `json:"guest_input"`
}

// Supervisor owns one sandbox.
type Supervisor struct {
	dir  string
	meta store.Meta
	spec *sandboxfile.File
	lock *os.File
	logf *log.Logger

	events *event.Log
	// lastUsed is the time of the latest event that is a use of the sandbox
	// (event.IsUse). It has no lock of its own to wait for: record is called
	// with mu held and without.
	lastUsed atomic.Pointer[string]

	mu      sync.Mutex
	state   store.State
	dirty   bool // the state changed by an agent claim and is not on disk yet
	closed  bool // a final state was written; nothing more is recorded
	reader  *guest.Reader
	writer  *guest.Writer  // set once the machine runs
	machine driver.Machine // set once the machine is created
	started string

	// control holds the control-socket routes of the sandbox's features,
	// by path, and onAgentState what they do when the agent's state
	// changes. Both are filled in New, by the register functions of the
	// feature files (channel.go, network.go, workspace.go).
	control      map[string]http.HandlerFunc
	onAgentState []func(state string)

	stopOnce sync.Once
	stop     chan struct{}

	gateway gatewayHooks

	// onHost says the sandbox's driver runs the agent on this computer
	// itself (SPEC 14.1): it works in the project folder, so there are no
	// change sets, and nothing limits its network.
	onHost bool
}

// New prepares a supervisor for the sandbox in dir. lock is the sandbox
// lock, already held; the supervisor keeps it until the process exits.
func New(dir string, lock *os.File) (*Supervisor, error) {
	meta, err := store.ReadMeta(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", store.MetaFile, err)
	}
	if !statedir.ValidID(meta.ID) || filepath.Base(dir) != meta.ID {
		return nil, errors.New("the sandbox directory does not match its record")
	}
	spec, err := store.ReadSpec(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", store.SpecFile, err)
	}
	s := &Supervisor{
		dir:     dir,
		meta:    meta,
		spec:    spec,
		lock:    lock,
		logf:    log.New(os.Stderr, "supervisor "+meta.ID+": ", log.LstdFlags|log.LUTC),
		stop:    make(chan struct{}),
		started: store.Now(),
		gateway: noGateway{},
		control: map[string]http.HandlerFunc{},
	}
	if info, ok := drivers.Lookup(meta.Driver); ok {
		s.onHost = info.Host
	}
	s.registerChannel()
	s.registerNetwork()
	s.registerWorkspace()
	s.registerName()
	s.registerDeadline()
	return s, nil
}

// handle adds a route to the control socket. Feature files call it from
// their register function.
func (s *Supervisor) handle(path string, h http.HandlerFunc) { s.control[path] = h }

// whenAgentState adds something to do each time the agent's state changes.
// fn runs on its own goroutine, without the supervisor's lock.
func (s *Supervisor) whenAgentState(fn func(state string)) {
	s.onAgentState = append(s.onAgentState, fn)
}

// agentStateChanged runs what was added with whenAgentState. The sink calls
// it after it has recorded a new state of the agent.
func (s *Supervisor) agentStateChanged(state string) {
	for _, fn := range s.onAgentState {
		go fn(state)
	}
}

// running returns the machine and the writer to its guest while the
// machine runs.
func (s *Supervisor) running() (driver.Machine, *guest.Writer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machine == nil || s.writer == nil || s.closed || s.state.Machine != store.MachineRunning {
		return nil, nil, false
	}
	return s.machine, s.writer, true
}

// update changes the sandbox's state under the lock and marks it to be
// written. Feature files use it for the parts of the state they keep.
func (s *Supervisor) update(fn func(st *store.State)) {
	s.mu.Lock()
	fn(&s.state)
	s.dirty = true
	s.mu.Unlock()
}

// RequestStop asks the supervisor to stop its sandbox. It returns at once.
func (s *Supervisor) RequestStop() {
	s.stopOnce.Do(func() { close(s.stop) })
}

// Run starts the machine and supervises it until it is off. open returns
// the driver named in the sandbox's record. Run returns nil when the sandbox
// ended in the state stopped, and an error when it ended in failed.
func (s *Supervisor) Run(open func(name string) (driver.Driver, error)) error {
	events, err := event.Open(s.dir, s.meta.ID, event.Options{MaxBytes: s.meta.EventLogBytes})
	if err != nil {
		return err
	}
	s.events = events
	defer events.Close()
	// Whether this is the sandbox's first boot is read before this
	// supervisor writes anything to the log.
	booted := events.Seq() > 0

	// A previous supervisor that died left a state that is no longer true.
	// Record that before anything else, so the log reads in order.
	if prev, err := store.ReadState(s.dir); err == nil && prev.SupervisorPID != 0 && !store.Terminal(prev.State) {
		s.record(event.TypeSandboxState, map[string]any{
			"state": store.StateFailed, "source": store.SourceHost,
			"error": ErrSupervisorDied,
		}, nil)
	}

	// What the features keep outlives the supervisor that wrote it.
	kept, _ := store.ReadState(s.dir)
	if kept.LastUsed == "" {
		kept.LastUsed, _ = event.LastUse(s.dir) // a record older than the field
	}
	if kept.LastUsed != "" {
		s.lastUsed.Store(&kept.LastUsed)
	}
	s.mu.Lock()
	s.state = store.State{
		State: store.StateStarting, StateSource: store.SourceHost, Machine: store.MachineOff,
		SupervisorPID: os.Getpid(), SupervisorStarted: s.started,
		Thinking: kept.Thinking, ApprovalMode: kept.ApprovalMode, AutoCompaction: kept.AutoCompaction,
		Usage: kept.Usage, Net: kept.Net, Changes: kept.Changes, TaskSent: kept.TaskSent,
	}
	sendTask := s.spec.Agent.Task != "" && taskDue(s.dir, kept.TaskSent, booted)
	if s.state.Thinking == "" {
		s.state.Thinking = s.meta.Thinking
	}
	if s.state.Thinking == "" {
		s.state.Thinking = "medium"
	}
	if s.state.ApprovalMode == "" {
		s.state.ApprovalMode = s.meta.ApprovalMode
	}
	if s.state.ApprovalMode == "" {
		s.state.ApprovalMode = store.ApprovalAuto
	}
	if s.state.Net == nil {
		s.state.Net = &store.NetStatus{Mode: s.spec.Network.Mode, Registries: s.spec.Network.Registries, Allow: gateway.Hosts(s.spec.Network.Allow)}
	}
	if s.onHost {
		// No policy applies to an agent on the host, and none is shown.
		s.state.Net = &store.NetStatus{Mode: store.NetUnrestricted, ModelCalls: s.state.Net.ModelCalls}
	}
	s.mu.Unlock()

	ctl, err := s.serveControl()
	if err != nil {
		return s.fail("open the control socket: " + err.Error())
	}
	defer ctl.Close()

	drv, err := open(s.meta.Driver)
	if err != nil {
		return s.fail(err.Error())
	}
	info := drv.Info()
	s.setHostState(store.StateStarting, "", map[string]any{
		"driver": info.Name, "isolation": string(info.Isolation),
	})
	if info.Warning != "" {
		s.logf.Printf("WARNING: %s", info.Warning)
	}

	cfg, err := s.machineConfig()
	if err != nil {
		return s.fail(err.Error())
	}
	network, err := s.gateway.Start(s.spec)
	if err != nil {
		return s.fail("start the gateway: " + err.Error())
	}
	defer s.gateway.Close()
	cfg.Network = network

	ctx := context.Background()
	m, err := drv.Create(ctx, cfg)
	if err != nil {
		return s.fail("create the machine: " + err.Error())
	}
	s.mu.Lock()
	s.machine = m
	s.mu.Unlock()
	if err := s.workspaceBefore(ctx); err != nil {
		return s.fail("prepare the workspace: " + err.Error())
	}
	if err := m.Start(ctx); err != nil {
		return s.fail("start the machine: " + err.Error())
	}
	// Messages for the guest go through a queue, so a guest that does not
	// read cannot make the supervisor wait.
	control := m.Control()
	writer := guest.NewWriter(control, s.meta.Limits.Normalized().SendQueue)
	defer writer.Close()

	// The machine is running only once a message can reach it: the daemon
	// answers a start as soon as the state file says running, and whoever
	// started the sandbox may send it a message at once. The start message,
	// and the task, are queued under the same lock, so that nothing a user
	// sends reaches the guest before them.
	s.mu.Lock()
	s.writer = writer
	s.state.Machine = store.MachineRunning
	s.send(writer, guest.Start{Type: "start", Adapter: s.spec.Agent.Adapter, Env: s.spec.Agent.Env})
	if sendTask {
		s.say(writer, s.spec.Agent.Task)
		s.state.TaskSent = true
	}
	s.mu.Unlock()
	s.writeState()

	// From here on, bytes from the guest are read. One goroutine reads them,
	// with every bound of package guest applied.
	reader := guest.NewReader(s.meta.Limits, sink{s})
	s.mu.Lock()
	s.reader = reader
	s.mu.Unlock()
	readerCtx, cancelReader := context.WithCancel(ctx)
	defer cancelReader()
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		if err := reader.Run(readerCtx, control); err != nil && readerCtx.Err() == nil {
			s.logf.Printf("reading from the guest ended: %v", err)
		}
	}()

	flusher := time.NewTicker(250 * time.Millisecond)
	defer flusher.Stop()
	for {
		select {
		case <-flusher.C:
			s.flushState()

		case <-s.stop:
			// Stopping MUST collect what the agent made before the machine
			// is shut down (SPEC 5).
			s.workspaceFinal(ctx, m)
			s.send(writer, guest.Stop{Type: "stop"})
			stopCtx, cancel := context.WithTimeout(ctx, StopGrace)
			err := m.Stop(stopCtx)
			cancel()
			if err != nil {
				s.logf.Printf("stop the machine: %v", err)
				_ = m.Kill()
			}
			<-m.Wait()
			s.finish(writer, cancelReader, readerDone)
			s.setFinalState(store.StateStopped, "", map[string]any{"reason": "stopped on request"})
			return nil

		case exit := <-m.Wait():
			s.finish(writer, cancelReader, readerDone)
			switch {
			case exit.Err != nil:
				return s.fail("the machine could not be run: " + exit.Err.Error())
			case exit.Code == 0:
				s.setFinalState(store.StateStopped, "", map[string]any{"reason": "the machine shut down by itself"})
				return nil
			default:
				// The text is made here. The number is the only thing taken
				// from the machine.
				return s.fail(fmt.Sprintf("the machine stopped by itself with exit status %d", exit.Code))
			}
		}
	}
}

// ErrSupervisorDied is the error recorded for a sandbox whose supervisor
// exited without stopping it.
const ErrSupervisorDied = "the supervisor exited without stopping the sandbox (it crashed or was killed); the machine is off"

// finish closes the channel to a machine that is off and waits a moment for
// the reader to see the end of the guest's output, so that the final state
// is the last thing in the log.
func (s *Supervisor) finish(writer *guest.Writer, cancelReader context.CancelFunc, readerDone <-chan struct{}) {
	select {
	case <-readerDone:
	case <-time.After(500 * time.Millisecond):
	}
	cancelReader()
	writer.Close() // closes both ends of the control channel
	select {
	case <-readerDone:
	case <-time.After(2 * time.Second):
	}
}

func (s *Supervisor) machineConfig() (driver.Config, error) {
	memory, err := sandboxfile.ParseSize(s.spec.Resources.Memory)
	if err != nil {
		return driver.Config{}, fmt.Errorf("resources.memory: %w", err)
	}
	disk, err := sandboxfile.ParseSize(s.spec.Resources.Disk)
	if err != nil {
		return driver.Config{}, fmt.Errorf("resources.disk: %w", err)
	}
	cfg := driver.Config{
		ID:          s.meta.ID,
		Dir:         s.dir,
		DiskPath:    filepath.Join(s.dir, "disk.img"),
		CPUs:        s.spec.Resources.CPUs,
		MemoryBytes: memory,
		DiskBytes:   disk,
	}
	// The network policy and the agent's settings are the sandbox's own by
	// now: they start from the sandbox file and the request, and follow
	// what the user changed since.
	s.mu.Lock()
	cfg.Net = s.driverNet(*s.state.Net)
	cfg.Thinking, cfg.ApprovalMode = s.state.Thinking, s.state.ApprovalMode
	cfg.AgentEnv = s.spec.Agent.Env
	if s.spec.Agent.Until != "" {
		// The kit in the guest words the time left and keeps sleeps short.
		cfg.AgentEnv = make(map[string]string, len(s.spec.Agent.Env)+1)
		for k, v := range s.spec.Agent.Env {
			cfg.AgentEnv[k] = v
		}
		cfg.AgentEnv["GROUNDSTOP_UNTIL"] = s.spec.Agent.Until
	}
	s.mu.Unlock()
	if s.spec.Workspace.Mode != sandboxfile.ModeMount {
		cfg.Workspace = s.spec.Workspace.Source
		rules := s.workspaceRules()
		cfg.Exclude = func(rel string) bool {
			class, _ := rules.Classify(rel)
			return class == workspace.Excluded
		}
	}
	cfg.Model, cfg.NoModel = s.model()
	// Every request the guest makes outside itself goes into the event log
	// with what was decided (SPEC 7.3). The decision is the host's; the
	// method and the address are the guest's words, and kept as such.
	cfg.OnRequest = func(allowed, model bool, reason, method, url string) {
		host := map[string]any{"decision": "deny", "model": model}
		if allowed {
			host["decision"] = "allow"
		}
		if reason != "" {
			host["reason"] = reason
		}
		s.record(event.TypeNetDecision, host, map[string]any{"method": clip(method, 16), "url": clip(url, 2048)})
		s.update(func(st *store.State) {
			switch {
			case model && allowed:
				st.Net.ModelCalls++
			case allowed:
				st.Net.Reached++
			default:
				st.Net.Blocked++
			}
		})
	}
	if s.spec.Workspace.Mode == sandboxfile.ModeMount {
		if s.meta.AcceptedHash == "" {
			return cfg, errors.New("mount mode was not accepted by the user")
		}
		cfg.Mount = &driver.Mount{Source: s.spec.Workspace.Source, ReadOnly: s.protectedPaths()}
	}
	return cfg, nil
}

// model finds where the sandbox's model calls go (chooseProvider). When
// there is no provider a sandbox can use, it returns nil and the reason,
// which a driver that needs a model reports; a driver that needs none starts
// all the same.
func (s *Supervisor) model() (*driver.Model, string) {
	// The state directory holds sandboxes/<id>; its configuration is two up.
	layout := statedir.Layout{Root: filepath.Dir(filepath.Dir(s.dir))}
	config := layout.ConfigFile()
	list, err := provider.All(config)
	if err != nil {
		return nil, err.Error()
	}
	runner := &modelrunner.Runner{Dir: layout.Models()}
	chosen, why := chooseProvider(list, s.spec.Model.Provider, Serving(list, runner.Running))
	// What was chosen is shown with the sandbox, so the user sees which
	// model it talks to without reading its sandbox file.
	s.update(func(st *store.State) {
		st.Provider, st.ModelProblem = "", why
		if chosen != nil {
			st.Provider = chosen.Name
		}
	})
	if chosen == nil {
		return nil, why
	}
	u, err := url.Parse(chosen.BaseURL)
	switch {
	case chosen.Remote:
		return nil, fmt.Sprintf("the provider %q is remote; sandboxes can use only local providers until the gateway handles secrets", chosen.Name)
	case err != nil || u.Scheme != "http":
		return nil, fmt.Sprintf("the provider %q must have an http address on this computer", chosen.Name)
	case chosen.Model == "":
		return nil, fmt.Sprintf("the provider %q does not say which model to ask for; add model = \"...\" to its table in %s", chosen.Name, config)
	}
	port := 80
	if u.Port() != "" {
		port, _ = strconv.Atoi(u.Port())
	}
	return &driver.Model{Host: u.Hostname(), Port: port, ID: chosen.Model}, ""
}

// Serving reports, for a provider by name, whether its model server can be
// counted on: one Groundstop runs (running), or a local server that
// Groundstop cannot start and that answers, such as Ollama or LM Studio run
// by the user. Such a server is never "started", so without this it would
// never count as running and a sandbox would be given the default model
// instead of it. A model made from a recipe counts only when Groundstop runs
// it: something else answering at its port is not that model.
func Serving(list []provider.Provider, running func(string) bool) func(string) bool {
	return func(name string) bool {
		if running(name) {
			return true
		}
		p, ok := provider.Find(list, name)
		if !ok || p.Remote || p.Startable() || p.Recipe != "" || p.BaseURL == "" {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return answers(ctx, p.BaseURL)
	}
}

// answers asks a model server whether it is ready. A variable, for tests.
var answers = modelrunner.Answers

// ChooseProvider picks the provider of a sandbox as its supervisor does, for
// the calls the daemon makes to the sandbox's own model (SPEC 8.1).
func ChooseProvider(list []provider.Provider, name string, running func(string) bool) (*provider.Provider, string) {
	return chooseProvider(list, name, running)
}

// chooseProvider picks the provider of a sandbox: the one its sandbox file
// names; else the only local provider; else, of several, the only one whose
// model server runs (running, which Serving makes: one Groundstop runs, or
// one the user runs), so that starting a model is choosing it.
// When none fits it returns nil and the reason.
func chooseProvider(list []provider.Provider, name string, running func(string) bool) (*provider.Provider, string) {
	if name != "" {
		p, ok := provider.Find(list, name)
		if !ok {
			return nil, fmt.Sprintf("this computer has no model provider named %q; see: groundstop provider ls", name)
		}
		return &p, ""
	}
	var local, up []provider.Provider
	for _, p := range list {
		if p.Remote {
			continue
		}
		local = append(local, p)
		if running(p.Name) {
			up = append(up, p)
		}
	}
	// The default of config.toml's [models] table settles what the
	// running servers do not: none, or several, of them (SPEC 8.1). One
	// that is not running yet is used all the same: the sandbox reaches it
	// once it has started.
	def, hasDefault := provider.Default(local)
	switch {
	case len(local) == 0:
		return nil, "this computer has no local model provider; add one with: groundstop provider add"
	case len(local) == 1:
		return &local[0], ""
	case len(up) == 1:
		return &up[0], ""
	case len(up) == 0 && hasDefault:
		return &def, ""
	case len(up) == 0:
		return nil, "this computer has several local model providers and Groundstop runs none of them; start the one to use (groundstop provider start <name>), name one in the sandbox file (model.provider), or name a default in config.toml ([models] default)"
	}
	if hasDefault {
		for _, p := range up {
			if p.Name == def.Name {
				return &def, ""
			}
		}
	}
	names := make([]string, len(up))
	for i, p := range up {
		names[i] = p.Name
	}
	return nil, "Groundstop runs the model servers of " + strings.Join(names, " and ") + "; name the one to use in the sandbox file (model.provider)"
}

// clip cuts guest text to at most max bytes.
func clip(s string, max int) string {
	if len(s) > max {
		return strings.ToValidUTF8(s[:max], "")
	}
	return s
}

// Message hands a message from the user to the agent. It reports false
// when the machine is not running.
func (s *Supervisor) Message(text string) bool {
	s.mu.Lock()
	w := s.writer
	running := s.state.Machine == store.MachineRunning
	s.mu.Unlock()
	if w == nil || !running {
		return false
	}
	s.say(w, text)
	return true
}

// say hands the agent a message and writes it into the event log first, so
// the log holds both sides of the conversation in order. The text is the
// user's, not the guest's, and is recorded as the host's.
func (s *Supervisor) say(w *guest.Writer, text string) {
	s.record(event.TypeUserMessage, map[string]any{"text": text}, nil)
	s.send(w, guest.Message{Type: "message", Text: text})
}

// send queues a message for the guest and records it if the guest is not
// reading.
func (s *Supervisor) send(w *guest.Writer, msg any) {
	if err := w.Send(msg); errors.Is(err, guest.ErrNotReading) {
		s.record(event.TypeLimitHit, map[string]any{
			"bound": guest.BoundSendQueue, "count": 1, "limit": s.meta.Limits.Normalized().SendQueue,
		}, nil)
	}
}

// ---- state ----

// record appends one event. A failure to write the log is reported on the
// supervisor's own log and does not stop the sandbox.
func (s *Supervisor) record(typ string, host, guestValues map[string]any) {
	ev, err := s.events.Append(typ, host, guestValues)
	if err != nil {
		s.logf.Printf("event log: %v", err)
		return
	}
	if event.IsUse(typ) {
		s.lastUsed.Store(&ev.T)
	}
}

// setHostState records a state that the host determined itself.
func (s *Supervisor) setHostState(state, errText string, extra map[string]any) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.state.State, s.state.StateSource, s.state.Error = state, store.SourceHost, errText
	if store.Terminal(state) {
		s.state.Machine = store.MachineOff
		s.closed = true
	}
	host := map[string]any{"state": state, "source": store.SourceHost}
	if errText != "" {
		host["error"] = errText
	}
	for k, v := range extra {
		host[k] = v
	}
	s.record(event.TypeSandboxState, host, nil)
	s.mu.Unlock()
	s.writeState()
}

func (s *Supervisor) setFinalState(state, errText string, extra map[string]any) {
	s.setHostState(state, errText, extra)
}

// fail records the state failed and returns the reason as an error.
func (s *Supervisor) fail(reason string) error {
	s.setFinalState(store.StateFailed, reason, nil)
	return errors.New(reason)
}

// writeState writes state.json now.
func (s *Supervisor) writeState() {
	s.mu.Lock()
	st := s.snapshotLocked()
	s.dirty = false
	s.mu.Unlock()
	if err := store.WriteState(s.dir, st); err != nil {
		s.logf.Printf("write %s: %v", store.StateFile, err)
	}
}

// flushState writes state.json if an agent claim changed the state since
// the last write. Claims can arrive many times a second; the file is written
// at most a few times a second.
func (s *Supervisor) flushState() {
	s.mu.Lock()
	dirty := s.dirty
	s.mu.Unlock()
	if dirty {
		s.writeState()
	}
}

func (s *Supervisor) snapshotLocked() store.State {
	st := s.state
	st.Updated = store.Now()
	st.LastSeq = s.events.Seq()
	if t := s.lastUsed.Load(); t != nil {
		st.LastUsed = *t
	}
	return st
}

// Status returns the current state and counters.
func (s *Supervisor) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Status{State: s.snapshotLocked()}
	if s.reader != nil {
		out.GuestInput = s.reader.Stats()
	}
	return out
}

// ---- control socket ----

// serveControl opens the supervisor's control socket. The daemon uses it to
// ask for the status and to stop the sandbox. It is reachable only by the
// user: mode 0600 inside the state directory.
func (s *Supervisor) serveControl() (net.Listener, error) {
	path := filepath.Join(s.dir, store.ControlSocket)
	if err := statedir.CheckSocketPath(path); err != nil {
		return nil, err
	}
	// The lock is ours, so a socket file found here is left over from a
	// supervisor that is gone.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	srv := &http.Server{
		Handler:           http.HandlerFunc(s.handleControl),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// Long enough for the slowest answer: collecting or applying a
		// large workspace. The daemon bounds its own wait on each call.
		WriteTimeout: 5 * time.Minute,
		ErrorLog:     s.logf,
	}
	go func() { _ = srv.Serve(ln) }()
	return ln, nil
}
