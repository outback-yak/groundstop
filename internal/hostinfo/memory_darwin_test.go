package hostinfo

import "testing"

func TestParseVMStat(t *testing.T) {
	text := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               10.
Pages active:                            100.
Pages inactive:                           20.
Pages speculative:                         5.
Pages throttled:                           0.
`
	if got := parseVMStat(text); got == nil || *got != 35*16384 {
		t.Errorf("got %v", got)
	}
	if parseVMStat("nonsense") != nil {
		t.Error("nonsense was parsed")
	}
}
