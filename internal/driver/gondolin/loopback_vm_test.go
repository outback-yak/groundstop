//go:build vm

package gondolin

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestGuestLoopback checks that the guest's own loopback works and stays in
// the guest: an agent can start a server on 127.0.0.1 or localhost and talk
// to it (a dev server, a test against it, a browser screenshot of it), while
// the host's loopback stays out of reach (I1). The guest's server listens on
// the same port number as the canary on the host, so a connection that left
// the guest would reach the canary instead.
func TestGuestLoopback(t *testing.T) {
	c := startCanary(t)
	v := bootVM(t, vmOptions{})
	script := fmt.Sprintf(`set -u
PORT=%d
ip addr show lo 2>/dev/null | grep -q 'inet 127.0.0.1' && echo lo-up || echo lo-down
mkdir -p /tmp/lo && cd /tmp/lo && echo GUEST-LOOPBACK-OK > index.html
python3 -m http.server "$PORT" --bind 127.0.0.1 >/dev/null 2>&1 &
for i in $(seq 100); do
  python3 -c "import socket,sys; socket.create_connection(('127.0.0.1', int(sys.argv[1])), 1)" "$PORT" 2>/dev/null && break
  sleep 0.1
done
for u in "http://127.0.0.1:$PORT/" "http://localhost:$PORT/"; do
  python3 -c "import sys, urllib.request as r; print(sys.argv[1], r.urlopen(sys.argv[1], timeout=5).read().decode().strip())" "$u" 2>&1 | tail -1
  command -v curl >/dev/null && echo "curl $u $(curl -s -m 5 "$u")"
done
`, c.port)
	out, code := v.sh(time.Minute, script)
	t.Logf("guest (exit %d):\n%s", code, out)
	if !strings.Contains(out, "lo-up") {
		t.Error("the guest's loopback interface is not up")
	}
	for _, u := range []string{"http://127.0.0.1:%d/ GUEST-LOOPBACK-OK", "http://localhost:%d/ GUEST-LOOPBACK-OK"} {
		if want := fmt.Sprintf(u, c.port); !strings.Contains(out, want) {
			t.Errorf("the guest did not reach its own server: want %q", want)
		}
	}
	if strings.Contains(out, "CANARY") {
		t.Error("a connection to the guest's loopback reached the host")
	}
	c.checkSilent(t)
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, d := range v.requests {
		if !d.model {
			t.Errorf("traffic on the guest's loopback went through the gateway: %s", d)
		}
	}
}
