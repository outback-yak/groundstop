package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
)

// What the daemon knows about a sandbox's supervisor.
const (
	supervisorRunning      = "running"
	supervisorGone         = "gone"
	supervisorUnresponsive = "unresponsive"
)

// controlTimeout bounds every question the daemon asks a supervisor. A
// supervisor that hangs costs a request this long and no more.
const controlTimeout = time.Second

var errNotFound = errors.New("no such sandbox")

// inspect describes one sandbox from its directory and its supervisor. It
// keeps nothing: every call looks again.
func (d *Daemon) inspect(id string, detail bool) (api.Sandbox, error) {
	if !statedir.ValidID(id) {
		return api.Sandbox{}, errNotFound
	}
	dir := d.layout.Sandbox(id)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return api.Sandbox{}, errNotFound
	}
	sb := api.Sandbox{ID: id}

	meta, err := store.ReadMeta(dir)
	if err != nil || meta.ID != id {
		// The directory is there but its record cannot be read. Show it
		// rather than hide it, so the user can remove it.
		sb.State, sb.StateSource, sb.Machine = store.StateFailed, store.SourceHost, store.MachineOff
		sb.Supervisor = supervisorGone
		sb.Error = "the sandbox record cannot be read"
		return sb, nil
	}
	sb.Driver, sb.Created = meta.Driver, meta.Created
	onHost := false
	if info, ok := drivers.Lookup(meta.Driver); ok {
		sb.Isolation, onHost = string(info.Isolation), info.Host
		if info.Warning != "" {
			sb.Warnings = append(sb.Warnings, info.Warning)
		}
	}

	spec, err := store.ReadSpec(dir)
	if err == nil {
		sb.NetworkMode = spec.Network.Mode
		sb.Project = spec.Workspace.Source
		sb.Provider = spec.Model.Provider
	} else {
		spec = nil
	}
	sb.Name, sb.NameSource = sandboxName(dir, spec)
	if detail {
		sb.File, sb.AcceptedHash = meta.File, meta.AcceptedHash
		sb.Spec = spec
	}

	st, err := supervisor.NewClient(dir, controlTimeout).Status()
	switch {
	case err == nil:
		sb.Supervisor = supervisorRunning
		fill(&sb, st.State)
		if detail {
			sb.GuestInput = &st.GuestInput
		}
	case errors.Is(err, supervisor.ErrNoSupervisor):
		state, sup := d.settle(dir, id)
		sb.Supervisor = sup
		fill(&sb, state)
	default:
		// Something holds the socket and does not answer in time.
		sb.Supervisor = supervisorUnresponsive
		state, _ := store.ReadState(dir)
		fill(&sb, state)
		sb.Warnings = append(sb.Warnings, "the supervisor did not answer; the state shown is the last one it wrote")
	}
	if sb.LastUsed == "" {
		sb.LastUsed = d.lastUses.read(dir, id, sb.LastSeq)
	}
	if sb.LastUsed == "" {
		sb.LastUsed = sb.Created
	}
	// An agent on this computer has no network policy, whatever its file or
	// an older state says (SPEC 14.1).
	if onHost {
		sb.NetworkMode = store.NetUnrestricted
	}
	return sb, nil
}

func fill(sb *api.Sandbox, st store.State) {
	sb.State, sb.StateSource, sb.Error = st.State, st.StateSource, st.Error
	sb.Machine, sb.LastSeq, sb.LastUsed = st.Machine, st.LastSeq, st.LastUsed
	sb.Thinking, sb.ApprovalMode, sb.Approvals, sb.AutoCompaction = st.Thinking, st.ApprovalMode, st.Approvals, st.AutoCompaction
	sb.Activity, sb.Usage, sb.Network, sb.Changes = st.Activity, st.Usage, st.Net, st.Changes
	if st.Provider != "" || st.ModelProblem != "" {
		sb.Provider, sb.ModelProblem = st.Provider, st.ModelProblem
	}
	if st.Changes != nil {
		sb.PendingChanges = st.Changes.Pending
	}
	if st.Net != nil && st.Net.Mode != "" {
		sb.NetworkMode = st.Net.Mode // the policy as it is now, not as the sandbox file had it
	}
	if sb.Supervisor != supervisorGone {
		sb.SupervisorPID = st.SupervisorPID
	}
	if sb.State == "" {
		sb.State, sb.StateSource = store.StateStarting, store.SourceHost
	}
	if sb.Machine == "" {
		sb.Machine = store.MachineOff
	}
}

