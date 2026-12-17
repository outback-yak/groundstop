//go:build darwin || linux

package hostinfo

import "syscall"

func diskOf(path string) (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Disk{}, err
	}
	size := int64(st.Bsize)
	return Disk{FreeBytes: int64(st.Bavail) * size, TotalBytes: int64(st.Blocks) * size}, nil
}
