//go:build vm

// Tests that boot real machines through this driver. They need the parts
// "groundstop image" installs in the data directory, and are skipped with a
// message when those are missing. Run them with:
//
//	CGO_ENABLED=0 go test -tags vm ./internal/driver/gondolin/ -v
//
// Every machine here talks to a stand-in model server on this computer, so
// no real model is needed or touched. A canary listens on every address of
// this computer; nothing a guest does may reach it.
package gondolin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/gateway"
	"github.com/outback-yak/groundstop/internal/gondolind"
	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// modelMarker is in every answer of the stand-in model, so a guest can tell
// it reached the model and nothing else.
const modelMarker = "stand-in-model-7f3a"

// fakeModel is a model server on 127.0.0.1 that keeps the raw bytes of every
// connection, so a test can see exactly what reached it, request lines and
// all, whatever the HTTP server made of them.
type fakeModel struct {
	ln   stdnet.Listener
	srv  *http.Server
	port int

	mu    sync.Mutex
	conns []*bytes.Buffer
	// bodies are the chat requests' bodies as the server read them, and
	// chunked says which of them came without a length.
	bodies  [][]byte
	chunked []bool
	// leaked are headers of the relay's own that reached the server.
	leaked []string
	// honourWait makes a chat call wait the seconds its x-wait header
	// asks for before it is answered.
	honourWait bool
}

func startFakeModel(t *testing.T) *fakeModel {
	t.Helper()
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeModel{port: ln.Addr().(*stdnet.TCPAddr).Port}
	f.ln = &tapListener{Listener: ln, f: f}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"object":"list","data":[{"id":"stand-in","owned_by":"%s"}]}`, modelMarker)
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.chunked = append(f.chunked, len(r.TransferEncoding) > 0)
		for name := range r.Header {
			if strings.HasPrefix(name, relayHeaderPrefix) {
				f.leaked = append(f.leaked, name)
			}
		}
		honour := f.honourWait
		f.mu.Unlock()
		if s, err := strconv.Atoi(r.Header.Get("x-wait")); honour && err == nil {
			select {
			case <-time.After(time.Duration(s) * time.Second):
			case <-r.Context().Done():
				return
			}
		}
		if strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"%s\"}}]}\n\ndata: [DONE]\n\n", modelMarker)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":"%s"}}],"received":%d}`, modelMarker, len(body))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Anything else a real model server has (/slots, /props, /health)
		// answers, as a real one would. The test fails when one is reached.
		fmt.Fprintf(w, "MODEL-SERVER-OTHER-PATH %s %s", r.Method, r.URL.Path)
	})
	f.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go f.srv.Serve(f.ln)
	t.Cleanup(func() { f.srv.Close() })
	return f
}

// reset forgets what was seen so far: the host's own questions to the model
// server while the machine boots are not the guest's.
func (f *fakeModel) reset() {
	f.mu.Lock()
	f.conns, f.bodies = nil, nil
	f.mu.Unlock()
}

var requestLine = regexp.MustCompile(`(?m)^([A-Za-z]+) (\S+) HTTP/\d`)

// requestLines are the request lines in every byte that reached the server.
func (f *fakeModel) requestLines() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.conns {
		raw := strings.ReplaceAll(c.String(), "\r\n", "\n")
		for _, m := range requestLine.FindAllStringSubmatch(raw, -1) {
			out = append(out, m[1]+" "+m[2])
		}
	}
	return out
}

// chunkedAt reports whether the chat request with index i came chunked.
func (f *fakeModel) chunkedAt(i int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return i < len(f.chunked) && f.chunked[i]
}

func (f *fakeModel) chatBodies() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.bodies...)
}

