package gondolin

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

func newTestMachine(net driver.Net, seen *[]string) *machine {
	cfg := driver.Config{
		Net:   net,
		Model: &driver.Model{Host: "127.0.0.1", Port: 8080, ID: "m"},
		OnRequest: func(allowed, model bool, reason, method, url string) {
			*seen = append(*seen, fmt.Sprintf("%v %v %s %s", allowed, model, method, url))
		},
	}
	m := &machine{drv: &Driver{}, cfg: cfg}
	m.net = cfg.Net
	return m
}

func (m *machine) ask(method, url string) map[string]any {
	out, err := m.decide(context.Background(), nil, map[string]any{
		"phase": "on_request", "request": map[string]any{"method": method, "url": url},
	})
	if err != nil {
		panic(err)
	}
	return out
}

// The second fence follows the policy: the model's host always, the listed
// hosts and the registries in gated mode, any host in open mode.
func TestNetPolicy(t *testing.T) {
	var seen []string
	m := newTestMachine(driver.Net{Mode: "sealed"}, &seen)
	hosts := func(n driver.Net) string {
		rules := m.netPolicy(n)["rules"].(map[string]any)
		return strings.Join(rules["allowed_hosts"].([]string), " ")
	}
	if got := hosts(driver.Net{Mode: "sealed", Allow: []string{"example.com"}, Registries: true}); got != "127.0.0.1" {
		t.Errorf("sealed: %s", got)
	}
	if got := hosts(driver.Net{Mode: "gated", Allow: []string{"example.com", "*.example.org"}}); got != "127.0.0.1 example.com *.example.org" {
		t.Errorf("gated: %s", got)
	}
	if got := hosts(driver.Net{Mode: "gated", Registries: true}); !strings.Contains(got, "pypi.org") || !strings.Contains(got, "*.alpinelinux.org") {
		t.Errorf("gated with registries: %s", got)
	}
	if got := hosts(driver.Net{Mode: "open"}); got != "*" {
		t.Errorf("open: %s", got)
	}
	if m.netPolicy(driver.Net{Mode: "gated"})["allow_websockets"] != false || m.netPolicy(driver.Net{Mode: "open"})["allow_websockets"] != true {
		t.Error("websockets")
	}
}

// SetNet changes what decide answers for the next request, before the
// machine is configured too.
func TestSetNetChangesDecisions(t *testing.T) {
	var seen []string
	m := newTestMachine(driver.Net{Mode: "sealed"}, &seen)
	const public = "http://93.184.215.14/"
	if out := m.ask("GET", public); out["action"] != "block" || !strings.Contains(out["message"].(string), "mode: sealed") {
		t.Errorf("sealed: %v", out)
	}
	if err := m.SetNet(context.Background(), driver.Net{Mode: "open"}); err != nil {
		t.Fatal(err)
	}
	if out := m.ask("GET", public); out["action"] != "continue" {
		t.Errorf("open: %v", out)
	}
	// In every mode: the host and private networks, by address.
	for _, u := range []string{"http://127.0.0.1:8080/v1/models", "http://[::ffff:192.168.1.1]/", "http://169.254.169.254/"} {
		if out := m.ask("GET", u); out["action"] != "block" {
			t.Errorf("open %s: %v", u, out)
		}
	}
	if err := m.SetNet(context.Background(), driver.Net{Mode: "gated", Registries: true}); err != nil {
		t.Fatal(err)
	}
	if out := m.ask("GET", public); out["action"] != "block" || !strings.Contains(out["message"].(string), "mode: gated") {
		t.Errorf("gated: %v", out)
	}
	want := []string{"false false GET " + public, "true false GET " + public}
	if len(seen) < 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Errorf("reported: %v", seen)
	}
}

// A WebSocket is opened only where a rule says so, and gondolind is told to
// let upgrades through only when some rule does.
func TestWebSocketsFollowRules(t *testing.T) {
	var seen []string
	// Names that do not resolve, so that nothing here waits on a network.
	net := driver.Net{
		Mode: "gated", Allow: []string{"ws.invalid", "plain.invalid"},
		Rules: []sandboxfile.Rule{{Host: "ws.invalid", WebSocket: true, Methods: []string{"GET"}}},
	}
	m := newTestMachine(net, &seen)
	if m.netPolicy(net)["allow_websockets"] != true {
		t.Error("a rule with websocket = true did not open upgrades")
	}
	plain := net
	plain.Rules = nil
	if m.netPolicy(plain)["allow_websockets"] != false {
		t.Error("upgrades are open without a rule that allows them")
	}
	ask := func(method, url string, upgrade bool) string {
		req := map[string]any{"method": method, "url": url}
		if upgrade {
			req["headers"] = []any{[]any{"Host", "x"}, []any{"Upgrade", "WebSocket"}}
		}
		out, err := m.decide(context.Background(), nil, map[string]any{"phase": "on_request", "request": req})
		if err != nil {
			t.Fatal(err)
		}
		return out["action"].(string)
	}
	for _, c := range []struct {
		method, url string
		upgrade     bool
		want        string
	}{
		{"GET", "https://ws.invalid/socket", true, "continue"},
		{"GET", "https://ws.invalid/page", false, "continue"},
		{"POST", "https://ws.invalid/page", false, "block"},
		{"GET", "https://plain.invalid/socket", true, "block"},
		{"GET", "https://plain.invalid/page", false, "continue"},
		{"GET", "https://plain.invalid:8443/page", false, "block"},
	} {
		if got := ask(c.method, c.url, c.upgrade); got != c.want {
			t.Errorf("%s %s (upgrade %v): %s, want %s", c.method, c.url, c.upgrade, got, c.want)
		}
	}
}

