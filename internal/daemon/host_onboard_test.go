package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/onboard"
	"github.com/outback-yak/groundstop/internal/statedir"
)

func TestOnboarding(t *testing.T) {
	d := newTestDaemon(t)
	get := func() onboard.Report {
		t.Helper()
		rec := call(t, d, "GET", "/v1/onboarding", "")
		var r onboard.Report
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
			t.Fatalf("onboarding: %d %s", rec.Code, rec.Body)
		}
		return r
	}

	// A new state directory: five steps in order, no model, no sandbox.
	r := get()
	var ids []string
	for _, s := range r.Steps {
		ids = append(ids, s.ID)
		if s.Title == "" || s.Summary == "" || s.State == "" {
			t.Errorf("a step says too little: %+v", s)
		}
	}
	if strings.Join(ids, " ") != "computer daemon parts model sandbox" {
		t.Fatalf("steps: %v", ids)
	}
	if r.Ready || r.Advice == nil || r.Step(onboard.StepModel).State != onboard.Todo {
		t.Errorf("a computer without a model is not ready: %+v", r)
	}
	if sb := r.Step(onboard.StepSandbox); sb.State != onboard.Blocked || sb.Do != "" {
		t.Errorf("the first sandbox waits for the steps before it: %+v", sb)
	}
	if c := r.Step(onboard.StepComputer); len(c.Checks) != 3 || !strings.Contains(c.Summary, "of memory") {
		t.Errorf("computer: %+v", c)
	}

	// A model server the user runs is a model: the step is done, and with
	// the stand-in driver, which needs no parts, the computer is ready.
	if d.driver != nil && d.driver.Isolation != driver.IsolationNone {
		if p := r.Step(onboard.StepParts); p.State != onboard.Todo || p.Do != "groundstop start" || len(p.Checks) != 3 {
			t.Errorf("parts that are not installed: %+v", p)
		}
	}
	base, err := os.MkdirTemp("/tmp", "gh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if d, err = New(Options{Layout: statedir.Layout{Root: filepath.Join(base, "s")}, Driver: "fake"}); err != nil {
		t.Fatal(err)
	}
	local := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer local.Close()
	config := fmt.Sprintf("[providers.mine]\nkind = \"openai-chat\"\nbase_url = %q\nremote = false\n", local.URL)
	os.WriteFile(d.layout.ConfigFile(), []byte(config), 0o600)
	r = get()
	if m := r.Step(onboard.StepModel); m.State != onboard.Done || !strings.Contains(m.Summary, "mine") || r.Advice.Pick != "mine" {
		t.Errorf("the user's own server: %+v, advice %+v", m, r.Advice)
	}
	if p := r.Step(onboard.StepParts); p.State != onboard.Done {
		t.Errorf("parts with the stand-in driver: %+v", p)
	}
	if sb := r.Step(onboard.StepSandbox); r.Step(onboard.StepDaemon).State == onboard.Done && (!r.Ready || sb.State != onboard.Todo || !strings.Contains(sb.Do, "groundstop run --scratch")) {
		t.Errorf("ready, with the first sandbox to do: ready %v, %+v", r.Ready, sb)
	}

	// The same report without a daemon: it says the daemon is not running.
	off := Onboarding(context.Background(), d.layout)
	if s := off.Step(onboard.StepDaemon); s.State != onboard.Todo || s.Do != "groundstop start" || off.Ready {
		t.Errorf("without a daemon: %+v", s)
	}
}
