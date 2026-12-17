//go:build darwin

package service

// System returns the service manager of this platform: launchd.
func System() (Backend, error) { return NewLaunchd() }
