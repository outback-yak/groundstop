package fake

import "github.com/outback-yak/groundstop/internal/driver"

var (
	_ driver.Driver  = (*Driver)(nil)
	_ driver.Machine = (*machine)(nil)
)

var info = driver.Info{
	Name:      Name,
	Isolation: driver.IsolationNone,
	Warning:   Warning,
	MountMode: false,
}
