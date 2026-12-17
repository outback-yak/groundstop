//go:build vm

package eval

// The long-task kit in the real product (SPEC 9.3): skills and the
// workspace's AGENTS.md reach the model, the kit checks syntax after a bash
// edit, rescues a badly indented edit, points at the closest lines after a
// miss, refuses a long sleep and runs background jobs; the checker works in
// the guest's browser; the guest's clock is the host's; agent.until keeps an
// agent going until it does nothing three times; and a sandbox started again
// is not given its task again.
//
//	CGO_ENABLED=0 go test -tags vm -run TestLongRun -v ./internal/eval/

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/event"
)

func TestLongRun(t *testing.T) {
	h := newKitHarness(t)
	ctx := context.Background()

	project := t.TempDir()
	for name, text := range map[string]string{
		"AGENTS.md":                           "Groundstop test instructions: the magic word is pomegranate.\n",
		".agents/skills/hello-skill/SKILL.md": "---\nname: hello-skill\ndescription: Says hello. Use when greeting.\n---\n\nSay hello.\n",
		"game.js":                             "function tick() {\n    if (alive) {\n        move();\n        draw();\n    }\n}\n",
		"page.html":                           "<!doctype html><title>t</title><h1>hello</h1><canvas id=c width=64 height=64></canvas>\n<script>const g = document.getElementById('c').getContext('webgl2'); g.clearColor(0.2, 0.4, 0.8, 1); g.clear(g.COLOR_BUFFER_BIT);</script>\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(project, name)), 0o755)
		if err := os.WriteFile(filepath.Join(project, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	editArgs := func(path, old, new string) string {
		return jsonArgs(map[string]any{"path": path, "edits": []any{map[string]any{"oldText": old, "newText": new}}})
	}
	h.model.reset(script(
		calls("bash", jsonArgs(map[string]any{"command": "printf 'export const a = (;\\n' > broken.js"})),
		calls("edit", editArgs("game.js", "if (alive) {\n    move();\n    draw();\n}", "if (alive) {\n    move();\n    collide();\n    draw();\n}")),
		calls("edit", editArgs("game.js", "    if (alive) {\n        move()\n        colide();", "x")),
		calls("bash", jsonArgs(map[string]any{"command": "sleep 600"})),
		calls("job_start", jsonArgs(map[string]any{"command": "echo hi; sleep 2; echo bye"})),
		calls("job_wait", jsonArgs(map[string]any{"id": 1, "timeout_seconds": 20})),
		calls("bash", jsonArgs(map[string]any{"command": "echo TZ=$TZ; date +%H:%M; ls /usr/local/lib/groundstop/skills; node /usr/local/lib/groundstop/pagecheck.mjs page.html --shot p@1"})),
		scriptedReply{text: "done"},
	))

	file, _ := json.Marshal(map[string]any{"spec": 1, "name": "long run", "model": map[string]any{"provider": kitProvider}, "agent": map[string]any{"until": "1h"}})
	task := "do the task"
	sb, err := h.cl.Create(ctx, api.CreateRequest{Spec: file, BaseDir: project, Task: &task, Thinking: "off", ApprovalMode: "auto"})
	if err != nil {
		t.Fatalf("create: %s", client.Describe(err))
	}
	defer func() {
		h.cl.Stop(ctx, sb.ID)
		h.cl.Remove(ctx, sb.ID)
	}()
	if w := waitTurn(ctx, h.cl, sb.ID, time.Now(), 4*time.Minute); w.err != nil || w.timedOut {
		t.Fatalf("the agent's turn: %v (timed out: %v)", w.err, w.timedOut)
	}
	// The deadline: three continuations the agent answers without a tool
	// (5 s apart, once idle), then no more.
	time.Sleep(35 * time.Second)
	r := h.model.seen()

	check := func(ok bool, what, detail string) {
		t.Helper()
		if !ok {
			t.Errorf("%s\n    %s", what, clip(detail, 700))
		}
	}
	if len(r) < 8 {
		t.Fatalf("%d requests, want at least 8; last tool result: %s", len(r), lastTool(r[len(r)-1]))
	}
	system := contentText(r[0]["messages"].([]any)[0].(map[string]any)["content"])
	for _, want := range []string{"pomegranate", "browser-check", "long-run", "small-steps", "threejs-scene", "hello-skill"} {
		check(strings.Contains(system, want), "the system prompt names "+want, "")
	}
	tools, _ := json.Marshal(r[0]["tools"])
	check(strings.Contains(string(tools), `"job_start"`) && strings.Contains(string(tools), `"job_wait"`), "the job tools are offered", "")
	check(strings.Contains(strings.Join(userTexts(r[0]), "\n"), "- Deadline: work on the task until"), "the settings carry the deadline", strings.Join(userTexts(r[0]), "\n"))

	check(strings.Contains(lastTool(r[1]), "Syntax check") && strings.Contains(lastTool(r[1]), "broken.js:1"), "a bash edit that breaks a file is reported with file:line", lastTool(r[1]))
	check(strings.Contains(lastTool(r[1]), "left until"), "the first tool result carries the time left", lastTool(r[1]))
	check(strings.Contains(lastTool(r[2]), "matched only with indentation ignored"), "a badly indented edit is rescued", lastTool(r[2]))
	check(strings.Contains(lastTool(r[3]), "The closest lines in game.js") && strings.Contains(lastTool(r[3]), "4|         collide();"), "a missed edit shows the closest lines", lastTool(r[3]))
	check(strings.Contains(lastTool(r[4]), "Blocked by the Groundstop kit: sleeping 600 s"), "a long sleep is refused", lastTool(r[4]))
	check(strings.Contains(lastTool(r[5]), "job 1"), "job_start starts job 1", lastTool(r[5]))
	check(strings.Contains(lastTool(r[6]), "exit code 0") && strings.Contains(lastTool(r[6]), "bye"), "job_wait waits for the end and shows the output", lastTool(r[6]))
	out := lastTool(r[7])
	check(strings.Contains(out, "TZ=<"), "the guest has the host's time zone", out)
	now := time.Now()
	check(strings.Contains(out, now.Add(-30*time.Second).Format("15:04")) || strings.Contains(out, now.Add(-90*time.Second).Format("15:04")) || strings.Contains(out, now.Add(-150*time.Second).Format("15:04")),
		"the guest's clock reads like the host's", out)
	check(strings.Contains(out, "browser-check"), "the skills are in the guest", out)
	check(strings.Contains(out, "ERRORS: none") && strings.Contains(out, ".shots/p.png") && strings.Contains(out, "webgl2:"), "the checker runs in the guest's browser", out)

	for i := 1; i <= 7; i++ {
		t.Logf("tool result %d:\n%s", i, clip(lastTool(r[i]), 900))
	}
	var continued []string
	for _, req := range r[8:] {
		texts := userTexts(req)
		if len(texts) > 0 && strings.Contains(texts[len(texts)-1], "Keep working on the task") {
			continued = append(continued, texts[len(texts)-1])
		}
	}
	if len(continued) > 0 {
		t.Logf("continuation: %s", continued[0])
	}
	check(len(continued) == maxIdleContinues && len(r) == 8+maxIdleContinues, "three continuations, then quiet",
		strings.Join(continued, " | ")+" ("+jsonArgs(len(r))+" requests)")

	// Started again, the sandbox does not hand its task over a second time.
	before := len(h.model.seen())
	if _, err := h.cl.Stop(ctx, sb.ID); err != nil {
		t.Fatalf("stop: %s", client.Describe(err))
	}
	if _, err := h.cl.Start(ctx, sb.ID); err != nil {
		t.Fatalf("start: %s", client.Describe(err))
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		got, err := h.cl.Get(ctx, sb.ID)
		if err == nil && got.State == "idle" && got.StateSource == "agent" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the sandbox did not come back: %+v %v", got, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	time.Sleep(12 * time.Second)
	check(len(h.model.seen()) == before, "a sandbox started again stays idle: no task, no continuation", jsonArgs(len(h.model.seen())-before)+" new requests")
	events, _, err := readEvents(ctx, h.cl, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	users, told := 0, 0
	for _, e := range events {
		switch e.Type {
		case event.TypeUserMessage:
			users++
		case "agent.told":
			if e.Data["reason"] == "deadline" {
				told++
			}
		}
	}
	check(users == 1, "the task was given once", jsonArgs(users))
	check(told == maxIdleContinues, "each continuation is recorded as agent.told with reason deadline", jsonArgs(told))
}

// maxIdleContinues mirrors the supervisor's limit (internal/supervisor/deadline.go).
const maxIdleContinues = 3