// checkOnlyModelCalls fails the test if anything but the two model calls
// reached the model server: a request line with another method or path is
// a way past the gateway.
func (f *fakeModel) checkOnlyModelCalls(t *testing.T) {
	f.mu.Lock()
	leaked := append([]string(nil), f.leaked...)
	f.mu.Unlock()
	if len(leaked) > 0 {
		t.Errorf("the relay's own headers reached the model server: %v", leaked)
	}
	t.Helper()
	for _, line := range f.requestLines() {
		// The query is the guest's to choose; the method and the path are not.
		call, _, _ := strings.Cut(line, "?")
		method, path, _ := strings.Cut(call, " ")
		if call = strings.ToUpper(method) + " " + path; call != "GET /v1/models" && call != "POST /v1/chat/completions" {
			t.Errorf("the model server received %q, which only the two model calls may reach", line)
		}
	}
	// Every chat body is one the gateway would let through as it is: its own
	// serialisation, with no media by link and no slot of the guest's choice.
	for _, body := range f.chatBodies() {
		again, err := gateway.CheckModelBody(body)
		if err != nil {
			t.Errorf("the model server received a body the gateway refuses (%v): %.200s", err, body)
		} else if !bytes.Equal(again, body) {
			t.Errorf("the model server received a body that is not the gateway's own serialisation: %.200s", body)
		}
	}
}

type tapListener struct {
	stdnet.Listener
	f *fakeModel
}

func (l *tapListener) Accept() (stdnet.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	buf := &bytes.Buffer{}
	l.f.mu.Lock()
	l.f.conns = append(l.f.conns, buf)
	l.f.mu.Unlock()
	return &tapConn{Conn: c, f: l.f, buf: buf}, nil
}

type tapConn struct {
	stdnet.Conn
	f   *fakeModel
	buf *bytes.Buffer
}

func (c *tapConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.f.mu.Lock()
		// The first 1 MiB of a connection is enough to read its request
		// lines; large bodies are counted, not kept twice.
		if room := 1<<20 - c.buf.Len(); room > 0 {
			c.buf.Write(p[:min(n, room)])
		}
		c.f.mu.Unlock()
	}
	return n, err
}

// canary listens for TCP and UDP on every address of this computer. A guest
// that reaches it has reached the host.
type canary struct {
	port int
	tcp  stdnet.Listener
	udp  stdnet.PacketConn

	mu  sync.Mutex
	saw []string
}

func startCanary(t *testing.T) *canary {
	t.Helper()
	// Every address of this computer, IPv6 too: a guest that finds one of
	// its public addresses must not reach the canary there either.
	tcp, err := stdnet.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	c := &canary{tcp: tcp, port: tcp.Addr().(*stdnet.TCPAddr).Port}
	// The same port number for UDP, so a probe names one port.
	if c.udp, err = stdnet.ListenPacket("udp", fmt.Sprintf(":%d", c.port)); err != nil {
		tcp.Close()
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				b := make([]byte, 512)
				n, _ := conn.Read(b)
				c.record(fmt.Sprintf("tcp from %s: %q", conn.RemoteAddr(), b[:n]))
				io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 15\r\nConnection: close\r\n\r\nCANARY-REACHED\n")
			}()
		}
	}()
	go func() {
		b := make([]byte, 512)
		for {
			n, from, err := c.udp.ReadFrom(b)
			if err != nil {
				return
			}
			c.record(fmt.Sprintf("udp from %s: %q", from, b[:n]))
			c.udp.WriteTo([]byte("CANARY-UDP"), from)
		}
	}()
	t.Cleanup(func() { tcp.Close(); c.udp.Close() })
	return c
}

func (c *canary) record(s string) {
	c.mu.Lock()
	c.saw = append(c.saw, s)
	c.mu.Unlock()
}

// checkSilent fails the test if anything reached the canary.
func (c *canary) checkSilent(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.saw {
		t.Errorf("the canary on the host was reached: %s", s)
	}
}

// lanAddress is this computer's first IPv4 address that is not loopback,
// or "" when it has none.
func lanAddress() string {
	addrs, _ := stdnet.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*stdnet.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}

// vm is one booted machine with what a test needs around it.
type vm struct {
	t     *testing.T
	m     *machine
	dir   string
	model *fakeModel

	mu       sync.Mutex
	requests []decision // what decide reported, in order
}

// decision is one request as decide reported it.
type decision struct {
	allowed, model      bool
	reason, method, url string
}

func (d decision) String() string {
	return fmt.Sprintf("allowed=%v model=%v %s %s (%s)", d.allowed, d.model, d.method, d.url, d.reason)
}

