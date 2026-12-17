package gateway

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// MaxAllow is the most hosts a sandbox's list may hold, as in a sandbox file.
const MaxAllow = 1024

// RegistryHosts is the list network.registries opens (SPEC 7.2): the
// registries of common package managers, as exact names or "*." patterns.
func RegistryHosts() []string {
	var out []string
	for _, g := range sandboxfile.Registries {
		out = append(out, g.Hosts...)
	}
	return out
}

// IsRegistry reports whether a host is one of the package registries.
func IsRegistry(host string) bool { return matches(normalName(host), RegistryHosts()) }

// CheckMode checks a network mode.
func CheckMode(mode string) error {
	switch mode {
	case Sealed, Gated, Open:
		return nil
	}
	return fmt.Errorf("%q is not a network mode: use sealed, gated or open", mode)
}

// CheckAllow checks a list of hosts as a user gave it and returns it in the
// form the policy compares: lower case, each host once, in the order given.
// A host is an exact name or "*." followed by a name, in ASCII (SPEC 7.1).
func CheckAllow(hosts []string) ([]string, error) {
	if len(hosts) > MaxAllow {
		return nil, fmt.Errorf("the list has %d hosts; at most %d are allowed", len(hosts), MaxAllow)
	}
	out := make([]string, 0, len(hosts))
	seen := map[string]bool{}
	for _, h := range hosts {
		norm, err := CheckHost(h)
		if err != nil {
			return nil, err
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, nil
}

// Hosts lists the hosts a sandbox file's rules name, each once, in the
// order given: the list a gated sandbox starts with.
func Hosts(rules []Rule) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, r := range rules {
		if h := normalName(r.Host); !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// RulesOn returns the rules that are in force for a list of hosts: those of
// the sandbox file whose host is still on the list. A host the user took
// off the list loses its rules with it; one the user added has none, and
// gets the defaults.
func RulesOn(allow []string, rules []Rule) []Rule {
	on := map[string]bool{}
	for _, h := range allow {
		on[normalName(h)] = true
	}
	out := []Rule{}
	for _, r := range rules {
		if on[normalName(r.Host)] {
			out = append(out, r)
		}
	}
	return out
}

// CheckHost checks one host of an allow list and returns it in lower case.
// It is the same rule as a sandbox file's network.allow host.
func CheckHost(host string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	name := strings.TrimPrefix(h, "*.")
	if name == "" || len(h) > 253 {
		return "", fmt.Errorf("%q is not a host name", host)
	}
	if !validName(name) {
		return "", fmt.Errorf("%q is not a host name: write example.com or *.example.com, in ASCII (names in other scripts in their punycode form)", host)
	}
	if internal(name) || !publicName(name) {
		return "", fmt.Errorf("%q is the host computer, a private network or an address: those are out of reach in every mode", host)
	}
	return h, nil
}

// normalName is a host as the policy compares it: lower case, without the
// final dot that makes a name absolute ("example.com." is example.com).
func normalName(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// validName reports whether s is a host name in ASCII: labels of letters,
// digits and hyphens, at most 63 bytes each and 253 in all.
func validName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// publicName reports whether a host, already lower case, is either an
// address Go can read or a host name whose last label is not a number.
// The second part matters: "127.1", "2130706433" and "0x7f.1" are not
// names, but a resolver on the host may read them as 127.0.0.1. No top-level
// domain starts with a digit, so such a host is refused before anyone
// resolves it.
func publicName(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if !validName(host) {
		return false
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	return !(last[0] >= '0' && last[0] <= '9')
}

// internal reports whether a host, as written, is this computer or a
// private address.
func internal(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && InternalIP(ip)
}

// InternalIP reports whether an address is one a sandbox may never reach:
// loopback, private, link-local, carrier-grade NAT, multicast and broadcast
// ranges, "this network", and IPv6 forms that carry such an IPv4 address
// (NAT64, 6to4, Teredo). It follows gondolind's own list, so that what the
// gateway records is what gondolind then does.
//
// A list of ranges is not all of it: this computer and its neighbours may
// have public addresses, IPv6 ones above all. Those are read from the
// interfaces by the driver, which refuses them as it refuses these.
func InternalIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		return internalV4(v4)
	}
	if len(ip) != net.IPv6len {
		return true // not an address: refuse
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsPrivate() {
		return true
	}
	switch {
	case ip[0] == 0xfe && ip[1]&0xc0 == 0xc0: // fec0::/10, site-local
		return true
	case ip[0] == 0 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b: // 64:ff9b::/32, NAT64
		return true
	case ip[0] == 0x20 && ip[1] == 0x02: // 2002::/16, 6to4
		return internalV4(net.IP(ip[2:6]))
	case ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0 && ip[3] == 0: // 2001::/32, Teredo
		return internalV4(net.IPv4(^ip[12], ^ip[13], ^ip[14], ^ip[15]).To4())
	case allZero(ip[:12]): // ::a.b.c.d, compatible form
		return internalV4(net.IP(ip[12:16]))
	}
	return false
}

func internalV4(ip net.IP) bool {
	a, b := ip[0], ip[1]
	return a == 0 || a == 10 || a == 127 || a >= 224 ||
		a == 169 && b == 254 ||
		a == 172 && b >= 16 && b <= 31 ||
		a == 192 && b == 168 ||
		a == 100 && b >= 64 && b <= 127
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// ErrInternalName is the reason given when a name the policy allowed leads
// to an address no sandbox may reach.
var ErrInternalName = errors.New("this name leads to the host computer or a private network, which are out of reach in every mode")
