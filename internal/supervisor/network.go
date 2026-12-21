package supervisor

// The sandbox's network while it runs: changing its policy and reading the
// record of what it asked for (SPEC 7).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/gateway"
	"github.com/outback-yak/groundstop/internal/store"
)

// routeNetwork changes the network policy of the running sandbox.
const routeNetwork = "/network"

// netChange puts changes of the policy in a row, so that the machine and
// the record end with the same one. There is one supervisor per process.
var netChange sync.Mutex

// registerNetwork adds the network's routes to the control socket.
func (s *Supervisor) registerNetwork() {
	s.handle(routeNetwork, s.handleNetwork)
}

// handleNetwork changes the policy: at once for the machine, in the kept
// state for later starts, in the event log, and in what the agent is told.
// It answers the policy and counts as they are afterwards.
func (s *Supervisor) handleNetwork(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req api.NetworkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "the request body is not valid: "+err.Error(), http.StatusBadRequest)
		return
	}
	if s.onHost {
		http.Error(w, "this agent runs on this computer, not in a sandbox: Groundstop has no network policy to change for it", http.StatusConflict)
		return
	}
	netChange.Lock()
	defer netChange.Unlock()

	s.mu.Lock()
	if s.closed || s.state.Net == nil {
		s.mu.Unlock()
		http.Error(w, "the sandbox is stopping", http.StatusConflict)
		return
	}
	next, err := ChangeNet(*s.state.Net, req)
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	changed := !SameNet(*s.state.Net, next)
	s.state.Net = &next
	m := s.machine
	s.mu.Unlock()

	if changed {
		// The machine first, so that nothing after the answer is decided by
		// the old policy. A machine that cannot change its policy while it
		// runs takes the new one at its next start.
		if setter, ok := m.(driver.NetSetter); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := setter.SetNet(ctx, s.driverNet(next)); err != nil {
				s.logf.Printf("change the machine's network policy: %v", err)
			}
			cancel()
		}
		s.record(event.TypePolicyChanged, PolicyEvent(next), nil)
		s.writeState()
		s.tellAgent(NetNote(next))
	}
	s.mu.Lock()
	out := *s.state.Net
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// driverNet is a policy as a driver takes it: the mode and the hosts are
// the sandbox's own by now, and the sandbox file's rules still narrow the
// hosts that are on the list (SPEC 7.1).
func (s *Supervisor) driverNet(n store.NetStatus) driver.Net {
	return driver.Net{
		Mode: n.Mode, Registries: n.Registries,
		Allow: append([]string{}, n.Allow...),
		Rules: gateway.RulesOn(n.Allow, s.spec.Network.Allow),
	}
}

// ChangeNet applies a change to a policy and checks the result. Counts are
// kept as they are.
func ChangeNet(cur store.NetStatus, req api.NetworkRequest) (store.NetStatus, error) {
	next := cur
	next.Allow = append([]string{}, cur.Allow...)
	if req.Mode != nil {
		if err := gateway.CheckMode(*req.Mode); err != nil {
			return cur, err
		}
		next.Mode = *req.Mode
	}
	if req.Allow != nil {
		allow, err := gateway.CheckAllow(*req.Allow)
		if err != nil {
			return cur, fmt.Errorf("allow: %w", err)
		}
		next.Allow = allow
	}
	if req.Registries != nil {
		next.Registries = *req.Registries
	}
	if next.Mode == "" {
		next.Mode = gateway.Sealed
	}
	return next, nil
}

// SameNet reports whether two states hold the same policy.
func SameNet(a, b store.NetStatus) bool {
	if a.Mode != b.Mode || a.Registries != b.Registries || len(a.Allow) != len(b.Allow) {
		return false
	}
	for i := range a.Allow {
		if a.Allow[i] != b.Allow[i] {
			return false
		}
	}
	return true
}

// PolicyEvent is the data of a policy.changed event.
func PolicyEvent(n store.NetStatus) map[string]any {
	allow := n.Allow
	if allow == nil {
		allow = []string{}
	}
	return map[string]any{"mode": n.Mode, "allow": allow, "registries": n.Registries}
}

// NetNote is what the agent is told when the user changes its network: one
// plain sentence about what it can reach now (SPEC 9.1).
func NetNote(n store.NetStatus) string {
	const prefix = "The user changed this sandbox's network policy. "
	const never = " The user's computer and private networks stay out of reach."
	switch n.Mode {
	case gateway.Open:
		return prefix + "It is now open: you can reach the model and any public host." + never
	case gateway.Gated:
		var parts []string
		if len(n.Allow) > 0 {
			hosts := n.Allow
			more := ""
			if len(hosts) > 20 {
				hosts, more = hosts[:20], fmt.Sprintf(" and %d more", len(n.Allow)-20)
			}
			parts = append(parts, "these hosts: "+strings.Join(hosts, ", ")+more)
		}
		if n.Registries {
			parts = append(parts, "the common package registries, for downloads only (GET and HEAD)")
		}
		if len(parts) == 0 {
			return prefix + "It is now gated with no hosts listed: you can reach the model and nothing else." + never
		}
		return prefix + "It is now gated: you can reach the model and " + strings.Join(parts, ", and ") +
			". Other requests are refused." + never
	default:
		return prefix + "It is now sealed: you can reach the model and nothing else."
	}
}
