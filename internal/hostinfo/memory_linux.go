package hostinfo

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

func memory() (int64, *int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, nil
	}
	defer f.Close()
	return parseMeminfo(bufio.NewScanner(f))
}

// parseMeminfo reads MemTotal and MemAvailable, which the kernel gives in
// KiB.
func parseMeminfo(sc *bufio.Scanner) (int64, *int64) {
	var total int64
	var avail *int64
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		n, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			v := n * 1024
			avail = &v
		}
	}
	return total, avail
}