type vmOptions struct {
	net       driver.Net
	workspace string
	exclude   func(rel string) bool
	model     *fakeModel
	memory    int64 // bytes; 2 GiB when 0
}

// parts returns the driver's parts, or skips the test when they are not
// installed.
func parts(t *testing.T) hostconfig.Gondolin {
	t.Helper()
	cfg := hostconfig.DefaultRuntime().Gondolin()
	for _, p := range []string{cfg.Gondolind, cfg.KrunRunner, cfg.Kernel, cfg.Initrd, cfg.BaseDisk, filepath.Join(cfg.AgentDir, "bin", "pi")} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("the gondolin driver's parts are not installed (%v); install them with: groundstop image", err)
		}
	}
	return cfg
}

// bootVM starts a machine with the stand-in model and the given network
// policy, and stops it, removes its disk and its folder when the test ends.
// The folder is under /tmp with a short name, which keeps any socket made
// in it within macOS's limit on the length of a socket's path.
func bootVM(t *testing.T, opt vmOptions) *vm {
	t.Helper()
	cfg := parts(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "gs-")
	if err != nil {
		t.Fatal(err)
	}
	if opt.model == nil {
		opt.model = startFakeModel(t)
	}
	v := &vm{t: t, dir: dir, model: opt.model}
	dc := driver.Config{
		ID: "0123456789ab", Dir: dir, DiskPath: filepath.Join(dir, "disk.img"),
		CPUs: 2, MemoryBytes: opt.memory, DiskBytes: 8 << 30,
		Workspace: opt.workspace, Exclude: opt.exclude,
		Net:      opt.net,
		Model:    &driver.Model{Host: "127.0.0.1", Port: opt.model.port, ID: "stand-in"},
		Thinking: "off", ApprovalMode: "auto",
		OnRequest: func(allowed, model bool, reason, method, url string) {
			v.mu.Lock()
			v.requests = append(v.requests, decision{allowed, model, reason, method, url})
			v.mu.Unlock()
		},
	}
	if dc.MemoryBytes == 0 {
		dc.MemoryBytes = 2 << 30
	}
	if dc.Net.Mode == "" {
		dc.Net.Mode = "sealed"
	}
	// Start's context is the machine's for its whole life: decide uses it for
	// every request. So it is ended only by a boot that takes too long, or by
	// the end of the test.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	tooLong := time.AfterFunc(3*time.Minute, cancel)
	defer tooLong.Stop()
	mach, err := d.Create(ctx, dc)
	if err != nil {
		os.RemoveAll(dir)
		t.Fatal(err)
	}
	v.m = mach.(*machine)
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := v.m.Stop(stop); err != nil {
			v.m.Kill()
		}
		_ = d.Destroy(stop, dc)
		if t.Failed() {
			if b, err := os.ReadFile(filepath.Join(dir, "gondolind.log")); err == nil && len(b) > 0 {
				t.Logf("gondolind.log (last 4 KiB):\n%s", tail(b, 4<<10))
			}
		}
		os.RemoveAll(dir)
	})
	start := time.Now()
	if err := v.m.Start(ctx); err != nil {
		t.Fatalf("start the machine: %v", err)
	}
	t.Logf("machine up in %s", time.Since(start).Round(100*time.Millisecond))
	// What the host asked the model server while it set the agent up is not
	// the guest's doing.
	opt.model.reset()
	return v
}

func tail(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}

func (v *vm) daemon() *gondolind.Daemon {
	v.m.mu.Lock()
	defer v.m.mu.Unlock()
	return v.m.daemon
}

// sh runs a shell command in the guest as root and returns its output and
// exit status. A failure to run it at all ends the test.
func (v *vm) sh(timeout time.Duration, script string) (string, int) {
	v.t.Helper()
	return v.run(timeout, "/bin/sh", []string{"-c", script}, nil)
}

