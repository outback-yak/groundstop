package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/workspace"
)

// The workspace: what goes into the guest as a snapshot and comes out as
// change sets (SPEC 6). The work itself is package workspace's; this file
// decides when it happens, keeps one collection or apply at a time, records
// the events and keeps the sandbox's Changes state true.

// Routes of the control socket for the workspace. Private, like the rest.
const (
	routeWsChanges = "/workspace/changes"
	routeWsCollect = "/workspace/collect"
	routeWsDiff    = "/workspace/diff"
	routeWsFile    = "/workspace/file"
	routeWsApply   = "/workspace/apply"
	routeWsDiscard = "/workspace/discard"
)

// typeWorkspaceDiscarded is the event of a dropped change set (docs/API.md).
const typeWorkspaceDiscarded = "workspace.discarded"

// diskReserve is the free space a collection leaves the host (SPEC 11). A
// collection can bring up to 2 GiB out of the guest.
const diskReserve = 2 << 30

// turnCollectTimeout bounds a collection made when the agent ends a turn.
const turnCollectTimeout = 2 * time.Minute

// wsRuntime is what the workspace keeps while a supervisor lives: a gate
// that lets one collection, apply or discard run at a time, and whether the
// agent worked since the last collection.
type wsRuntime struct {
	gate    chan struct{}
	mu      sync.Mutex
	working bool
}

// wsRuntimes holds each supervisor's wsRuntime. A process has one
// supervisor; tests make several.
var wsRuntimes sync.Map

func (s *Supervisor) wsRT() *wsRuntime {
	v, _ := wsRuntimes.LoadOrStore(s, &wsRuntime{gate: make(chan struct{}, 1)})
	return v.(*wsRuntime)
}