// gondolind takes a request for a WebSocket by more signs than the Upgrade
// header. Each of them must be judged as a WebSocket here: where no rule
// allows one, such a request is refused, not let through as a plain GET.
func TestEverySignOfAnUpgradeIsAWebSocket(t *testing.T) {
	var seen []string
	net := driver.Net{
		Mode: "gated", Allow: []string{"ws.invalid", "plain.invalid"},
		Rules: []sandboxfile.Rule{{Host: "ws.invalid", WebSocket: true, Methods: []string{"GET"}}},
	}
	m := newTestMachine(net, &seen)
	ask := func(url string, headers ...[]any) string {
		list := []any{[]any{"host", "x"}}
		for _, h := range headers {
			list = append(list, h)
		}
		out, err := m.decide(context.Background(), nil, map[string]any{
			"phase": "on_request", "request": map[string]any{"method": "GET", "url": url, "headers": list},
		})
		if err != nil {
			t.Fatal(err)
		}
		return out["action"].(string)
	}
	for name, headers := range map[string][][]any{
		"Upgrade: websocket":                {{"upgrade", "websocket"}},
		"a key and no Upgrade":              {{"sec-websocket-key", "dGhlIHNhbXBsZSBub25jZQ=="}},
		"a version and no Upgrade":          {{"Sec-WebSocket-Version", "13"}},
		"Connection: upgrade alone":         {{"connection", "keep-alive, Upgrade"}},
		"another protocol":                  {{"upgrade", "h2c"}},
		"a key, and an Upgrade that is not": {{"upgrade", ""}, {"sec-websocket-key", "x"}},
	} {
		if got := ask("https://plain.invalid/socket", headers...); got != "block" {
			t.Errorf("%s, where no rule allows a WebSocket: %s", name, got)
		}
		if got := ask("https://ws.invalid/socket", headers...); got != "continue" {
			t.Errorf("%s, where a rule allows one: %s", name, got)
		}
	}
	for name, headers := range map[string][][]any{
		"no sign":            nil,
		"Connection: close":  {{"connection", "close"}},
		"an empty key":       {{"sec-websocket-key", ""}},
		"a look-alike name":  {{"x-upgrade", "websocket"}},
		"upgrade as a value": {{"accept", "upgrade"}},
	} {
		if got := ask("https://plain.invalid/page", headers...); got != "continue" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// gondolind is told to keep the certificate authority in the sandbox's own
// folder: the one it would use otherwise is shared by every machine.
func TestCertificateAuthorityIsTheSandboxsOwn(t *testing.T) {
	var seen []string
	m := newTestMachine(driver.Net{Mode: "sealed"}, &seen)
	m.cfg.Dir = "/state/sandboxes/0123456789ab"
	net, _ := m.configure("cert", m.net)["net"].(map[string]any)
	if got := net["mitm_dir"]; got != "/state/sandboxes/0123456789ab/ca" || got != m.caDir() {
		t.Errorf("mitm_dir: %v", got)
	}
}

// The workspace goes in without what is excluded, and comes out with
// whether each file can be run and nothing else of its mode.
func TestTarLeavesOutAndKeepsExecutable(t *testing.T) {
	src := t.TempDir()
	write := func(rel string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	write("run.sh", 0o755)
	write("odd.sh", 0o4711) // setuid and executable
	write("secret.txt", 0o600)
	write("pkg/main.go", 0o664)
	write("node_modules/dep/index.js", 0o644)
	write("pkg/node_modules/x.js", 0o644)
	write(".DS_Store", 0o644)

	exclude := func(rel string) bool {
		for _, part := range strings.Split(rel, "/") {
			if part == "node_modules" || part == ".DS_Store" {
				return true
			}
		}
		return false
	}
	var archive bytes.Buffer
	if err := writeTar(&archive, src, exclude); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := readTar(&archive, dst); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.WalkDir(dst, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dst, path)
		info, _ := d.Info()
		got = append(got, fmt.Sprintf("%s %v", filepath.ToSlash(rel), info.Mode()))
		return nil
	})
	sort.Strings(got)
	want := "odd.sh -rwxr-xr-x, pkg/main.go -rw-r--r--, run.sh -rwxr-xr-x, secret.txt -rw-r--r--"
	if strings.Join(got, ", ") != want {
		t.Errorf("came out as:\n%s\nwant:\n%s", strings.Join(got, ", "), want)
	}
}

// The sandbox file may set the agent's environment and the kit's toggles,
// and nothing of what the driver itself sets.
func TestAgentEnv(t *testing.T) {
	has := func(env []string, want string) bool {
		for _, kv := range env {
			if kv == want {
				return true
			}
		}
		return false
	}
	env := agentEnv(nil)
	if !has(env, "GROUNDSTOP_KIT={}") || !has(env, "HOME=/root") || !has(env, "PI_OFFLINE=1") {
		t.Errorf("defaults: %v", env)
	}
	env = agentEnv(map[string]string{"GROUNDSTOP_KIT": "off", "HOME": "/elsewhere", "PI_OFFLINE": "0", "CI": "true"})
	if !has(env, "GROUNDSTOP_KIT=off") || !has(env, "CI=true") || !has(env, "HOME=/root") || !has(env, "PI_OFFLINE=1") || has(env, "HOME=/elsewhere") {
		t.Errorf("asked: %v", env)
	}
}

// A collection stops at its limits on what the guest sends: the number of
// entries and the size of one file, before it reads what they hold. The
// archive is streamed, as the guest's would be.
func TestCollectLimits(t *testing.T) {
	stream := func(write func(tw *tar.Writer) error) io.Reader {
		r, w := io.Pipe()
		go func() {
			tw := tar.NewWriter(w)
			err := write(tw)
			if err == nil {
				err = tw.Close()
			}
			w.CloseWithError(err)
		}()
		return r
	}
	cases := []struct {
		name  string
		write func(tw *tar.Writer) error
		want  string
	}{
		{"too many entries", func(tw *tar.Writer) error {
			for i := 0; i <= maxCollectFiles+1; i++ {
				// Links, which are counted and not written.
				if err := tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("l%d", i), Typeflag: tar.TypeSymlink, Linkname: "x"}); err != nil {
					return err
				}
			}
			return nil
		}, "too many files"},
		{"one file too large", func(tw *tar.Writer) error {
			return tw.WriteHeader(&tar.Header{Name: "big", Typeflag: tar.TypeReg, Size: maxCollectFile + 1, Mode: 0o644})
		}, "larger than a collected file may be"},
	}
	for _, c := range cases {
		dst := t.TempDir()
		_, err := readTar(stream(c.write), dst)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error saying %q", c.name, err, c.want)
		}
	}
}

