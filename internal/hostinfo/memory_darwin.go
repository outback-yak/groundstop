package hostinfo

import (
	"context"
	"encoding/binary"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func memory() (int64, *int64) {
	return memsize(), available()
}

// memsize reads hw.memsize. syscall.Sysctl returns the raw bytes of the
// 64-bit number as a string and drops a final zero byte, as if it ended a
// piece of text; the number is padded back to eight bytes.
func memsize() int64 {
	s, err := syscall.Sysctl("hw.memsize")
	if err != nil || len(s) > 8 {
		return 0
	}
	b := make([]byte, 8)
	copy(b, s)
	return int64(binary.LittleEndian.Uint64(b))
}

var (
	pageSize = regexp.MustCompile(`page size of (\d+) bytes`)
	pages    = regexp.MustCompile(`(?m)^Pages (free|inactive|speculative):\s+(\d+)\.`)
)

// available asks vm_stat, as Activity Monitor's figures come from the same
// counters: memory that is free, or holds data the system can drop at once.
func available() *int64 {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return nil
	}
	return parseVMStat(string(out))
}

func parseVMStat(text string) *int64 {
	m := pageSize.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	size, _ := strconv.ParseInt(m[1], 10, 64)
	var total int64
	found := 0
	for _, p := range pages.FindAllStringSubmatch(text, -1) {
		n, err := strconv.ParseInt(strings.TrimSpace(p[2]), 10, 64)
		if err != nil {
			return nil
		}
		total += n
		found++
	}
	if found == 0 || size <= 0 {
		return nil
	}
	total *= size
	return &total
}
