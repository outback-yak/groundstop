package daemon

import (
	"net/http"
	"sort"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/store"
	"github.com/outback-yak/groundstop/internal/version"
)

// The host behind the API: the overview, model downloads, the folder chooser, the host's settings and the doctor (docs/API.md).
//
// Like the rest of the daemon, these keep nothing that can go stale: every
// answer is read from the state directory, the system and the model
// servers at the moment it is asked for.

// registerHost adds the routes.
func (d *Daemon) registerHost() {
	d.routes["overview"] = func(w http.ResponseWriter, r *http.Request, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if method(w, r, http.MethodGet) {
			d.handleOverview(w, r)
		}
	}
	d.routes["host"] = func(w http.ResponseWriter, r *http.Request, rest []string) {
		switch {
		case len(rest) == 1 && rest[0] == "choose-folder":
			if method(w, r, http.MethodPost) {
				d.handleChooseFolder(w, r)
			}
		case len(rest) == 1 && rest[0] == "settings":
			if method(w, r, http.MethodGet, http.MethodPut) {
				d.handleHostSettings(w, r)
			}
		default:
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
		}
	}
	d.routes["doctor"] = func(w http.ResponseWriter, r *http.Request, rest []string) {
		if len(rest) != 0 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if method(w, r, http.MethodGet) {
			writeJSON(w, http.StatusOK, d.doctor(r.Context()))
		}
	}
	d.routes["leftovers"] = func(w http.ResponseWriter, r *http.Request, rest []string) {
		if len(rest) != 1 {
			writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
			return
		}
		if method(w, r, http.MethodDelete) {
			d.handleRemoveLeftover(w, rest[0])
		}
	}
}

// activityLength is how many events the overview's feed shows.
const activityLength = 50

func (d *Daemon) handleOverview(w http.ResponseWriter, r *http.Request) {
	out := api.Overview{
		Host: api.OverviewHost{Info: hostinfo.Read()},
		Daemon: api.OverviewDaemon{
			Version: version.Version, API: version.API,
			Started:       store.FormatTime(d.started),
			UptimeSeconds: int64(time.Since(d.started).Seconds()),
			StateDir:      d.layout.Root,
		},
		Sandboxes: api.OverviewSandboxes{ByState: map[string]int{}},
		Providers: []api.Provider{},
		Activity:  []api.Activity{},
	}
	if disk, err := hostinfo.DiskOf(d.layout.Root); err == nil {
		out.Host.Disk = disk
	}
	if d.driver != nil {
		out.Daemon.Driver, out.Daemon.Isolation = d.driver.Name, string(d.driver.Isolation)
		out.Daemon.Warnings = d.driverWarnings()
	}

	// The providers are asked while the sandboxes are read.
	providers := make(chan []api.Provider, 1)
	go func() {
		list, err := provider.All(d.layout.ConfigFile())
		if err != nil {
			providers <- nil
			return
		}
		providers <- d.describeAll(r.Context(), list)
	}()

	sandboxes := d.list()
	names := make(map[string]string, len(sandboxes))
	for _, sb := range sandboxes {
		names[sb.ID] = sb.Name
		out.Sandboxes.Total++
		out.Sandboxes.ByState[sb.State]++
		if sb.Machine == store.MachineRunning {
			out.Sandboxes.Running++
		}
		t := &out.Totals
		if n := sb.Network; n != nil {
			t.RequestsReached += n.Reached
			t.RequestsBlocked += n.Blocked
			t.ModelCalls += n.ModelCalls
		}
		if u := sb.Usage; u != nil {
			t.InputTokens += u.InputTokens
			t.OutputTokens += u.OutputTokens
			t.CachedTokens += u.CachedTokens
			t.Turns += u.Turns
			t.ToolCalls += u.ToolCalls
		}
		if c := sb.Changes; c != nil {
			t.ChangesPending += int64(c.Pending)
			t.ChangesHeld += int64(c.Held)
		}
		t.ApprovalsWaiting += int64(len(sb.Approvals))
	}
	out.Activity = d.activity(sandboxes, names)
	if list := <-providers; list != nil {
		out.Providers = list
	}
	writeJSON(w, http.StatusOK, out)
}

// activity is the latest events across every sandbox, newest first.
func (d *Daemon) activity(sandboxes []api.Sandbox, names map[string]string) []api.Activity {
	all := []api.Activity{}
	for _, sb := range sandboxes {
		for _, ev := range tailEvents(d.layout.Sandbox(sb.ID), activityLength) {
			text, guestText := describeEvent(ev)
			entry := api.Activity{
				T: ev.T, Sandbox: sb.ID, Name: names[sb.ID], Type: ev.Type,
				Text: text, GuestText: guestText,
			}
			if ev.Type == event.TypeNetDecision {
				entry.Decision = "deny"
				if d, _ := ev.Data["decision"].(string); d == "allow" {
					entry.Decision = "allow"
				}
			}
			all = append(all, entry)
		}
	}
	// Times are written in one fixed-width form, so they sort as text.
	sort.SliceStable(all, func(i, j int) bool { return all[i].T > all[j].T })
	if len(all) > activityLength {
		all = all[:activityLength]
	}
	return all
}