// Links of every kind in the guest's archive are not created and not
// followed, whatever they point at; the plain files after them land inside
// the destination.
func TestCollectTakesNoLinks(t *testing.T) {
	outside := t.TempDir()
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	add := func(h *tar.Header, body string) {
		h.Size = int64(len(body))
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tw, body)
	}
	add(&tar.Header{Name: "sl", Typeflag: tar.TypeSymlink, Linkname: outside}, "")
	add(&tar.Header{Name: "sl/through.txt", Typeflag: tar.TypeReg}, "inside\n")
	add(&tar.Header{Name: "hl", Typeflag: tar.TypeLink, Linkname: filepath.Join(outside, "secret")}, "")
	add(&tar.Header{Name: "up", Typeflag: tar.TypeSymlink, Linkname: "../../.."}, "")
	add(&tar.Header{Name: "fifo", Typeflag: tar.TypeFifo}, "")
	add(&tar.Header{Name: "dev", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}, "")
	add(&tar.Header{Name: "./a/../b.txt", Typeflag: tar.TypeReg}, "b\n")
	tw.Close()
	dst := filepath.Join(t.TempDir(), "out")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := readTar(&archive, dst); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.WalkDir(dst, func(path string, d os.DirEntry, err error) error {
		if err == nil && path != dst {
			rel, _ := filepath.Rel(dst, path)
			got = append(got, fmt.Sprintf("%s %v", filepath.ToSlash(rel), d.Type()))
		}
		return err
	})
	if want := "b.txt ----------, sl d---------, sl/through.txt ----------"; strings.Join(got, ", ") != want {
		t.Errorf("came out as %s, want %s", strings.Join(got, ", "), want)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("something was written outside: %v", entries)
	}
}
