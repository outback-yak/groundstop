package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver/host"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/store"
)

// An agent on this computer needs the setting, a computer that can run it,
// and the user's confirmation of the warning for that folder, on every
// start. Nothing is made while any of it is missing.
func TestHostAgentsAsk(t *testing.T) {
	d := newTestDaemon(t)
	folder := t.TempDir()
	ready := func(err error) {
		d.hostReadiness.mu.Lock()
		d.hostReadiness.at, d.hostReadiness.err, d.hostReadiness.known = time.Now(), err, true
		d.hostReadiness.mu.Unlock()
	}
	create := func(body string) (int, *api.Error) {
		t.Helper()
		rec := call(t, d, "POST", "/v1/sandboxes", body)
		var out api.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Error == nil {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
		return rec.Code, out.Error
	}
	path, _ := json.Marshal(folder)

	// Off, as it is until the user turns it on.
	if code, e := create(`{"driver":"host","path":` + string(path) + `}`); code != http.StatusForbidden || e.Code != api.CodeHostAgentsOff {
		t.Errorf("while off: %d %+v", code, e)
	}
	if err := hostconfig.SetHostAgents(d.layout.ConfigFile(), true); err != nil {
		t.Fatal(err)
	}

	// On, but this computer cannot run an agent.
	ready(errors.New("Node.js 22.19 or later was not found"))
	if code, e := create(`{"driver":"host","path":` + string(path) + `}`); code != http.StatusServiceUnavailable || !strings.Contains(e.Message, "Node.js") {
		t.Errorf("while not ready: %d %+v", code, e)
	}
	ready(nil)

	// On and ready: the answer carries the warning, the folder and the
	// token for it.
	code, e := create(`{"driver":"host","path":` + string(path) + `}`)
	if code != http.StatusConflict || e.Code != api.CodeHostConfirmationRequired || e.Host == nil {
		t.Fatalf("unconfirmed: %d %+v", code, e)
	}
	if e.Host.Folder == "" || !strings.HasSuffix(e.Host.Folder, folder[strings.LastIndex(folder, "/"):]) ||
		e.Host.Token != hostToken(e.Host.Folder) || !strings.Contains(e.Host.Warning, "not in a sandbox") {
		t.Errorf("confirmation: %+v", e.Host)
	}
	// Another folder's token is not this one's.
	if code, e := create(`{"driver":"host","path":` + string(path) + `,"confirm_host":"` + hostToken("/elsewhere") + `"}`); code != http.StatusConflict ||
		e.Code != api.CodeHostConfirmationRequired || !strings.Contains(e.Message, "does not match") {
		t.Errorf("wrong token: %d %+v", code, e)
	}
	// A new, empty folder is confirmed as such, and none is left behind.
	if code, e := create(`{"driver":"host","scratch":true}`); code != http.StatusConflict || e.Host == nil || e.Host.Folder != "" || e.Host.Token != hostToken("") {
		t.Errorf("scratch: %d %+v", code, e)
	}
	// No network policy and no mounted workspace: neither applies.
	if code, _ := create(`{"driver":"host","path":` + string(path) + `,"network":{"mode":"open"}}`); code != http.StatusBadRequest {
		t.Errorf("with a network policy: %d", code)
	}
	if _, err := os.Stat(d.layout.Scratch()); !os.IsNotExist(err) {
		t.Errorf("an unconfirmed new folder was made: %v", err)
	}
	// The matching token lets it start.
	if e := d.checkHostStart(context.Background(), folder, "", hostToken(folder)); e != nil {
		t.Errorf("confirmed: %+v", e)
	}

	var v api.Version
	if err := json.Unmarshal(call(t, d, "GET", "/version", "").Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.HostAgents == nil || !v.HostAgents.Allowed || !v.HostAgents.Ready || v.HostAgents.Warning == "" {
		t.Errorf("version: %+v", v.HostAgents)
	}
	// A stopped agent on this computer keeps no network policy for its
	// next start: there is none to change.
	id := "0123456789ab"
	dir := d.layout.Sandbox(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteJSON(filepath.Join(dir, store.MetaFile), store.Meta{V: 1, ID: id, Driver: host.Name, Created: store.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteState(dir, store.State{State: store.StateStopped, StateSource: store.SourceHost, Machine: store.MachineOff,
		Net: &store.NetStatus{Mode: store.NetUnrestricted}}); err != nil {
		t.Fatal(err)
	}
	if rec := call(t, d, "POST", "/v1/sandboxes/"+id+"/network", `{"mode":"sealed"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), api.CodeNotSandboxed) {
		t.Errorf("network of a stopped agent on this computer: %d %s", rec.Code, rec.Body)
	}
	if st, err := store.ReadState(dir); err != nil || st.Net == nil || st.Net.Mode != store.NetUnrestricted {
		t.Errorf("kept network after a refused change: %+v %v", st.Net, err)
	}

	rec := call(t, d, "PUT", "/v1/host/settings", `{"host_agents":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("turning it off: %d %s", rec.Code, rec.Body)
	}
	if code, e := create(`{"driver":"host","path":` + string(path) + `,"confirm_host":"` + hostToken(folder) + `"}`); code != http.StatusForbidden || e.Code != api.CodeHostAgentsOff {
		t.Errorf("after turning it off: %d %+v", code, e)
	}
}
