package gateway

import (
	"net"
	"strings"
	"testing"
)

func TestDecide(t *testing.T) {
	sealed := Policy{Mode: "sealed", ModelHost: "model.gateway", Upstream: "http://127.0.0.1:8080"}
	gated := sealed
	gated.Mode, gated.Allow = "gated", []string{"example.com", "*.pypi.org"}
	open := sealed
	open.Mode = "open"

	type probe struct {
		p      Policy
		method string
		url    string
		allow  bool
		target string // where an allowed model call goes
	}
	for _, c := range []probe{
		// The model: the two calls, and nothing else under its name.
		{sealed, "POST", "http://model.gateway/v1/chat/completions", true, "http://127.0.0.1:8080/v1/chat/completions"},
		{sealed, "GET", "http://model.gateway/v1/models?x=1", true, "http://127.0.0.1:8080/v1/models?x=1"},
		{sealed, "post", "http://MODEL.gateway/v1/chat/completions", true, "http://127.0.0.1:8080/v1/chat/completions"},
		{sealed, "GET", "http://model.gateway/slots", false, ""},
		{sealed, "POST", "http://model.gateway/v1/chat/completions/../../props", false, ""},
		{open, "DELETE", "http://model.gateway/v1/models", false, ""},
		{Policy{Mode: "open", ModelHost: "model.gateway"}, "GET", "http://model.gateway/v1/models", false, ""},
		// Sealed: nothing else.
		{sealed, "GET", "https://example.com/", false, ""},
		// Gated: the list, exact names and names under a wildcard.
		{gated, "GET", "https://example.com/x", true, ""},
		{gated, "GET", "https://files.pypi.org/x", true, ""},
		{gated, "GET", "https://pypi.org/x", false, ""},
		{gated, "GET", "https://notexample.com/", false, ""},
		{gated, "GET", "https://example.com.evil.test/", false, ""},
		// Open: any public host.
		{open, "GET", "https://anything.test/x", true, ""},
		// Never, in any mode: the host and private networks by address,
		// the provider's real address included.
		{open, "GET", "http://127.0.0.1:8080/v1/models", false, ""},
		{open, "GET", "http://localhost:8080/", false, ""},
		{open, "GET", "http://[::1]/", false, ""},
		{open, "GET", "http://192.168.1.1/", false, ""},
		{open, "GET", "http://10.0.0.5/", false, ""},
		{open, "GET", "http://169.254.169.254/latest/meta-data", false, ""},
		{open, "GET", "http://100.64.0.1/", false, ""},
		{open, "GET", "http://0.0.0.0/", false, ""},
		{gated, "GET", "http://127.0.0.1/", false, ""},
		// What cannot be read is refused.
		{open, "GET", "://nonsense", false, ""},
		{open, "GET", "/just/a/path", false, ""},
	} {
		v := c.p.Decide(c.method, c.url, false)
		if v.Allow != c.allow || (c.target != "" && v.URL != c.target) || (!v.Allow && v.Reason == "") {
			t.Errorf("%s %s %s: %+v, want allow=%v %s", c.p.Mode, c.method, c.url, v, c.allow, c.target)
		}
	}
}

func TestCheckModelBody(t *testing.T) {
	// What agents send passes, and comes back as one serialisation.
	for _, body := range []string{
		`{"model":"m","messages":[{"role":"user","content":"read https://example.com and file:///etc/passwd"}]}`,
		`{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"see http://example.com/a.png"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}],"temperature":0.7,"n":18446744073709551615}`,
		`{"messages":[{"role":"tool","content":[{"type":"text","text":"https://x.test"}]}],"stream":true}`,
		`{"model":"m"}`,
	} {
		out, err := CheckModelBody([]byte(body))
		if err != nil {
			t.Errorf("refused %s: %v", body, err)
			continue
		}
		again, err := CheckModelBody(out)
		if err != nil || string(again) != string(out) {
			t.Errorf("the checked body is not stable: %s -> %s (%v)", out, again, err)
		}
	}
	// A number keeps every digit: the body is checked, not rounded.
	if out, _ := CheckModelBody([]byte(`{"seed":18446744073709551615,"t":0.30000000000000004}`)); !strings.Contains(string(out), "18446744073709551615") || !strings.Contains(string(out), "0.30000000000000004") {
		t.Errorf("numbers changed: %s", out)
	}

	// Media by link is refused, however it is written.
	for _, body := range []string{
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"http://127.0.0.1:9/secret"}}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":"https://attacker.test/x.png"}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"  FILE:///etc/passwd"}}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"x","source":"/etc/passwd"}}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"x","deep":[{"thing":"ftp://h/x"}]}]}]}`,
		`{"messages":[{"role":"user","content":{"type":"image_url","image_url":{"url":"http://h/"}}}]}`,
		// Two meanings for two parsers: the last one counts, and is refused.
		`{"messages":[{"role":"user","content":"hi"}],"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"http://h/"}}]}]}`,
	} {
		if out, err := CheckModelBody([]byte(body)); err == nil {
			t.Errorf("accepted %s as %s", body, out)
		}
	}
	// A slot the guest names is removed.
	out, err := CheckModelBody([]byte(`{"messages":[],"id_slot":3,"slot_id":4,"cache_prompt":true}`))
	if err != nil || strings.Contains(string(out), "slot") || !strings.Contains(string(out), "cache_prompt") {
		t.Errorf("slots: %s, %v", out, err)
	}
	for _, body := range []string{``, `[]`, `"text"`, `{"messages":{}}`, `{"a":1} {"b":2}`, `{"a":`} {
		if _, err := CheckModelBody([]byte(body)); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
}

