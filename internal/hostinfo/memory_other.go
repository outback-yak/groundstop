//go:build !darwin && !linux

package hostinfo

import "errors"

func memory() (int64, *int64) { return 0, nil }

func diskOf(string) (Disk, error) {
	return Disk{}, errors.New("disk space is not known on this system")
}
