package gondolin

import (
	stdnet "net"
	"sync"
	"time"
)

// hostNets knows this computer's own addresses and the networks it is on.
//
// No sandbox may reach the host or the local network in any mode (SPEC 7).
// The private ranges (gateway.InternalIP) cover most of that, but not all:
// with IPv6, and on some networks with IPv4, this computer and its
// neighbours have public addresses that no list of ranges holds. A guest
// in open mode could ask for http://[that address]:port/ and reach
// whatever listens on every interface here. So the addresses are read from
// the interfaces, and read again as the computer moves between networks.
type hostNets struct {
	// list returns the interfaces' addresses: net.InterfaceAddrs, or a
	// test's own.
	list func() ([]stdnet.Addr, error)

	mu    sync.Mutex
	at    time.Time
	known bool
	own   []stdnet.IP
	nets  []*stdnet.IPNet
}

// thisHost is the computer the driver runs on.
var thisHost = &hostNets{list: stdnet.InterfaceAddrs}

// hostNetsAge is how long a reading of the interfaces is used.
const hostNetsAge = 5 * time.Second

// A network counts as "the local network" only when it is no wider than
// this. A tunnel may claim a route as wide as half of all addresses; that
// is a route, not a neighbourhood, and taking it would close the internet.
const (
	widestV4 = 8
	widestV6 = 16
)

// holds reports whether ip is one of this computer's addresses or lies in
// a network one of its interfaces is on. While the interfaces have never
// been read it answers yes: an address is not known to be elsewhere.
func (h *hostNets) holds(ip stdnet.IP) bool {
	if ip == nil {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if now := time.Now(); !h.known || now.Sub(h.at) > hostNetsAge {
		if addrs, err := h.list(); err == nil {
			h.own, h.nets = h.own[:0], h.nets[:0]
			for _, a := range addrs {
				n, ok := a.(*stdnet.IPNet)
				if !ok {
					continue
				}
				h.own = append(h.own, n.IP)
				ones, bits := n.Mask.Size()
				if bits == 32 && ones >= widestV4 || bits == 128 && ones >= widestV6 {
					h.nets = append(h.nets, &stdnet.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask})
				}
			}
			h.known, h.at = true, now
		}
		// A reading that failed leaves the last one in use.
	}
	if !h.known {
		return true
	}
	for _, own := range h.own {
		if own.Equal(ip) {
			return true
		}
	}
	for _, n := range h.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
