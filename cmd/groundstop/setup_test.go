package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/onboard"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// "groundstop setup" reports where a computer stands, changes nothing
// without a yes, and with one runs the steps that are left.
func TestSetup(t *testing.T) {
	h := newHarness(t)

	// Before anything exists: a report, the commands, exit code 4, and no
	// daemon, configuration or sandbox made by looking. (The folder of
	// recipes is: reading the models gives each a port, which is kept.)
	// Where Groundstop has no virtual machine driver (Linux), setup stops at
	// the first step instead, with exit code 1 and the way to the demo, and
	// changes nothing either.
	untouched := func(when string) {
		t.Helper()
		for _, path := range []string{h.layout.Socket(), h.layout.ConfigFile(), h.layout.Sandboxes()} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("%s made %s", when, path)
			}
		}
	}
	const noVM = "Real sandboxes cannot run on this computer yet"
	vmHere := drivers.Default() != ""
	stdout, _, code := h.cli("setup", "--check")
	if !strings.Contains(stdout, "todo  The daemon") || !strings.Contains(stdout, "groundstop start") ||
		!strings.Contains(stdout, "This computer") || !strings.Contains(stdout, "of memory") ||
		(vmHere && (code != cli.ExitWaiting || strings.Contains(stdout, noVM))) ||
		(!vmHere && (code != cli.ExitFailure || !strings.Contains(stdout, noVM) || !strings.Contains(stdout, "groundstop daemon --driver fake"))) {
		t.Fatalf("setup --check on a new computer: exit %d\n%s", code, stdout)
	}
	untouched("setup --check")
	// Without a terminal and without --yes, nothing is done.
	stdout, _, code = h.cli("setup")
	if (vmHere && (code != cli.ExitWaiting || !strings.Contains(stdout, "Nothing was changed"))) ||
		(!vmHere && (code != cli.ExitFailure || !strings.Contains(stdout, noVM))) {
		t.Errorf("setup without a terminal: exit %d\n%s", code, stdout)
	}
	untouched("setup without a yes")

	// A daemon that runs, and a model server of the user's own: the model
	// step is done, and a first sandbox is what is left.
	model := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer model.Close()
	h.config("[providers.mine]\nkind = \"openai-chat\"\nbase_url = \"" + model.URL + "/v1\"\nmodel = \"stand-in\"\n")
	h.startDaemon("--driver", "fake")
	stdout, _, code = h.cli("setup", "--check", "--json")
	var report onboard.Report
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("setup --check --json: %v\n%s", err, stdout)
	}
	if code != cli.ExitOK || !report.Ready || report.Step(onboard.StepModel).State != onboard.Done || report.Advice == nil || report.Advice.Pick != "mine" {
		t.Fatalf("with a daemon and a model: exit %d, %+v", code, report)
	}
	if sb := report.Step(onboard.StepSandbox); sb.State != onboard.Todo || !strings.Contains(sb.Do, "groundstop run --scratch") {
		t.Errorf("the first sandbox: %+v", sb)
	}

	// A person who answers no: asked once, nothing started.
	t.Setenv(statedir.EnvVar, h.layout.Root)
	ask := func(answer string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		app := &cli.App{Stdin: strings.NewReader(answer), Stdout: &out, Stderr: &errb, Interactive: true}
		return app.Run(append([]string{"setup"}, args...)), out.String(), errb.String()
	}
	code, shown, asked := ask("n\n")
	if code != cli.ExitWaiting || !strings.Contains(shown, "Setup will:") || !strings.Contains(shown, "a first sandbox") ||
		strings.Count(asked, "Go ahead? [Y/n]") != 1 || h.count() != 0 {
		t.Fatalf("answer n: exit %d, %d sandboxes\n%s\n%s", code, h.count(), shown, asked)
	}
	// --no-sandbox leaves nothing to do, and asks nothing.
	if code, shown, asked := ask("", "--no-sandbox"); code != cli.ExitOK || !strings.Contains(shown, "Everything is set up.") || asked != "" {
		t.Errorf("--no-sandbox: exit %d\n%s\n%s", code, shown, asked)
	}

	// Enter is yes: the first sandbox starts, and setup ends with what to
	// do next.
	code, shown, _ = ask("\n")
	if code != cli.ExitOK || h.count() != 1 || !strings.Contains(shown, "== A first sandbox") || !strings.Contains(shown, "Groundstop is set up.") {
		t.Fatalf("answer yes: exit %d, %d sandboxes\n%s", code, h.count(), shown)
	}
	for _, want := range []string{"Next:", "groundstop run . --task", "groundstop web start", "groundstop help tour", "groundstop doctor"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the end of setup does not mention %q\n%s", want, shown)
		}
	}
	if next := shown[strings.LastIndex(shown, "Next:"):]; !strings.HasSuffix(strings.TrimSpace(next), "when something does not work") {
		t.Errorf("the doctor is not the last line:\n%s", next)
	}

	// Run again: every step is done, nothing is asked, nothing is started.
	stdout, _, code = h.cli("setup", "--yes")
	if code != cli.ExitOK || !strings.Contains(stdout, "Everything is set up.") || strings.Count(stdout, "  ok  ") < 4 || strings.Contains(stdout, "wait") || h.count() != 1 {
		t.Errorf("setup again: exit %d, %d sandboxes\n%s", code, h.count(), stdout)
	}

	// With --json and --yes the output is the report alone; what the steps
	// print goes to the error output.
	h2 := newHarness(t)
	h2.config("[providers.mine]\nkind = \"openai-chat\"\nbase_url = \"" + model.URL + "/v1\"\nmodel = \"stand-in\"\n")
	h2.startDaemon("--driver", "fake")
	stdout, stderr, code := h2.cli("setup", "--yes", "--json")
	var after onboard.Report
	if err := json.Unmarshal([]byte(stdout), &after); err != nil || code != cli.ExitOK || !after.Ready ||
		after.Step(onboard.StepSandbox).State != onboard.Done || !strings.Contains(stderr, "== A first sandbox") {
		t.Errorf("setup --yes --json: exit %d, %v\n%s\n%s", code, err, stdout, stderr)
	}

	// A model that does not exist is refused before anything is done.
	if _, stderr, code := h.cli("setup", "--model", "nope", "--yes"); code == cli.ExitOK && strings.Contains(stderr, "no model named") {
		t.Errorf("an unknown model with every step done: exit %d", code)
	}
}

// The topics a new user reads, and where help points to them.
func TestSetupHelp(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for args, wants := range map[string][]string{
		"help":        {"setup [--check] [--yes]", "help tour", "help extend"},
		"help tour":   {"What Groundstop is for", "the gateway", "What crosses the line", "docs/THREAT-MODEL.md"},
		"help extend": {"groundstop.toml", "groundstop model add", "groundstop provider add", ".agents/skills", "AGENTS.md", "docs/MODELS.md"},
		"help setup":  {"Usage: groundstop setup", "--check", "--yes", "--model", "groundstop doctor"},
	} {
		stdout, _, code := h.cli(strings.Fields(args)...)
		for _, want := range wants {
			if code != cli.ExitOK || !strings.Contains(stdout, want) {
				t.Errorf("groundstop %s (exit %d) does not mention %q", args, code, want)
			}
		}
	}
}
