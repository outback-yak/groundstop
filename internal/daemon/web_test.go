package daemon

import (
	"testing"
	"time"
)

// A sign-in code works once, for 60 seconds (SPEC 13.1).
func TestSigninCodes(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	codes := newSigninCodes(func() time.Time { return now })

	code, err := codes.issue("0123456789ab")
	if err != nil || len(code) != 43 {
		t.Fatalf("code %q, %v", code, err)
	}
	other, _ := codes.issue("")
	if other == code {
		t.Fatal("two codes are the same")
	}
	if _, ok := codes.redeem("not-a-code"); ok {
		t.Error("an unknown code was accepted")
	}
	if sandbox, ok := codes.redeem(code); !ok || sandbox != "0123456789ab" {
		t.Errorf("a fresh code was refused: %q, %v", sandbox, ok)
	}
	if _, ok := codes.redeem(code); ok {
		t.Error("a code was accepted twice")
	}

	// One second short of the end it still works; at the end it does not.
	now = now.Add(59 * time.Second)
	late, _ := codes.issue("")
	if _, ok := codes.redeem(other); !ok {
		t.Error("a code was refused before its 60 seconds were over")
	}
	now = now.Add(60 * time.Second)
	if _, ok := codes.redeem(late); ok {
		t.Error("a code was accepted after its 60 seconds")
	}

	// The codes waiting to be spent are bounded, and the newest survive.
	var last string
	for i := 0; i < 3*maxCodes; i++ {
		now = now.Add(time.Millisecond)
		last, _ = codes.issue("")
	}
	if len(codes.codes) != maxCodes {
		t.Errorf("%d codes are kept, want at most %d", len(codes.codes), maxCodes)
	}
	if _, ok := codes.redeem(last); !ok {
		t.Error("the newest code was dropped")
	}
}
