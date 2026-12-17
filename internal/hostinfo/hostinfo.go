// Package hostinfo tells what the computer has: processors, memory and disk
// space. It uses the standard library only, so the binary needs no C
// toolchain: system calls where Go offers them, and the system's own
// reports (/proc on Linux, vm_stat on macOS) where it does not.
package hostinfo

import (
	"runtime"
)

// Info is the computer at one moment.
type Info struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	CPUs int    `json:"cpus"`
	// MemoryBytes is the installed memory; MemoryAvailableBytes what could
	// be given to a new program without swapping, when the system says.
	MemoryBytes          int64  `json:"memory_bytes"`
	MemoryAvailableBytes *int64 `json:"memory_available_bytes,omitempty"`
}

// Read describes this computer. A figure the system does not give is left
// at zero, or out.
func Read() Info {
	info := Info{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU()}
	info.MemoryBytes, info.MemoryAvailableBytes = memory()
	return info
}

// Disk is the space of the volume that holds a path.
type Disk struct {
	FreeBytes  int64 `json:"disk_free_bytes"`
	TotalBytes int64 `json:"disk_total_bytes"`
}

// DiskOf measures the volume that holds path. Free is what an ordinary
// user may still write, which leaves out the space a file system keeps
// for its administrator.
func DiskOf(path string) (Disk, error) { return diskOf(path) }