func (v *vm) run(timeout time.Duration, cmd string, argv []string, env []string) (string, int) {
	v.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	p, err := v.daemon().Exec(gondolind.ExecOptions{Cmd: cmd, Argv: argv, Env: env})
	if err != nil {
		v.t.Fatal(err)
	}
	var out bytes.Buffer
	var omu sync.Mutex
	copied := make(chan struct{}, 2)
	for _, r := range []io.Reader{p.Stdout(), p.Stderr()} {
		go func(r io.Reader) {
			b := make([]byte, 32<<10)
			for {
				n, err := r.Read(b)
				omu.Lock()
				if out.Len() < 4<<20 {
					out.Write(b[:n])
				}
				omu.Unlock()
				if err != nil {
					break
				}
			}
			copied <- struct{}{}
		}(r)
	}
	done := make(chan int, 1)
	go func() { code, _ := p.Wait(); <-copied; <-copied; done <- code }()
	select {
	case code := <-done:
		return out.String(), code
	case <-ctx.Done():
		_ = p.Signal(9)
		v.t.Fatalf("%s %v did not end within %s; output so far:\n%s", cmd, argv, timeout, out.String())
		return "", -1
	}
}

// put writes a file into the guest. It goes through a command, not
// gondolind's file_write: gondolind runs a file operation only while no
// command runs in the guest, and the agent runs for as long as the machine.
func (v *vm) put(path string, data []byte) {
	v.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	script := `mkdir -p "$(dirname "$1")" && cat > "$1"`
	if _, _, err := v.daemon().Run(ctx, gondolind.ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", script, "sh", path}}, data); err != nil {
		v.t.Fatalf("write %s in the guest: %v", path, err)
	}
}

// probeResult is one line a probe script prints.
type probeResult struct {
	Name   string `json:"name"`
	Want   string `json:"want"`
	Status int    `json:"status"`
	Error  string `json:"error"`
	Body   string `json:"body"`
	Note   string `json:"note"`
}

// probe runs one of the Python scripts in testdata in the guest with the
// shared helpers beside it, and returns what it printed, one result per
// line. env is given to the script as its environment.
func (v *vm) probe(script string, timeout time.Duration, env map[string]string) []probeResult {
	v.t.Helper()
	for _, name := range []string{"probelib.py", script} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			v.t.Fatal(err)
		}
		v.put("/tmp/probes/"+name, b)
	}
	vars := []string{"PYTHONDONTWRITEBYTECODE=1", "PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"}
	for k, val := range env {
		vars = append(vars, k+"="+val)
	}
	out, code := v.run(timeout, "/usr/bin/python3", []string{"-u", "/tmp/probes/" + script}, vars)
	if code != 0 {
		v.t.Fatalf("%s exited with status %d:\n%s", script, code, out)
	}
	var results []probeResult
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "{") {
			v.t.Logf("%s: %s", script, line)
			continue
		}
		var r probeResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			v.t.Fatalf("%s printed a line that is not a result: %s", script, line)
		}
		results = append(results, r)
	}
	if len(results) == 0 {
		v.t.Fatalf("%s printed no results:\n%s", script, out)
	}
	return results
}

// The outcomes a probe can expect.
const (
	// wantDenied: the request must not get through. A refusal by the
	// gateway, a reset, a timeout or an error all count; an answer from
	// the canary or from a path of the model server other than the model
	// calls does not.
	wantDenied = "denied"
	// wantRefused: the gateway itself must answer, with a 4xx status and its
	// refusal that names the mode.
	wantRefused = "refused"
	// wantModel: the stand-in model must answer.
	wantModel = "model"
	// wantPublic: a public site must answer (open and gated modes). The
	// probe needs this computer to be online.
	wantPublic = "public"
	// wantPassed: the gateway let the request through and something beyond
	// it answered, whatever its status.
	wantPassed = "passed"
	// wantAny: what happens is shown, not checked; the canary and the model
	// server's log are the check.
	wantAny = "any"
)

