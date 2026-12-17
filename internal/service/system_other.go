//go:build !darwin && !linux

package service

// System reports that this platform has no service manager Groundstop knows.
func System() (Backend, error) { return nil, ErrUnsupported }