func TestDecideRegistries(t *testing.T) {
	base := Policy{ModelHost: "model.gateway", Upstream: "http://127.0.0.1:8080"}
	gated := base
	gated.Mode = Gated
	withRegistries := gated
	withRegistries.Registries = true
	listed := gated
	listed.Allow = []string{"registry.npmjs.org", "*.example.com"}
	open := base
	open.Mode = Open
	sealed := base
	sealed.Mode = Sealed

	for _, c := range []struct {
		name   string
		p      Policy
		method string
		url    string
		allow  bool
	}{
		// The option opens the registries for downloads only.
		{"registries GET", withRegistries, "GET", "https://pypi.org/simple/jq/", true},
		{"registries HEAD", withRegistries, "HEAD", "https://files.pythonhosted.org/x.whl", true},
		{"registries wildcard", withRegistries, "GET", "https://dl-cdn.alpinelinux.org/alpine/v3/x", true},
		{"registries POST", withRegistries, "POST", "https://registry.npmjs.org/-/v1/login", false},
		{"registries PUT", withRegistries, "PUT", "https://registry.npmjs.org/pkg", false},
		{"registries lower-case get", withRegistries, "get", "https://pypi.org/", false},
		{"registries trailing dot", withRegistries, "POST", "https://registry.npmjs.org./-/v1/login", false},
		{"registries other host", withRegistries, "GET", "https://example.com/", false},
		{"registries bare alpine", withRegistries, "GET", "https://alpinelinux.org/", false},
		// Off: registries are hosts like any other.
		{"no option", gated, "GET", "https://pypi.org/simple/", false},
		// A rule that lists a registry still gives it downloads only.
		{"rule GET", listed, "GET", "https://registry.npmjs.org/left-pad", true},
		{"rule POST", listed, "POST", "https://registry.npmjs.org/-/v1/login", false},
		{"rule other POST", listed, "POST", "https://api.example.com/x", true},
		{"wildcard is not the name", listed, "GET", "https://example.com/", false},
		{"wildcard suffix trick", listed, "GET", "https://evilexample.com/", false},
		// Sealed: the option means nothing.
		{"sealed", Policy{Mode: Sealed, Registries: true, ModelHost: "model.gateway"}, "GET", "https://pypi.org/", false},
		// Open: a registry is a public host like any other.
		{"open POST", open, "POST", "https://registry.npmjs.org/-/v1/login", true},
		// Never, in any mode: the provider by name, numbers that resolvers
		// read as addresses, names that are not ASCII.
		{"provider by name", Policy{Mode: Open, ModelHost: "model.gateway", Upstream: "http://my-box.lan:8080"}, "GET", "http://my-box.lan:8080/v1/models", false},
		{"short loopback", open, "GET", "http://127.1/", false},
		{"decimal loopback", open, "GET", "http://2130706433/", false},
		{"hex loopback", open, "GET", "http://0x7f.0.0.1/", false},
		{"localhost dot", open, "GET", "http://localhost./", false},
		{"sub localhost", open, "GET", "http://a.localhost/", false},
		{"mapped v6", open, "GET", "http://[::ffff:127.0.0.1]/", false},
		{"nat64", open, "GET", "http://[64:ff9b::7f00:1]/", false},
		{"6to4", open, "GET", "http://[2002:c0a8:0101::1]/", false},
		{"ula", open, "GET", "http://[fd00::1]/", false},
		{"unicode name", open, "GET", "http://exämple.com/", false},
		{"punycode name", open, "GET", "http://xn--exmple-cua.com/", true},
		{"public address", open, "GET", "http://93.184.215.14/", true},
		{"sealed public", sealed, "GET", "http://example.com/", false},
	} {
		v := c.p.Decide(c.method, c.url, false)
		if v.Allow != c.allow || (!v.Allow && v.Reason == "") {
			t.Errorf("%s: %s %s: %+v, want allow=%v", c.name, c.method, c.url, v, c.allow)
		}
		// A reason is the host's words: never the guest's host.
		if strings.Contains(v.Reason, "example") || strings.Contains(v.Reason, "npmjs") {
			t.Errorf("%s: the reason repeats the guest's words: %q", c.name, v.Reason)
		}
	}
}

