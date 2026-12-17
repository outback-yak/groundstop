//go:build vm

package gondolin

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/gateway"
)

// guestCall is what a model call made by Node's fetch in the guest reports,
// the same client the agent uses.
type guestCall struct {
	OK      bool    `json:"ok"`
	Status  int     `json:"status"`
	Error   string  `json:"error"`
	Seconds float64 `json:"s"`
	Sent    int     `json:"sent"`
	Text    string  `json:"text"`
}

func (v *vm) node(timeout time.Duration, script string) guestCall {
	v.t.Helper()
	out, code := v.run(timeout, "/usr/bin/node", []string{"--max-old-space-size=1536", "-e", script}, []string{"PATH=/usr/bin:/bin"})
	var c guestCall
	line := strings.TrimSpace(out)
	if i := strings.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	if err := json.Unmarshal([]byte(line), &c); err != nil {
		v.t.Fatalf("node exited with %d and printed no result:\n%s", code, out)
	}
	return c
}

// A model call that receives nothing for longer than the guest's TCP
// keepalive window (Linux sends its first probe after 60 s of silence and
// gives up after a few unanswered ones, so about 75 s) must survive: a
// model can think for minutes before its first byte. The stand-in model
// holds each call for the seconds in its x-wait header. Takes two minutes.
func TestModelCallOutlivesKeepalive(t *testing.T) {
	if testing.Short() {
		t.Skip("takes two minutes; run without -short")
	}
	model := startFakeModel(t)
	model.honourWait = true
	v := bootVM(t, vmOptions{model: model})
	call := func(wait int) string {
		return fmt.Sprintf(`
const t0 = Date.now();
fetch("http://%s/v1/chat/completions", { method: "POST", headers: { "content-type": "application/json", "x-wait": "%d" },
  body: JSON.stringify({ model: "x", stream: true, messages: [{ role: "user", content: "hi" }] }) })
  .then(async (r) => { const text = await r.text(); console.log(JSON.stringify({ ok: r.status === 200 && text.includes("%s"), status: r.status, s: (Date.now() - t0) / 1000 })); })
  .catch((e) => console.log(JSON.stringify({ ok: false, error: String(e.cause?.message ?? e.message), s: (Date.now() - t0) / 1000 })));`, modelHost, wait, modelMarker)
	}
	var wg sync.WaitGroup
	var short, long guestCall
	wg.Add(2)
	go func() { defer wg.Done(); short = v.node(3*time.Minute, call(45)) }()
	go func() { defer wg.Done(); long = v.node(3*time.Minute, call(110)) }()
	wg.Wait()
	t.Logf("45 s of silence: %+v", short)
	t.Logf("110 s of silence: %+v", long)
	if !short.OK {
		t.Errorf("a call silent for 45 s failed: %+v", short)
	}
	if !long.OK {
		t.Errorf("a call silent for 110 s failed after %.0f s: %s (gondolind does not keep a silent connection to the guest alive)", long.Seconds, long.Error)
	}
	v.model.checkOnlyModelCalls(t)
}

// A model call carries the conversation, images and all, so it can be
// large: bodies up to the gateway's limit reach the model server whole, and
// a larger one is refused with 413 before anything reaches it. The bodies
// are made of 1.5 MiB inline images, the shape the agent sends.
func TestModelBodyLimit(t *testing.T) {
	model := startFakeModel(t)
	v := bootVM(t, vmOptions{model: model, memory: 4 << 30})
	const MiB = 1 << 20
	send := func(mib int) string {
		return fmt.Sprintf(`
const part = (n) => ({ type: "image_url", image_url: { url: "data:image/jpeg;base64," + "A".repeat(n) } });
const target = %d * 1024 * 1024, each = 1.5 * 1024 * 1024, content = [{ type: "text", text: "describe" }];
let size = JSON.stringify({ model: "x", messages: [{ role: "user", content: [] }] }).length;
while (size < target) { const n = Math.min(each, target - size - 120); if (n <= 0) break; content.push(part(n)); size = JSON.stringify({ model: "x", messages: [{ role: "user", content }] }).length; }
const body = JSON.stringify({ model: "x", messages: [{ role: "user", content }] });
const t0 = Date.now();
fetch("http://%s/v1/chat/completions", { method: "POST", headers: { "content-type": "application/json" }, body })
  .then(async (r) => console.log(JSON.stringify({ ok: r.status === 200, status: r.status, sent: body.length, s: (Date.now() - t0) / 1000, text: (await r.text()).slice(0, 200) })))
  .catch((e) => console.log(JSON.stringify({ ok: false, error: String(e.cause?.message ?? e.message), sent: body.length, s: (Date.now() - t0) / 1000 })));`, mib, modelHost)
	}
	pid := v.daemon().Hello.PID
	for _, mib := range []int{2, 3, 12, 48, 90, 97} {
		before := len(model.chatBodies())
		peak := 0
		stop := make(chan struct{})
		sampled := make(chan struct{})
		go func() {
			defer close(sampled)
			for {
				if out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.FormatInt(pid, 10)).Output(); err == nil {
					if kib, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && kib > peak {
						peak = kib
					}
				}
				select {
				case <-stop:
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		}()
		c := v.node(3*time.Minute, send(mib))
		close(stop)
		<-sampled
		bodies := model.chatBodies()[before:]
		received := 0
		if len(bodies) > 0 {
			received = len(bodies[len(bodies)-1])
		}
		t.Logf("%d MiB: status %d %s in %.1f s, the model server got %.1f MiB, gondolind peaked at %d MiB", mib, c.Status, c.Error, c.Seconds, float64(received)/MiB, peak/1024)
		switch {
		case c.Sent <= gateway.MaxModelBody:
			if c.Status != 200 || len(bodies) != 1 {
				t.Errorf("%d MiB is under the limit (%d MiB) and must pass: %+v", mib, gateway.MaxModelBody/MiB, c)
			} else if received < c.Sent-1024 {
				t.Errorf("%d MiB: the model server got %d of %d bytes", mib, received, c.Sent)
			} else if model.chunkedAt(before) {
				// Some model servers (Splash) refuse a chunked request.
				t.Errorf("%d MiB reached the model server chunked, without a length", mib)
			}
		default:
			if c.Status != 413 {
				t.Errorf("%d MiB is over the limit and must be refused with 413: %+v", mib, c)
			}
			if len(bodies) != 0 {
				t.Errorf("%d MiB: a refused body reached the model server", mib)
			}
		}
	}
	v.model.checkOnlyModelCalls(t)
}
