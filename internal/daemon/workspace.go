package daemon

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/flock"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/supervisor"
	"github.com/outback-yak/groundstop/internal/workspace"
)

// The workspace behind the API: change sets, their review and their
// application (SPEC 6, docs/API.md).
//
// A running sandbox's supervisor owns its change sets, so its routes go
// through the supervisor. A stopped sandbox has none: the daemon then takes
// the sandbox's lock, which makes it the one process working on the
// directory, and does the work itself.

// Time the supervisor gets for each kind of work.
const (
	wsQuick = 30 * time.Second
	wsLong  = 5 * time.Minute
)

// typeWorkspaceDiscarded is the event of a dropped change set (docs/API.md).
const typeWorkspaceDiscarded = "workspace.discarded"

// registerWorkspace adds the routes.
func (d *Daemon) registerWorkspace() {
	d.sandboxRoutes["changes"] = d.routeChanges
	d.sandboxRoutes["collect"] = func(w http.ResponseWriter, r *http.Request, id string, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if !method(w, r, http.MethodPost) {
			return
		}
		d.wsAnswer(w, id, wsLong,
			func(c *supervisor.Client) (any, error) { return c.WorkspaceCollect() },
			func(*wsLocal) (any, error) {
				return nil, &api.Error{Status: http.StatusConflict, Code: api.CodeSandboxStopped,
					Message: "the sandbox is not running; its last change set was collected when it stopped. Start it with: groundstop sandbox start " + id}
			})
	}
}

// routeChanges serves GET changes and the routes under changes/{n}.
func (d *Daemon) routeChanges(w http.ResponseWriter, r *http.Request, id string, rest []string) {
	if len(rest) == 0 {
		if method(w, r, http.MethodGet) {
			d.wsAnswer(w, id, wsQuick,
				func(c *supervisor.Client) (any, error) { return c.WorkspaceChanges() },
				func(l *wsLocal) (any, error) { return l.ws.Listing() })
		}
		return
	}
	if len(rest) != 2 {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
		return
	}
	n, err := strconv.Atoi(rest[0])
	if err != nil || n < 1 || strconv.Itoa(n) != rest[0] {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "a change set is named by its number")
		return
	}
	q := r.URL.Query()
	switch rest[1] {
	case "diff":
		if method(w, r, http.MethodGet) {
			d.wsAnswer(w, id, wsQuick,
				func(c *supervisor.Client) (any, error) { return c.WorkspaceDiff(n, q.Get("path")) },
				func(l *wsLocal) (any, error) { return l.ws.Diff(n, q.Get("path")) })
		}
	case "file":
		if !method(w, r, http.MethodGet) {
			return
		}
		type file struct {
			b   []byte
			typ string
		}
		v, err := d.wsRun(id, wsQuick,
			func(c *supervisor.Client) (any, error) {
				b, typ, err := c.WorkspaceFile(n, q.Get("path"), q.Get("side"))
				return file{b, typ}, err
			},
			func(l *wsLocal) (any, error) {
				b, typ, err := l.ws.File(n, q.Get("path"), q.Get("side"))
				return file{b, typ}, err
			})
		if err != nil {
			wsWriteError(w, err)
			return
		}
		f := v.(file)
		// The bytes are the guest's. They are shown, never run: the
		// browser gets no say in their type and no rights for them.
		h := w.Header()
		h.Set("Content-Type", f.typ)
		h.Set("Content-Security-Policy", "sandbox")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(f.b)
	case "apply":
		if !method(w, r, http.MethodPost) {
			return
		}
		var req api.ApplyRequest
		if !decodeBody(w, r, &req, true) {
			return
		}
		d.wsAnswer(w, id, wsLong,
			func(c *supervisor.Client) (any, error) { return c.WorkspaceApply(n, req) },
			func(l *wsLocal) (any, error) {
				res, applied, err := l.ws.Apply(n, req.Release, req.Only, "user")
				if err != nil {
					return nil, err
				}
				l.record(event.TypeWorkspaceApplied, applied.Event())
				return res, l.save()
			})
	case "discard":
		if !method(w, r, http.MethodPost) {
			return
		}
		d.wsAnswer(w, id, wsQuick,
			func(c *supervisor.Client) (any, error) { return c.WorkspaceDiscard(n) },
			func(l *wsLocal) (any, error) {
				if err := l.ws.Discard(n); err != nil {
					return nil, err
				}
				l.record(typeWorkspaceDiscarded, map[string]any{"n": n})
				return api.Discarded{Discarded: true}, l.save()
			})
	default:
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
	}
}

// wsLocal is a stopped sandbox whose lock the daemon holds.
type wsLocal struct {
	d   *Daemon
	id  string
	dir string
	ws  *workspace.Workspace
	seq uint64
}

// record appends an event to the sandbox's log. Holding the lock makes the
// daemon the log's one writer.
func (l *wsLocal) record(typ string, host map[string]any) {
	log, err := event.Open(l.dir, l.id, event.Options{MaxBytes: l.d.opt.EventLogBytes})
	if err != nil {
		l.d.log.Warn("open the event log", "sandbox", l.id, "err", err)
		return
	}
	defer log.Close()
	if _, err := log.Append(typ, host, nil); err != nil {
		l.d.log.Warn("record a workspace event", "sandbox", l.id, "err", err)
	}
	l.seq = log.Seq()
}

// save makes the sandbox's Changes state what the change sets on disk say.
func (l *wsLocal) save() error {
	status, err := l.ws.Status()
	if err != nil {
		return err
	}
	st, err := store.ReadState(l.dir)
	if err != nil {
		return err
	}
	st.Changes = &status
	if l.seq > st.LastSeq {
		st.LastSeq = l.seq
	}
	st.Updated = store.Now()
	return store.WriteState(l.dir, st)
}

// wsRun does one piece of workspace work: through the supervisor when one
// holds the sandbox's lock, or here, holding the lock, when none does.
func (d *Daemon) wsRun(id string, timeout time.Duration, remote func(*supervisor.Client) (any, error), local func(*wsLocal) (any, error)) (any, error) {
	if _, err := d.inspect(id, false); err != nil { // a dead supervisor is recorded first
		return nil, &api.Error{Status: http.StatusNotFound, Code: api.CodeNotFound, Message: "no such sandbox"}
	}
	dir := d.layout.Sandbox(id)
	lock, err := flock.TryLock(filepath.Join(dir, store.LockFile))
	if errors.Is(err, flock.ErrLocked) {
		v, err := remote(supervisor.NewClient(dir, timeout))
		if errors.Is(err, supervisor.ErrNoSupervisor) {
			return nil, &api.Error{Status: http.StatusConflict, Code: api.CodeSandboxRunning,
				Message: "the sandbox is starting or stopping; try again in a moment"}
		}
		return v, err
	}
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	spec, err := store.ReadSpec(dir)
	if err != nil {
		return nil, err
	}
	rules := workspace.RulesFor(spec.Workspace.Source, spec.Workspace.Exclude)
	return local(&wsLocal{d: d, id: id, dir: dir, ws: workspace.New(dir, spec.Workspace.Source, rules)})
}

// wsAnswer runs wsRun and answers with its JSON.
func (d *Daemon) wsAnswer(w http.ResponseWriter, id string, timeout time.Duration, remote func(*supervisor.Client) (any, error), local func(*wsLocal) (any, error)) {
	v, err := d.wsRun(id, timeout, remote, local)
	if err != nil {
		wsWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func wsWriteError(w http.ResponseWriter, err error) {
	var e *api.Error
	if !errors.As(err, &e) {
		e = workspace.APIError(err)
	}
	writeAPIError(w, e)
}
