package onboard

import (
	"strings"
	"testing"
)

const gib = 1 << 30

// The two built-in models, with the figures of their recipes.
func builtins() []Model {
	return []Model{
		{ID: "qwen4", Bytes: 37_138_647_584, MemoryBytes: 25_618_389_344, Builtin: true},
		{ID: "qwen4s", Bytes: 37_928_975_984, MemoryBytes: 40_227_569_664, Builtin: true, Default: true},
	}
}

func TestAdviceBySizeOfComputer(t *testing.T) {
	for _, tc := range []struct {
		memory    int64
		pick      string
		sandboxes int
	}{
		{16 * gib, "", 0},
		{24 * gib, "", 0},
		{32 * gib, "qwen4", 1},
		{48 * gib, "qwen4", 7},
		{64 * gib, "qwen4s", 7},
		{96 * gib, "qwen4s", 18},
	} {
		a := Advise(tc.memory, 500_000_000_000, builtins())
		if a.Pick != tc.pick {
			t.Errorf("%d GiB: picked %q, want %q (%s)", tc.memory/gib, a.Pick, tc.pick, a.Reason)
			continue
		}
		if a.Pick == "" {
			if !strings.Contains(a.Reason, "groundstop model add") || !strings.Contains(a.Reason, "groundstop provider add") {
				t.Errorf("%d GiB: no way forward in %q", tc.memory/gib, a.Reason)
			}
			continue
		}
		if got := a.Fits[0].Sandboxes; got != tc.sandboxes {
			t.Errorf("%d GiB with %s: room for %d sandboxes, want %d", tc.memory/gib, a.Pick, got, tc.sandboxes)
		}
		if a.Have {
			t.Errorf("%d GiB: nothing is downloaded, and the advice says a model is here", tc.memory/gib)
		}
	}
}

func TestAdviceUsesWhatIsHere(t *testing.T) {
	// On 96 GiB the default is the pick, until another one is running.
	models := builtins()
	models[0].Installed, models[0].Ready, models[0].Have = true, true, models[0].Bytes
	a := Advise(96*gib, 500_000_000_000, models)
	if a.Pick != "qwen4" || !a.Have || !strings.Contains(a.Reason, "it is running") {
		t.Errorf("a running model was not preferred: %+v", a)
	}
	// Files that are here beat a download.
	models = builtins()
	models[0].Installed, models[0].Have = true, models[0].Bytes
	if a := Advise(96*gib, 500_000_000_000, models); a.Pick != "qwen4" || !a.Have || a.Fits[0].DownloadBytes != 0 {
		t.Errorf("installed files were not preferred: %+v", a)
	}
	// A server the user runs says nothing of its memory, and is used.
	own := []Model{{ID: "mine", Ready: true}}
	if a := Advise(16*gib, 1_000_000_000, own); a.Pick != "mine" || !a.Have {
		t.Errorf("the user's own server: %+v", a)
	}
}

func TestAdviceCountsTheDisk(t *testing.T) {
	// 30 GB free is not enough for a 37 GB download.
	a := Advise(96*gib, 30_000_000_000, builtins())
	if a.Pick == "" {
		t.Fatalf("no pick: %s", a.Reason)
	}
	f := a.Fits[0]
	if f.DiskShortBytes <= 0 || !strings.Contains(f.Why, "more free disk space") {
		t.Errorf("the short disk is not said: %+v", f)
	}
	// What is partly here counts: with 30 GB of it downloaded, 30 GB free is enough.
	models := builtins()
	models[1].Have = 30_000_000_000
	if f := Advise(96*gib, 30_000_000_000, models).Fits[0]; f.ID != "qwen4s" || f.DiskShortBytes != 0 || f.DownloadBytes != models[1].Bytes-30_000_000_000 {
		t.Errorf("a resumed download: %+v", f)
	}
	// A model with a problem is never picked.
	models = builtins()
	models[1].Problem = "its runtime needs macOS 26.4"
	if a := Advise(96*gib, 500_000_000_000, models); a.Pick != "qwen4" {
		t.Errorf("picked %q past a problem", a.Pick)
	}
}

func TestSizes(t *testing.T) {
	for n, want := range map[int64]string{25_618_389_344: "26 GB", 3_590_000_000: "3.6 GB", 400_000_000: "0.4 GB", 50_000_000: "50 MB", -1: "0 MB"} {
		if got := GB(n); got != want {
			t.Errorf("GB(%d) = %q, want %q", n, got, want)
		}
	}
}
