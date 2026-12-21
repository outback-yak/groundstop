// Package drivers is the list of drivers built into this binary.
package drivers

import (
	"fmt"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/driver/fake"
	"github.com/outback-yak/groundstop/internal/driver/gondolin"
	"github.com/outback-yak/groundstop/internal/driver/host"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// Default is the driver a daemon uses when it is not told which (SPEC 14):
// the virtual machine driver of this platform, or "" where Groundstop has
// none yet. It is never the stand-in, which is only ever used by name.
func Default() string { return platformDefault }

// Host is the driver of agents that run on this computer itself (SPEC
// 14.1). It is never a daemon's driver: a sandbox asks for it, and the
// daemon uses it beside its own.
const Host = host.Name

// Open returns the driver with the given name, ready to create machines.
//
// Open chooses nothing itself: the daemon names the driver, Default's when
// it was not told which, or Host for a sandbox that asked for it. The
// gondolin and host drivers read where their parts are from the host
// configuration of the state directory in use.
func Open(name string) (driver.Driver, error) {
	switch name {
	case fake.Name:
		return fake.New()
	case gondolin.Name, host.Name:
		layout, err := statedir.Resolve()
		if err != nil {
			return nil, err
		}
		cfg, err := hostconfig.Load(layout.ConfigFile())
		if err != nil {
			return nil, err
		}
		if name == host.Name {
			return host.New(cfg.Gondolin)
		}
		return gondolin.New(cfg.Gondolin)
	case "":
		return nil, fmt.Errorf("no driver was chosen")
	default:
		return nil, fmt.Errorf("this build has no driver named %q", name)
	}
}

// Lookup returns what is known about a driver without creating it, so a
// driver that is not configured yet can still be named and described.
func Lookup(name string) (driver.Info, bool) {
	switch name {
	case fake.Name:
		d, err := fake.New()
		if err != nil {
			return driver.Info{}, false
		}
		return d.Info(), true
	case gondolin.Name:
		return driver.Info{Name: gondolin.Name, Isolation: driver.IsolationVM}, true
	case host.Name:
		return host.Info(), true
	}
	return driver.Info{}, false
}
