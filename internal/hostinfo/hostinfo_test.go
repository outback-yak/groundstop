package hostinfo

import (
	"os"
	"testing"
)

func TestRead(t *testing.T) {
	info := Read()
	if info.CPUs < 1 || info.MemoryBytes < 256<<20 {
		t.Errorf("implausible: %+v", info)
	}
	if info.MemoryAvailableBytes != nil && (*info.MemoryAvailableBytes <= 0 || *info.MemoryAvailableBytes > info.MemoryBytes) {
		t.Errorf("available memory %d of %d", *info.MemoryAvailableBytes, info.MemoryBytes)
	}
	disk, err := DiskOf(os.TempDir())
	if err != nil || disk.TotalBytes <= 0 || disk.FreeBytes < 0 || disk.FreeBytes > disk.TotalBytes {
		t.Errorf("disk: %+v, %v", disk, err)
	}
}