// lastUses remembers when sandboxes were last used, as their event logs say:
// for records written before state.json kept it, and supervisors that still
// run an older release. A log is read again only once it has grown.
type lastUses struct {
	mu   sync.Mutex
	seen map[string]lastUse
}

type lastUse struct {
	seq uint64
	t   string
}

func (l *lastUses) read(dir, id string, seq uint64) string {
	l.mu.Lock()
	known, ok := l.seen[id]
	l.mu.Unlock()
	if ok && known.seq == seq {
		return known.t
	}
	t, err := event.LastUse(dir)
	if err != nil {
		return known.t
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = map[string]lastUse{}
	}
	l.seen[id] = lastUse{seq: seq, t: t}
	return t
}

func (l *lastUses) forget(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, id)
}

// settle finds out what a sandbox with no listening supervisor is: one
// whose supervisor is starting or finishing, or one whose supervisor is
// gone. In the second case it makes the record true.
func (d *Daemon) settle(dir, id string) (store.State, string) {
	lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
	if err != nil {
		// The lock is held: a supervisor process exists. It has not opened
		// its socket yet, or has already closed it on its way out.
		st, _ := store.ReadState(dir)
		if store.Terminal(st.State) {
			return st, supervisorGone
		}
		return st, supervisorRunning
	}
	defer lock.Close()

	// The lock is ours, so no supervisor exists for this sandbox.
	st, err := store.ReadState(dir)
	if err == nil && store.Terminal(st.State) {
		return st, supervisorGone
	}
	// The supervisor exited without stopping the sandbox: it crashed or was
	// killed, and the machine died with it. Holding the lock makes this
	// process the log's one writer for a moment, so it can say so there.
	st.State, st.StateSource = store.StateFailed, store.SourceHost
	st.Error = supervisor.ErrSupervisorDied
	st.Machine = store.MachineOff
	st.Updated = store.Now()
	if log, err := event.Open(dir, id, event.Options{MaxBytes: d.opt.EventLogBytes}); err == nil {
		if _, err := log.Append(event.TypeSandboxState, map[string]any{
			"state": store.StateFailed, "source": store.SourceHost, "error": st.Error,
		}, nil); err != nil {
			d.log.Warn("record a dead supervisor", "sandbox", id, "err", err)
		}
		st.LastSeq = log.Seq()
		log.Close()
	} else {
		d.log.Warn("open the event log of a dead sandbox", "sandbox", id, "err", err)
	}
	if err := store.WriteState(dir, st); err != nil {
		d.log.Warn("write state of a dead sandbox", "sandbox", id, "err", err)
	}
	_ = os.Remove(filepath.Join(dir, store.ControlSocket))
	d.log.Info("supervisor found dead", "sandbox", id)
	return st, supervisorGone
}

// list describes every sandbox in the state directory.
func (d *Daemon) list() []api.Sandbox {
	entries, err := os.ReadDir(d.layout.Sandboxes())
	if err != nil {
		return []api.Sandbox{}
	}
	out := make([]api.Sandbox, 0, len(entries))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !statedir.ValidID(id) {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			sb, err := d.inspect(id, false)
			if err != nil {
				return
			}
			mu.Lock()
			out = append(out, sb)
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Created != out[j].Created {
			return out[i].Created < out[j].Created
		}
		return out[i].ID < out[j].ID
	})
	return out
}
