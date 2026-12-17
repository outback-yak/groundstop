package gondolin

import (
	"testing"
	"time"
)

func TestPosixTZ(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		zone *time.Location
		want string
	}{
		{time.FixedZone("AEDT", 11*3600), "<AEDT>-11"},
		{time.FixedZone("+0545", 5*3600+45*60), "<+0545>-5:45"},
		{time.FixedZone("EST", -5*3600), "<EST>5"},
		{time.FixedZone("NST", -(3*3600 + 30*60)), "<NST>3:30"},
		{time.FixedZone("", 3600), "<+0100>-1"},
		{time.UTC, "<UTC>-0"},
	} {
		if got := posixTZ(at.In(c.zone)); got != c.want {
			t.Errorf("posixTZ(%v) = %q, want %q", c.zone, got, c.want)
		}
	}
}
