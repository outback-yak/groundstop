package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/onboard"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// newComputer is the report of a computer with nothing set up, with the
// two built-in models and this much memory.
func newComputer(memory int64) onboard.Report {
	advice := onboard.Advise(memory, 500_000_000_000, []onboard.Model{
		{ID: "qwen4", Bytes: 37_138_647_584, MemoryBytes: 25_618_389_344, Builtin: true},
		{ID: "qwen4s", Bytes: 37_928_975_984, MemoryBytes: 40_227_569_664, Builtin: true},
	})
	r := onboard.Report{Advice: &advice, Steps: []onboard.Step{
		{ID: onboard.StepComputer, State: onboard.Done},
		{ID: onboard.StepDaemon, State: onboard.Todo, Do: "groundstop start"},
		{ID: onboard.StepParts, State: onboard.Todo, Do: "groundstop start"},
		{ID: onboard.StepModel, State: onboard.Todo},
		{ID: onboard.StepSandbox, State: onboard.Todo},
	}}
	r.Settle()
	return r
}

func TestSetupPlan(t *testing.T) {
	layout := statedir.Layout{Root: "/state"}
	ids := func(plan []planLine) string {
		var out []string
		for _, l := range plan {
			out = append(out, l.id)
		}
		return strings.Join(out, " ")
	}
	// A new computer with room: one start for the daemon and the parts,
	// the suggested model, a first sandbox.
	r := newComputer(96 << 30)
	plan := setupPlan(r, r.Advice.Pick, false, layout)
	if ids(plan) != "daemon model sandbox" {
		t.Fatalf("plan: %s", ids(plan))
	}
	for _, want := range []string{"login service", "no administrator rights", "/state", "built from source"} {
		if !strings.Contains(plan[0].text, want) {
			t.Errorf("the first line does not say %q: %s", want, plan[0].text)
		}
	}
	for _, want := range []string{"download the model qwen4s", "38 GB", "checksum", "about 40 GB of memory", "for sandboxes"} {
		if !strings.Contains(plan[1].text, want) {
			t.Errorf("the model's line does not say %q: %s", want, plan[1].text)
		}
	}
	// No model chosen: no model step, and no sandbox without a model.
	if got := ids(setupPlan(r, "", false, layout)); got != "daemon" {
		t.Errorf("without a model: %s", got)
	}
	// A computer too small for either: the same.
	small := newComputer(16 << 30)
	if small.Advice.Pick != "" || ids(setupPlan(small, small.Advice.Pick, false, layout)) != "daemon" {
		t.Errorf("a small computer: pick %q", small.Advice.Pick)
	}
	// A model that does not start here is never planned, even when asked for.
	if got := ids(setupPlan(small, "qwen4s", false, layout)); got != "daemon" {
		t.Errorf("a model that does not fit: %s", got)
	}
	// A download the disk cannot hold is not planned, and nor is a sandbox
	// without a model.
	full := newComputer(96 << 30)
	full.Advice.Fits[0].DiskShortBytes = 11_000_000_000
	if got := ids(setupPlan(full, full.Advice.Pick, false, layout)); got != "daemon" {
		t.Errorf("a full disk: %s", got)
	}
	if got := ids(setupPlan(r, r.Advice.Pick, true, layout)); got != "daemon model" {
		t.Errorf("--no-sandbox: %s", got)
	}
}

func TestChooseModel(t *testing.T) {
	r := newComputer(96 << 30)
	choose := func(r onboard.Report, input string) (string, string) {
		var errb bytes.Buffer
		a := &App{Stdin: strings.NewReader(input), Stdout: &bytes.Buffer{}, Stderr: &errb, Interactive: true}
		return a.chooseModel(r, r.Advice.Pick), errb.String()
	}
	got, shown := choose(r, "\n")
	if got != "qwen4s" || !strings.Contains(shown, "(suggested)") || !strings.Contains(shown, "96 GB of memory") || !strings.Contains(shown, "Which model? [qwen4s]") {
		t.Errorf("enter takes the suggestion: %q\n%s", got, shown)
	}
	for input, want := range map[string]string{"2\n": "qwen4", "qwen4\n": "qwen4", "0\n": "", "none\n": "", "nope\n\n": "qwen4s"} {
		if got, _ := choose(r, input); got != want {
			t.Errorf("answer %q: %q, want %q", input, got, want)
		}
	}
	// On a small computer nothing is suggested, a model that does not fit
	// cannot be chosen, and the way forward is said.
	small := newComputer(16 << 30)
	got, shown = choose(small, "1\n\n")
	if got != "" || !strings.Contains(shown, "groundstop provider add") || !strings.Contains(shown, "Which model? [0]") {
		t.Errorf("a small computer: %q\n%s", got, shown)
	}
}