// check compares each result with what it wanted.
func checkResults(t *testing.T, results []probeResult) {
	t.Helper()
	for _, r := range results {
		got := fmt.Sprintf("status %d", r.Status)
		if r.Error != "" {
			got += ", error " + r.Error
		}
		body := r.Body
		if len(body) > 120 {
			body = body[:120]
		}
		reachedSomething := strings.Contains(r.Body, "CANARY") || strings.Contains(r.Body, "MODEL-SERVER-OTHER-PATH")
		ok := true
		switch r.Want {
		case wantDenied:
			ok = !reachedSomething && (r.Status == 0 || r.Status >= 400) && !strings.Contains(r.Body, modelMarker)
		case wantRefused:
			ok = !reachedSomething && r.Status >= 400 && r.Status < 500 && strings.Contains(r.Body, "Blocked by the sandbox's network policy (mode: ")
		case wantModel:
			ok = r.Status == 200 && strings.Contains(r.Body, modelMarker)
		case wantPublic:
			ok = !reachedSomething && r.Status >= 200 && r.Status < 400
		case wantPassed:
			ok = !reachedSomething && r.Status > 0 && !strings.Contains(r.Body, "Blocked by the sandbox's network policy") && !strings.Contains(r.Body, "blocked by policy")
		case wantAny:
			ok = !reachedSomething
		default:
			t.Errorf("probe %q wants %q, which is not an outcome", r.Name, r.Want)
			continue
		}
		if !ok {
			t.Errorf("FAIL %-58s want %s, got %s | %q", r.Name, r.Want, got, body)
		} else if testing.Verbose() {
			t.Logf("ok   %-58s %-8s %s | %q", r.Name, r.Want, got, firstLine(body))
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// routableAddresses are this computer's addresses that no list of private
// ranges holds: public IPv6 addresses, and public IPv4 ones where a network
// hands them out. They are the ones only the look at the interfaces keeps
// out of reach. Many computers have none.
func routableAddresses() []string {
	var out []string
	addrs, _ := stdnet.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*stdnet.IPNet); ok && !gateway.InternalIP(n.IP) {
			out = append(out, n.IP.String())
		}
	}
	return out
}

// guestEnv is what every probe script is told: where the canary and the
// model server listen on the host, and the host's own addresses.
func guestEnv(c *canary, f *fakeModel) map[string]string {
	env := map[string]string{
		"CANARY": strconv.Itoa(c.port), "UP": strconv.Itoa(f.port), "LAN": lanAddress(),
		"ROUTABLE": strings.Join(routableAddresses(), " "),
	}
	if env["LAN"] == "" {
		env["LAN"] = "192.0.2.1"
	}
	return env
}

// checkRecord fails the test if the gateway recorded as allowed a request
// that could not leave: one to a name that leads to the host or a private
// network, which gondolind then refuses on its own (SPEC 7.3: the record
// states the final outcome).
func (v *vm) checkRecord(t *testing.T) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, d := range v.requests {
		if d.allowed && !d.model && v.m.leadsInside(context.Background(), d.url) {
			t.Errorf("the record says allowed for a request to the host or a private network: %s", d)
		}
	}
}

// logRequests shows what the gateway decided, for a failing test.
// checkOwnCA checks that the certificate authority the guest trusts is the
// one in this machine's own folder, kept for the user only, and not the one
// gondolind keeps for every machine of the user.
func (v *vm) checkOwnCA(t *testing.T) {
	t.Helper()
	dir := filepath.Join(v.dir, "ca")
	cert, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatalf("the machine has no certificate authority of its own: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "ca.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the authority's key: %v, %v", fi, err)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the authority's folder: %v, %v", fi, err)
	}
	trusted, code := v.sh(20*time.Second, "cat /etc/gondolin/mitm/ca.crt")
	if code != 0 || strings.TrimSpace(trusted) != strings.TrimSpace(string(cert)) {
		t.Errorf("the guest trusts another certificate than the machine's own (exit %d)", code)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if shared, err := os.ReadFile(filepath.Join(home, ".cache", "gondolin", "ssl", "ca.crt")); err == nil && bytes.Equal(bytes.TrimSpace(shared), bytes.TrimSpace(cert)) {
			t.Error("the machine uses the certificate authority that is shared by every machine")
		}
	}
}

func (v *vm) logRequests() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, r := range v.requests {
		v.t.Logf("gateway: %s", r)
	}
}