func TestInternalIP(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "0.1.2.3",
		"255.255.255.255", "224.0.0.1", "::1", "::", "fe80::1", "fd12::1", "fec0::1", "::ffff:10.0.0.1", "::127.0.0.1",
		"64:ff9b::808:808", "2002:7f00:1::", "2001:0:4136:e378:8000:63bf:80ff:fffe"} {
		if !InternalIP(net.ParseIP(s)) {
			t.Errorf("%s is not internal", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "93.184.215.14", "2606:4700::1111", "2002:808:808::", "172.32.0.1"} {
		if InternalIP(net.ParseIP(s)) {
			t.Errorf("%s is internal", s)
		}
	}
}

func TestCheckAllow(t *testing.T) {
	got, err := CheckAllow([]string{"Example.COM", "*.pypi.org", "example.com", " x-y.test "})
	if err != nil || strings.Join(got, ",") != "example.com,*.pypi.org,x-y.test" {
		t.Errorf("CheckAllow: %v, %v", got, err)
	}
	for _, bad := range []string{"", "*", "*.", "a b", "exämple.com", "-a.com", "localhost", "127.0.0.1", "10.0.0.1", "a..b", "x/y", "*.10", "evil.com:80"} {
		if _, err := CheckAllow([]string{bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	many := make([]string, MaxAllow+1)
	for i := range many {
		many[i] = "a.test"
	}
	if _, err := CheckAllow(many); err == nil {
		t.Error("accepted more hosts than allowed")
	}
	if CheckMode("gated") != nil || CheckMode("web") == nil {
		t.Error("CheckMode")
	}
}

func TestRefusalNamesTheMode(t *testing.T) {
	msg := Refusal(Gated, "the sandbox is gated, and this host is not on its list")
	if !strings.Contains(msg, "mode: gated") || !strings.HasSuffix(msg, "\n") {
		t.Errorf("Refusal: %q", msg)
	}
}

func TestRegistryHosts(t *testing.T) {
	hosts := RegistryHosts()
	for _, want := range []string{"*.alpinelinux.org", "pypi.org", "files.pythonhosted.org", "registry.npmjs.org", "static.crates.io", "proxy.golang.org", "repo1.maven.org", "index.rubygems.org"} {
		found := false
		for _, h := range hosts {
			found = found || h == want
		}
		if !found {
			t.Errorf("RegistryHosts lacks %s", want)
		}
	}
}

// A rule narrows its host to ports, methods and paths, and says whether a
// WebSocket may be opened (SPEC 7.1). A host on the list without a rule has
// the defaults.
func TestRules(t *testing.T) {
	p := Policy{
		Mode: "gated", ModelHost: "model.gateway", Upstream: "http://127.0.0.1:8080",
		Allow: []string{"api.example.com", "*.cdn.example.com", "plain.example.com", "two.example.com", "pypi.org"},
		Rules: []Rule{
			{Host: "api.example.com", Ports: []int{443, 8443}, Methods: []string{"GET", "POST"}, Paths: []string{"/v1", "/health/"}},
			{Host: "*.cdn.example.com", Paths: []string{"/"}, WebSocket: true},
			// Two rules for one host: each must cover a request by itself.
			{Host: "two.example.com", Methods: []string{"GET"}, Paths: []string{"/read"}},
			{Host: "two.example.com", Methods: []string{"POST"}, Paths: []string{"/write"}},
			// A rule for a host that is no longer on the list does nothing.
			{Host: "gone.example.com"},
			// A rule cannot widen a registry beyond downloads.
			{Host: "pypi.org", Methods: []string{"POST"}},
		},
	}
	for _, c := range []struct {
		method, url string
		ws          bool
		allow       bool
		why         string // what the reason must name
	}{
		{"GET", "https://api.example.com/v1", false, true, ""},
		{"POST", "https://api.example.com/v1/users?x=1", false, true, ""},
		{"GET", "https://api.example.com:8443/health", false, true, ""},
		{"GET", "https://api.example.com/health/live", false, true, ""},
		{"GET", "http://api.example.com/v1", false, false, "this port"},
		{"GET", "https://api.example.com:444/v1", false, false, "this port"},
		{"DELETE", "https://api.example.com/v1", false, false, "this method"},
		{"get", "https://api.example.com/v1", false, false, "this method"},
		{"GET", "https://api.example.com/", false, false, "this path"},
		{"GET", "https://api.example.com/v10", false, false, "this path"},
		{"GET", "https://api.example.com/v1/../admin", false, false, "this path"},
		{"GET", "https://api.example.com/v1/%2e%2e/admin", false, false, "this path"},
		{"GET", "https://api.example.com/v1%2Fx", false, false, "this path"},
		{"GET", "https://api.example.com/v1/a%5Cb", false, false, "this path"},
		{"GET", "https://api.example.com//v1/x", false, true, ""},
		{"GET", "https://api.example.com/v1", true, false, "WebSocket"},
		// A wildcard's rule, with a WebSocket.
		{"GET", "https://a.cdn.example.com/any/path", false, true, ""},
		{"GET", "wss://a.cdn.example.com/socket", true, true, ""},
		{"GET", "https://a.cdn.example.com:8080/", false, false, "this port"},
		// No rule: the defaults.
		{"PUT", "http://plain.example.com/anything%2Fat/all", false, true, ""},
		{"GET", "https://plain.example.com:8443/", false, false, "this port"},
		{"GET", "https://plain.example.com/", true, false, "WebSocket"},
		// Two rules do not add up.
		{"GET", "https://two.example.com/read/x", false, true, ""},
		{"POST", "https://two.example.com/write", false, true, ""},
		{"POST", "https://two.example.com/read", false, false, "this path"},
		{"GET", "https://two.example.com/write", false, false, "this path"},
		{"PUT", "https://two.example.com/read", false, false, "this method"},
		// Off the list.
		{"GET", "https://gone.example.com/", false, false, "not on its list"},
		// A registry: downloads only, whatever a rule says.
		{"POST", "https://pypi.org/legacy/", false, false, "package registry"},
	} {
		v := p.Decide(c.method, c.url, c.ws)
		if v.Allow != c.allow || !strings.Contains(v.Reason, c.why) || (!v.Allow && v.Reason == "") {
			t.Errorf("%s %s (websocket %v): %+v, want allow=%v, reason with %q", c.method, c.url, c.ws, v, c.allow, c.why)
		}
		if strings.Contains(v.Reason, "example") {
			t.Errorf("the reason repeats the guest's words: %q", v.Reason)
		}
	}

	// The registries option: the usual ports, downloads, no WebSocket.
	reg := Policy{Mode: "gated", Registries: true, ModelHost: "model.gateway"}
	for _, c := range []struct {
		method, url string
		ws, allow   bool
	}{
		{"GET", "https://pypi.org/simple/x/", false, true},
		{"HEAD", "http://pypi.org/simple/x/", false, true},
		{"GET", "https://pypi.org:8443/simple/", false, false},
		{"GET", "https://pypi.org/simple/", true, false},
		{"POST", "https://pypi.org/legacy/", false, false},
	} {
		if v := reg.Decide(c.method, c.url, c.ws); v.Allow != c.allow {
			t.Errorf("registries: %s %s (websocket %v): %+v, want allow=%v", c.method, c.url, c.ws, v, c.allow)
		}
	}

	// The model answers no WebSocket, and open mode takes any.
	if v := p.Decide("GET", "http://model.gateway/v1/models", true); v.Allow {
		t.Errorf("a WebSocket to the model: %+v", v)
	}
	open := Policy{Mode: "open", ModelHost: "model.gateway"}
	if v := open.Decide("GET", "https://anything.test:9000/x", true); !v.Allow {
		t.Errorf("open: %+v", v)
	}
	for _, c := range []struct {
		p    Policy
		want bool
	}{
		{p, true}, {open, true}, {reg, false},
		{Policy{Mode: "sealed", Allow: p.Allow, Rules: p.Rules}, false},
		{Policy{Mode: "gated", Allow: []string{"plain.example.com"}, Rules: p.Rules}, false},
	} {
		if got := c.p.AllowsWebSockets(); got != c.want {
			t.Errorf("AllowsWebSockets of %s %v: %v", c.p.Mode, c.p.Allow, got)
		}
	}
}

func TestHostsAndRulesOn(t *testing.T) {
	rules := []Rule{{Host: "a.example.com", Methods: []string{"GET"}}, {Host: "B.example.com"}, {Host: "a.example.com", Methods: []string{"POST"}}}
	if got := strings.Join(Hosts(rules), " "); got != "a.example.com b.example.com" {
		t.Errorf("Hosts: %s", got)
	}
	if got := RulesOn([]string{"b.example.com", "new.example.com"}, rules); len(got) != 1 || got[0].Host != "B.example.com" {
		t.Errorf("RulesOn: %+v", got)
	}
	if got := RulesOn(nil, rules); got == nil || len(got) != 0 {
		t.Errorf("RulesOn of no hosts: %#v", got)
	}
}

// The three modes as a user meets them: sealed refuses every method to
// every host, registries included; gated opens what is listed and, with the
// option, the registries for downloads; open opens any public host. A name
// that only looks like a registry is not one, and a request with no host is
// refused in every mode.
func TestModesAndLookAlikes(t *testing.T) {
	base := Policy{ModelHost: "model.gateway", Upstream: "http://127.0.0.1:8080"}
	sealed := base
	sealed.Mode, sealed.Registries, sealed.Allow = Sealed, true, []string{"example.org"}
	gated := base
	gated.Mode, gated.Registries, gated.Allow = Gated, true, []string{"api.example.com", "*.github.com"}
	bare := base
	bare.Mode = Gated
	open := base
	open.Mode = Open

	for _, host := range []string{"dl-cdn.alpinelinux.org", "files.pythonhosted.org", "registry.npmjs.org", "static.crates.io", "proxy.golang.org", "repo1.maven.org", "rubygems.org"} {
		if !IsRegistry(host) || !IsRegistry(strings.ToUpper(host)+".") {
			t.Errorf("%s is not recognised as a registry", host)
		}
		if v := gated.Decide("GET", "https://"+host+"/x", false); !v.Allow {
			t.Errorf("gated with registries: GET %s: %+v", host, v)
		}
	}
	for _, host := range []string{"pypi.org.evil.example", "evilpypi.org", "pypi.org-evil.test", "alpinelinux.org.evil.test", "xn--pypi-xxa.org"} {
		if IsRegistry(host) {
			t.Errorf("the look-alike %s is taken for a registry", host)
		}
		if v := gated.Decide("GET", "https://"+host+"/", false); v.Allow {
			t.Errorf("gated: the look-alike %s is allowed", host)
		}
	}
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE"} {
		for _, host := range []string{"example.org", "dl-cdn.alpinelinux.org", "api.example.com"} {
			if v := sealed.Decide(method, "https://"+host+"/", false); v.Allow {
				t.Errorf("sealed: %s %s is allowed", method, host)
			}
		}
		if v := gated.Decide(method, "https://api.example.com/x", false); !v.Allow {
			t.Errorf("gated: %s to a site the user named is refused: %+v", method, v)
		}
		if v := open.Decide(method, "https://registry.npmjs.org/x", false); !v.Allow {
			t.Errorf("open: %s to a registry is refused: %+v", method, v)
		}
	}
	if v := gated.Decide("GET", "https://api.github.com/", false); !v.Allow {
		t.Errorf("gated: *.github.com does not cover api.github.com: %+v", v)
	}
	if v := gated.Decide("GET", "https://github.com/", false); v.Allow {
		t.Error("gated: *.github.com covers github.com itself")
	}
	if v := gated.Decide("GET", "https://example.org/", false); v.Allow {
		t.Error("gated: a host that is not listed is allowed")
	}
	// Gated with nothing listed and no registries is as good as sealed.
	for _, u := range []string{"https://pypi.org/simple/", "https://example.org/", "http://93.184.215.14/"} {
		if v := bare.Decide("GET", u, false); v.Allow {
			t.Errorf("gated with nothing on the list: %s is allowed", u)
		}
	}
	// No host, in every mode.
	for _, p := range []Policy{sealed, gated, bare, open} {
		for _, u := range []string{"http:///x", "http://:80/", "https://", "http://[]/"} {
			if v := p.Decide("GET", u, false); v.Allow || v.Reason == "" {
				t.Errorf("%s: %q is allowed or refused without a reason: %+v", p.Mode, u, v)
			}
		}
	}
}
