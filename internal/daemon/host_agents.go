package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver/host"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/store"
)

// Agents on this computer itself (SPEC 14.1). A sandbox may ask for the host
// driver in place of the daemon's own, and then:
//
//   - the [host_agents] setting must be on: the user turned it on, in the
//     web app, the Mac app or with groundstop settings, after a warning;
//   - every start, the first and every later one, carries the token of a
//     host_confirmation_required answer, which holds the warning and the
//     folder: the interface showed both and the user confirmed. Nothing of
//     it is remembered, and a sandbox file cannot ask for it at all;
//   - one such agent at a time works in a folder.

// hostReadyFor is how long the answer to "can an agent run on this computer"
// is kept: finding Node.js runs the user's login shell.
const hostReadyFor = 30 * time.Second

type hostReadiness struct {
	mu    sync.Mutex
	at    time.Time
	err   error
	known bool
}

// hostReady says what stops an agent from running on this computer, or nil.
func (d *Daemon) hostReady(ctx context.Context) error {
	r := &d.hostReadiness
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.known && time.Since(r.at) < hostReadyFor {
		return r.err
	}
	r.err = checkHost(ctx)
	r.at, r.known = time.Now(), true
	return r.err
}

func checkHost(ctx context.Context) error {
	drv, err := drivers.Open(drivers.Host)
	if err != nil {
		return err
	}
	if c, ok := drv.(interface{ Check(context.Context) error }); ok {
		return c.Check(ctx)
	}
	return nil
}

// hostAgents is the setting and whether this computer can run such agents.
// The readiness is looked at only while the setting is on.
func (d *Daemon) hostAgents(ctx context.Context) api.HostAgents {
	out := api.HostAgents{Warning: hostWarning()}
	cfg, err := hostconfig.Load(d.layout.ConfigFile())
	if err != nil {
		out.Problem = err.Error()
		return out
	}
	out.Allowed = cfg.HostAgents.Allowed
	if !out.Allowed {
		return out
	}
	if err := d.hostReady(ctx); err != nil {
		out.Problem = err.Error()
		return out
	}
	out.Ready = true
	return out
}

// hostWarning is what the user reads before they confirm an agent on this
// computer, in every interface.
func hostWarning() string {
	return "The agent will run on this computer, not in a sandbox. It acts with your user's rights: it can read and change any of your files, " +
		"use your accounts and keys, and reach any address on the internet or your network. It works in the folder itself, so its changes land at once, " +
		"with no review. Groundstop does not limit or record what it does; the agent is only asked to stay in its folder."
}

// hostToken stands for the user's confirmation that an agent runs on this
// computer in folder, "" being a new, empty folder. It is not a secret: it
// shows that the request was made after the warning for that folder was
// shown, the way an acceptance hash does (SPEC 4.1).
func hostToken(folder string) string {
	sum := sha256.Sum256([]byte("groundstop-host-v1\x00" + folder))
	return hex.EncodeToString(sum[:])[:32]
}

// checkHostStart decides whether an agent may start on this computer in
// folder (the empty string for a new, empty one), for sandbox id ("" when
// it is new), with the user's confirmation token. It returns nil when it
// may.
func (d *Daemon) checkHostStart(ctx context.Context, folder, id, confirm string) *api.Error {
	status := d.hostAgents(ctx)
	switch {
	case !status.Allowed:
		return &api.Error{Status: http.StatusForbidden, Code: api.CodeHostAgentsOff,
			Message: "agents on this computer are switched off. Turn them on in the settings, after reading the warning, or with: groundstop settings host-agents on"}
	case !status.Ready:
		return &api.Error{Status: http.StatusServiceUnavailable, Code: api.CodeDriverUnavailable,
			Message: "an agent cannot run on this computer yet: " + status.Problem}
	}
	if folder != "" {
		for _, sb := range d.list() {
			if sb.ID != id && sb.Driver == host.Name && sb.Project == folder && sb.Machine == store.MachineRunning {
				return &api.Error{Status: http.StatusConflict, Code: api.CodeSandboxRunning,
					Message: fmt.Sprintf("the agent of sandbox %s already works on this computer in this folder; stop it first", sb.ID)}
			}
		}
	}
	token := hostToken(folder)
	if confirm == token {
		return nil
	}
	msg := "an agent on this computer runs without a sandbox; the user has to confirm it, every time it starts"
	if confirm != "" {
		msg = "the confirmation does not match this folder; nothing was started"
	}
	return &api.Error{Status: http.StatusConflict, Code: api.CodeHostConfirmationRequired, Message: msg,
		Host: &api.HostConfirmation{Folder: folder, Warning: hostWarning(), Token: token, Sandbox: id}}
}