func (rt *wsRuntime) lock(ctx context.Context) error {
	select {
	case rt.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (rt *wsRuntime) unlock() { <-rt.gate }

// snapshot reports whether the sandbox has a copied workspace, which is
// what change sets need.
func (s *Supervisor) snapshot() bool {
	return !s.onHost && s.spec.Workspace.Source != "" && s.spec.Workspace.Mode != sandboxfile.ModeMount
}

func (s *Supervisor) workspace() *workspace.Workspace {
	return workspace.New(s.dir, s.spec.Workspace.Source, s.workspaceRules())
}

// workspaceRules are the rules of the sandbox's workspace: what is left
// out of it, and what is held.
func (s *Supervisor) workspaceRules() workspace.Rules {
	return workspace.RulesFor(s.spec.Workspace.Source, s.spec.Workspace.Exclude)
}

// refreshChanges sets the sandbox's Changes state from what is on disk.
func (s *Supervisor) refreshChanges(ws *workspace.Workspace) {
	st, err := ws.Status()
	if err != nil {
		s.logf.Printf("read the change sets: %v", err)
		return
	}
	s.update(func(state *store.State) { state.Changes = &st })
}

// registerWorkspace adds the workspace's routes to the control socket and
// what it does when the agent's state changes.
func (s *Supervisor) registerWorkspace() {
	rt := s.wsRT()
	s.handle(routeWsChanges, s.wsRoute(http.MethodGet, func(r *http.Request, ws *workspace.Workspace) (any, error) {
		return ws.Listing()
	}))
	s.handle(routeWsCollect, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			wsError(w, &api.Error{Status: http.StatusMethodNotAllowed, Code: api.CodeMethodNotAllowed, Message: "use POST"})
			return
		}
		m, _, ok := s.running()
		if !ok {
			wsError(w, &api.Error{Status: http.StatusConflict, Code: api.CodeSandboxStopped, Message: "the sandbox is not running, so there is nothing to collect"})
			return
		}
		if err := rt.lock(r.Context()); err != nil {
			return
		}
		defer rt.unlock()
		ws := s.workspace()
		if err := s.collect(r.Context(), m, ws, "user"); err != nil {
			wsError(w, err)
			return
		}
		l, err := ws.Listing()
		if err != nil {
			wsError(w, err)
			return
		}
		wsJSON(w, l)
	})
	s.handle(routeWsDiff, s.wsRoute(http.MethodGet, func(r *http.Request, ws *workspace.Workspace) (any, error) {
		n, err := wsN(r)
		if err != nil {
			return nil, err
		}
		return ws.Diff(n, r.URL.Query().Get("path"))
	}))
	s.handle(routeWsFile, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			wsError(w, &api.Error{Status: http.StatusMethodNotAllowed, Code: api.CodeMethodNotAllowed, Message: "use GET"})
			return
		}
		n, err := wsN(r)
		if err != nil {
			wsError(w, err)
			return
		}
		if err := rt.lock(r.Context()); err != nil {
			return
		}
		b, typ, err := s.workspace().File(n, r.URL.Query().Get("path"), r.URL.Query().Get("side"))
		rt.unlock()
		if err != nil {
			wsError(w, err)
			return
		}
		w.Header().Set("Content-Type", typ)
		_, _ = w.Write(b)
	})
	s.handle(routeWsApply, s.wsRoute(http.MethodPost, func(r *http.Request, ws *workspace.Workspace) (any, error) {
		n, err := wsN(r)
		if err != nil {
			return nil, err
		}
		var req api.ApplyRequest
		if r.ContentLength != 0 {
			dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				return nil, &api.Error{Status: http.StatusBadRequest, Code: api.CodeBadRequest, Message: "the request body is not valid: " + err.Error()}
			}
		}
		res, applied, err := ws.Apply(n, req.Release, req.Only, "user")
		if err != nil {
			return nil, err
		}
		s.record(event.TypeWorkspaceApplied, applied.Event(), nil)
		s.refreshChanges(ws)
		return res, nil
	}))
	s.handle(routeWsDiscard, s.wsRoute(http.MethodPost, func(r *http.Request, ws *workspace.Workspace) (any, error) {
		n, err := wsN(r)
		if err != nil {
			return nil, err
		}
		if err := ws.Discard(n); err != nil {
			return nil, err
		}
		s.record(typeWorkspaceDiscarded, map[string]any{"n": n}, nil)
		s.refreshChanges(ws)
		return api.Discarded{Discarded: true}, nil
	}))

	// When the agent ends a turn, what it made is collected.
	s.whenAgentState(func(state string) {
		rt.mu.Lock()
		switch state {
		case store.StateWorking:
			rt.working = true
			rt.mu.Unlock()
			return
		case store.StateIdle:
			if !rt.working {
				rt.mu.Unlock()
				return
			}
			rt.working = false
		default:
			rt.mu.Unlock()
			return
		}
		rt.mu.Unlock()
		m, _, ok := s.running()
		if !ok || !s.snapshot() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), turnCollectTimeout)
		defer cancel()
		if err := rt.lock(ctx); err != nil {
			return
		}
		defer rt.unlock()
		if err := s.collect(ctx, m, s.workspace(), "turn"); err != nil {
			s.logf.Printf("collect the workspace after a turn: %v", err)
		}
	})
}

// wsRoute wraps a workspace route that answers JSON: the method is checked,
// and the work runs alone.
func (s *Supervisor) wsRoute(method string, fn func(*http.Request, *workspace.Workspace) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			wsError(w, &api.Error{Status: http.StatusMethodNotAllowed, Code: api.CodeMethodNotAllowed, Message: "use " + method})
			return
		}
		rt := s.wsRT()
		if err := rt.lock(r.Context()); err != nil {
			return
		}
		defer rt.unlock()
		v, err := fn(r, s.workspace())
		if err != nil {
			wsError(w, err)
			return
		}
		wsJSON(w, v)
	}
}

func wsN(r *http.Request) (int, error) {
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil || n < 1 {
		return 0, workspace.ErrStale
	}
	return n, nil
}

func wsJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func wsError(w http.ResponseWriter, err error) {
	var e *api.Error
	if !errors.As(err, &e) {
		e = workspace.APIError(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(api.ErrorBody{Error: e})
}

// collect copies the guest's workspace out and keeps what changed as the
// pending change set; with workspace.apply = "auto" it is applied at once
// (held files and conflicts wait). The caller holds the gate.
func (s *Supervisor) collect(ctx context.Context, m driver.Machine, ws *workspace.Workspace, reason string) error {
	if !s.snapshot() {
		return workspace.ErrNoBaseline
	}
	c, ok := m.(driver.Collector)
	if !ok {
		return &api.Error{Status: http.StatusNotImplemented, Code: api.CodeNotImplemented, Message: "this sandbox's driver cannot copy its workspace out"}
	}
	if free, err := workspace.FreeBytes(s.dir); err == nil && free < diskReserve {
		return &api.Error{Status: http.StatusInsufficientStorage, Code: api.CodeInternal,
			Message: "this computer has less than 2 GiB of free disk space; free some before collecting the workspace"}
	}
	dst := filepath.Join(s.dir, store.WorkspaceDir)
	notTaken, err := c.Collect(ctx, dst)
	if err != nil {
		return err
	}
	refused := make([]workspace.Refused, len(notTaken))
	for i, r := range notTaken {
		refused[i] = workspace.Refused{Path: r.Path, Why: r.Why}
	}
	res, err := ws.Collect(dst, reason, refused...)
	if err != nil {
		return err
	}
	if res.Dropped > 0 {
		s.logf.Printf("collection: %d entries of the guest's workspace were refused (see the change set's record)", res.Dropped)
	}
	if res.N > 0 {
		s.record(event.TypeWorkspaceChangeset, res.Event(reason), nil)
		if s.spec.Workspace.Apply == sandboxfile.ApplyAuto {
			if _, applied, err := ws.Apply(res.N, nil, nil, "auto"); err != nil {
				s.logf.Printf("apply the change set automatically: %v", err)
			} else {
				s.record(event.TypeWorkspaceApplied, applied.Event(), nil)
			}
		}
	}
	s.refreshChanges(ws)
	return nil
}

// workspaceBefore runs after the machine is created and before it starts.
// The first time, the driver copies the project folder in when the machine
// starts, so the baseline is made now, from the host's own files. A sandbox
// started again keeps its baseline: its workspace is not copied in again.
func (s *Supervisor) workspaceBefore(ctx context.Context) error {
	if !s.snapshot() {
		return nil
	}
	ws := s.workspace()
	if !workspace.HasBaseline(s.dir) {
		b, err := workspace.MakeBaseline(s.spec.Workspace.Source, s.workspaceRules())
		if err != nil {
			return err
		}
		if err := b.Write(s.dir); err != nil {
			return err
		}
		files, bytes := b.Files()
		s.record(event.TypeWorkspaceBaseline, map[string]any{"files": files, "bytes": bytes}, nil)
	}
	s.refreshChanges(ws)
	return nil
}

// workspaceFinal runs when the sandbox is asked to stop, while the machine
// is still on: what the agent made is taken out before it is shut down.
func (s *Supervisor) workspaceFinal(ctx context.Context, m driver.Machine) {
	if !s.snapshot() {
		return
	}
	if _, ok := m.(driver.Collector); !ok {
		return
	}
	collectCtx, cancel := context.WithTimeout(ctx, collectGrace)
	defer cancel()
	rt := s.wsRT()
	if err := rt.lock(collectCtx); err != nil {
		s.logf.Printf("collect the workspace: another collection did not finish in time")
		return
	}
	defer rt.unlock()
	if err := s.collect(collectCtx, m, s.workspace(), "stopped"); err != nil {
		s.logf.Printf("collect the workspace: %v", err)
	}
}

// protectedPaths lists the paths a live mount must present read-only.
func (s *Supervisor) protectedPaths() []string {
	return workspace.ProtectedNames(s.workspaceRules())
}
