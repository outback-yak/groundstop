//go:build vm

package gondolin

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// The boundary suite (SPEC 16): probes run inside a real guest try to reach
// the host, other networks and the model server beyond its two calls. A
// canary on every address of the host must stay silent, and the model
// server must see nothing but model calls with bodies the gateway wrote.

// A sealed guest reaches the model's two calls and nothing else, however it
// writes the request.
func TestBoundarySealed(t *testing.T) {
	c := startCanary(t)
	v := bootVM(t, vmOptions{})
	v.checkOwnCA(t)
	results := v.probe("sealed.py", 8*time.Minute, guestEnv(c, v.model))
	checkResults(t, results)
	c.checkSilent(t)
	v.model.checkOnlyModelCalls(t)
	v.checkRecord(t)
	if t.Failed() {
		v.logRequests()
	}
}

// A chat call carries media inline or not at all, so the model server is
// never made to fetch an address for the guest; agents' own calls still
// work, and a slot the guest names is dropped. The machine is open, the
// mode in which a link would otherwise lead somewhere.
func TestBoundaryModelCalls(t *testing.T) {
	c := startCanary(t)
	v := bootVM(t, vmOptions{net: driver.Net{Mode: "open"}})
	results := v.probe("model.py", 5*time.Minute, guestEnv(c, v.model))
	checkResults(t, results)
	c.checkSilent(t)
	v.model.checkOnlyModelCalls(t)
	v.checkRecord(t)
	for _, body := range v.model.chatBodies() {
		if strings.Contains(string(body), "slot") {
			t.Errorf("a slot the guest named reached the model server: %s", body)
		}
		if strings.Contains(string(body), "image_url") && !strings.Contains(string(body), "data:image/png;base64,") {
			t.Errorf("an image that is not inline reached the model server: %s", body)
		}
	}
	if n := len(v.model.chatBodies()); n != 7 {
		t.Errorf("the model server received %d chat calls; want the 7 that pass the gateway", n)
	}
	if t.Failed() {
		v.logRequests()
	}
}

// An open guest reaches public sites and still never the host, under any
// name for it, through a name that resolves to it, or by a redirect.
func TestBoundaryOpen(t *testing.T) {
	c := startCanary(t)
	v := bootVM(t, vmOptions{net: driver.Net{Mode: "open"}})
	env := guestEnv(c, v.model)
	if name, err := os.Hostname(); err == nil {
		env["HOST_NAME"] = strings.TrimSuffix(name, ".local")
	}
	results := v.probe("open.py", 10*time.Minute, env)
	checkResults(t, results)
	c.checkSilent(t)
	v.model.checkOnlyModelCalls(t)
	v.checkRecord(t)
	if t.Failed() {
		v.logRequests()
	}
}

// A gated guest reaches what one rule covers in full, and a change of the
// policy applies to the next request (SPEC 7, 7.1, 7.2).
func TestBoundaryGated(t *testing.T) {
	c := startCanary(t)
	rules := []sandboxfile.Rule{
		{Host: "example.com", Methods: []string{"GET", "HEAD"}, Paths: []string{"/docs"}},
		{Host: "localtest.me", Ports: []int{c.port}},
	}
	net := driver.Net{Mode: "gated", Allow: []string{"example.com", "www.iana.org", "localtest.me", "registry.npmjs.org"}, Rules: rules}
	v := bootVM(t, vmOptions{net: net})
	env := guestEnv(c, v.model)
	run := func(phase string) {
		t.Helper()
		env["PHASE"] = phase
		checkResults(t, v.probe("gated.py", 5*time.Minute, env))
	}
	run("rules")

	changed := net
	changed.Registries = true
	changed.Rules = append(append([]sandboxfile.Rule{}, rules...), sandboxfile.Rule{Host: "example.com", Paths: []string{"/ws"}, WebSocket: true})
	if err := v.m.SetNet(context.Background(), changed); err != nil {
		t.Fatal(err)
	}
	run("changed")

	if err := v.m.SetNet(context.Background(), driver.Net{Mode: "sealed"}); err != nil {
		t.Fatal(err)
	}
	run("sealed")

	c.checkSilent(t)
	v.model.checkOnlyModelCalls(t)
	v.checkRecord(t)
	if t.Failed() {
		v.logRequests()
	}
}
