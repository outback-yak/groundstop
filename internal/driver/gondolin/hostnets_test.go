package gondolin

import (
	"context"
	"errors"
	stdnet "net"
	"testing"

	"github.com/outback-yak/groundstop/internal/driver"
)

// fakeHost is a computer with a private IPv4 address, a routable IPv6
// address on a /64, a routable IPv4 address on a /24, and a tunnel.
func fakeHost(t *testing.T) *hostNets {
	t.Helper()
	var addrs []stdnet.Addr
	for _, cidr := range []string{
		"127.0.0.1/8", "::1/128", "fe80::1c2d:3e4f:5a6b:7c8d/64",
		"192.168.1.221/24",
		"2001:db8:1234:5678:1c2d:3e4f:5a6b:7c8d/64",
		"203.0.113.40/24",
		"198.51.100.7/32", // a tunnel's own address
		"100.0.0.9/1",     // a tunnel that claims half of everything
	} {
		ip, n, err := stdnet.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		n.IP = ip
		addrs = append(addrs, n)
	}
	return &hostNets{list: func() ([]stdnet.Addr, error) { return addrs, nil }}
}

// This computer's own addresses and the networks it is on are out of reach
// in every mode, also when they are public addresses that no list of
// private ranges holds (SPEC 7, invariant I1).
func TestHostNetworksAreOutOfReach(t *testing.T) {
	h := fakeHost(t)
	for ip, want := range map[string]bool{
		"2001:db8:1234:5678:1c2d:3e4f:5a6b:7c8d": true,  // this computer
		"2001:db8:1234:5678::1":                  true,  // its router
		"2001:db8:1234:5678:aaaa:bbbb:cccc:dddd": true,  // a neighbour
		"2001:db8:1234:5679::1":                  false, // the next network
		"203.0.113.40":                           true,
		"203.0.113.1":                            true,
		"203.0.114.1":                            false,
		"198.51.100.7":                           true,
		"198.51.100.8":                           false,
		"100.0.0.9":                              true,  // the tunnel's own address
		"93.184.215.14":                          false, // not the half of everything it claims
		"8.8.8.8":                                false,
		"2606:4700:4700::1111":                   false,
	} {
		if got := h.holds(stdnet.ParseIP(ip)); got != want {
			t.Errorf("%s: on this computer's networks %v, want %v", ip, got, want)
		}
	}
	// A computer whose addresses cannot be listed is not known to be
	// absent from anywhere.
	blind := &hostNets{list: func() ([]stdnet.Addr, error) { return nil, errors.New("no") }}
	if !blind.holds(stdnet.ParseIP("8.8.8.8")) {
		t.Error("with no list of this computer's addresses, an address was taken to be elsewhere")
	}
}

// The request is refused, and recorded as refused, before anything
// connects: by address and by a name that leads there.
func TestOpenModeRefusesThisComputersAddresses(t *testing.T) {
	var seen []string
	m := newTestMachine(driver.Net{Mode: "open"}, &seen)
	m.host = fakeHost(t)
	for _, u := range []string{
		"http://[2001:db8:1234:5678:1c2d:3e4f:5a6b:7c8d]:3000/",
		"http://[2001:db8:1234:5678::1]/",
		"https://203.0.113.40:8443/admin",
		"http://203.0.113.1/",
	} {
		if out := m.ask("GET", u); out["action"] != "block" {
			t.Errorf("open %s: %v", u, out)
		}
	}
	if out := m.ask("GET", "http://93.184.215.14/"); out["action"] != "continue" {
		t.Errorf("a public address elsewhere: %v", out)
	}
	if len(seen) != 5 || seen[0] != "false false GET http://[2001:db8:1234:5678:1c2d:3e4f:5a6b:7c8d]:3000/" || seen[4] != "true false GET http://93.184.215.14/" {
		t.Errorf("recorded: %v", seen)
	}
}

// gondolind asks about every address it is about to connect to, with the
// address it resolved itself. That is where a name that changes its answer
// is caught, and where loopback is held to the relay's own port.
func TestAddressesAreDecidedAtConnect(t *testing.T) {
	var seen []string
	m := newTestMachine(driver.Net{Mode: "open"}, &seen)
	m.host = fakeHost(t)
	rl, err := startRelay(m, "http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	defer rl.close()
	m.relay = rl
	relayPort := int64(rl.ln.Addr().(*stdnet.TCPAddr).Port)
	ask := func(hostname, ip string, port any) any {
		t.Helper()
		out, err := m.decide(context.Background(), nil, map[string]any{
			"phase": "is_ip_allowed",
			"ip":    map[string]any{"hostname": hostname, "ip": ip, "family": int64(4), "port": port, "protocol": "http"},
		})
		if err != nil || out["action"] != "allowed" {
			t.Fatalf("%s %s: %v %v", hostname, ip, out, err)
		}
		return out["allowed"]
	}
	for _, c := range []struct {
		hostname, ip string
		port         any
		want         bool
	}{
		{"example.com", "93.184.215.14", int64(443), true},
		{"example.com", "2606:4700:4700::1111", int64(443), true},
		// A public name that answers with this computer's address.
		{"rebind.example", "2001:db8:1234:5678:1c2d:3e4f:5a6b:7c8d", int64(3000), false},
		{"rebind.example", "203.0.113.1", int64(80), false},
		// Private and loopback addresses, whatever name led there.
		{"rebind.example", "192.168.1.1", int64(80), false},
		{"rebind.example", "127.0.0.1", relayPort, false},
		{"rebind.example", "::1", int64(80), false},
		// The relay, and only at its own port and address.
		{relayHost, "127.0.0.1", relayPort, true},
		{relayHost, "127.0.0.1", uint64(relayPort), true},
		{relayHost, "127.0.0.1", int64(8080), false},
		{relayHost, "127.0.0.1", int64(22), false},
		{relayHost, "127.0.0.2", relayPort, false},
		// What cannot be read is refused.
		{"example.com", "not an address", int64(80), false},
		{"example.com", "", int64(80), false},
	} {
		if got := ask(c.hostname, c.ip, c.port); got != c.want {
			t.Errorf("%s at %s port %v: allowed %v, want %v", c.hostname, c.ip, c.port, got, c.want)
		}
	}
	// Without a relay nothing on loopback is allowed.
	m.relay = nil
	if ask(relayHost, "127.0.0.1", relayPort) != false {
		t.Error("loopback was allowed with no relay running")
	}
	// A call without an address is refused, not waved through.
	out, err := m.decide(context.Background(), nil, map[string]any{"phase": "is_ip_allowed"})
	if err != nil || out["action"] != "allowed" || out["allowed"] != false {
		t.Errorf("no address: %v %v", out, err)
	}
	if len(seen) != 0 {
		t.Errorf("an address check was recorded as a request: %v", seen)
	}
	// gondolind is told to ask.
	hooks := m.configure("", driver.Net{Mode: "open"})["net"].(map[string]any)["hooks"].(map[string]any)
	if hooks["is_ip_allowed"] != true {
		t.Error("gondolind is not told to ask about addresses")
	}
}
