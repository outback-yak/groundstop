package supervisor

import (
	"os"

	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// This file marks where the parts that do not exist yet attach to the
// supervisor. Each seam is an interface with one implementation that does
// nothing. The calls are already made at the right moments, so building a
// part means replacing its no-op, not rearranging the supervisor.

// gatewayHooks is a network gateway that owns the host end of a machine's
// network interface (SPEC sections 7 and 8). No driver needs one yet: the
// gondolin driver's engine is the guest's network stack, and the driver puts
// every request to package gateway itself. A driver that hands the guest a
// plain interface would attach its gateway here.
type gatewayHooks interface {
	// Start starts the gateway for this sandbox's policy and returns the
	// host end of the machine's one network interface. A nil file means the
	// machine gets no network interface.
	Start(spec *sandboxfile.File) (*os.File, error)
	Close() error
}

type noGateway struct{}

func (noGateway) Start(*sandboxfile.File) (*os.File, error) { return nil, nil }
func (noGateway) Close() error                              { return nil }
