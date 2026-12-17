package hostinfo

import (
	"bufio"
	"strings"
	"testing"
)

func TestParseMeminfo(t *testing.T) {
	total, avail := parseMeminfo(bufio.NewScanner(strings.NewReader("MemTotal:       16000 kB\nMemFree:  100 kB\nMemAvailable:    8000 kB\n")))
	if total != 16000*1024 || avail == nil || *avail != 8000*1024 {
		t.Errorf("got %d %v", total, avail)
	}
}
