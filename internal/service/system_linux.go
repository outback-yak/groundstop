//go:build linux

package service

// System returns the service manager of this platform: systemd, for the
// user's own session.
func System() (Backend, error) { return NewSystemd() }
