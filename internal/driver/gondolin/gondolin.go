// Package gondolin is the virtual machine driver built on Gondolin's native
// host engine (SPEC section 14).
//
// One gondolind process runs one machine with libkrun and is everything on
// the host side of it: the network stack with its policy, and the server of
// the folders the guest is shown. This driver starts gondolind, tells it
// what the sandbox may have, and runs the agent in the guest:
//
//   - the root disk is a copy-on-write clone of the base disk, so a sandbox
//     starts in an instant and changes only its own copy;
//   - the agent's program is shown to the guest read-only at /opt;
//   - the guest's one way out is gondolind's network stack. In a sealed
//     sandbox nothing is allowed but the model, which the guest reaches under
//     a fixed name that gondolind sends to the provider on the host. The
//     guest never learns the provider's address;
//   - the workspace is copied in as files, never shared live.
//
// The driver holds the gondolind process, so the machine dies with the
// supervisor: gondolind exits when its input closes, and takes the machine
// with it.
package gondolin

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	stdnet "net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/gateway"
	"github.com/outback-yak/groundstop/internal/gondolind"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/logfile"
	"github.com/outback-yak/groundstop/internal/piadapter"
	"github.com/outback-yak/groundstop/internal/piext"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// Name is the driver's name: the daemon's default on macOS on Apple silicon,
// and --driver gondolin anywhere.
const Name = "gondolin"

const (
	guestWorkspace = "/workspace"
	// modelHost is the name the guest calls the model by.
	modelHost = "model.gateway"
	// vfsMount is where the guest mounts what gondolind serves; the binds
	// below are then placed where the guest expects them.
	vfsMount  = "/data"
	agentBind = "/opt"
	caBind    = "/etc/gondolin/mitm"
	// extBind is where the guest finds Groundstop's own extensions of the
	// agent, which are part of this binary.
	extBind = piext.Dir
)

// Driver creates Gondolin machines.
type Driver struct {
	cfg hostconfig.Gondolin
}

// New returns the driver with the parts host configuration names.
func New(cfg hostconfig.Gondolin) (*Driver, error) {
	if missing := cfg.Missing(); len(missing) > 0 {
		return nil, fmt.Errorf("the gondolin driver needs these settings in the [gondolin] table of config.toml: %s", strings.Join(missing, ", "))
	}
	// In the order they are installed, so the first one missing is the
	// next step, and the same one each time it is asked.
	for _, p := range []struct{ name, path string }{
		{"gondolind", cfg.Gondolind}, {"krun_runner", cfg.KrunRunner}, {"kernel", cfg.Kernel},
		{"initrd", cfg.Initrd}, {"agent_dir", cfg.AgentDir}, {"base_disk", cfg.BaseDisk},
	} {
		if _, err := os.Stat(p.path); err != nil {
			return nil, fmt.Errorf("gondolin.%s: %w", p.name, err)
		}
	}
	return &Driver{cfg: cfg}, nil
}

// Info describes the driver.
func (d *Driver) Info() driver.Info {
	return driver.Info{Name: Name, Isolation: driver.IsolationVM}
}

// Create clones the base disk for a new sandbox. A sandbox that is started
// again keeps the disk it has.
func (d *Driver) Create(_ context.Context, cfg driver.Config) (driver.Machine, error) {
	if _, err := os.Stat(cfg.DiskPath); errors.Is(err, os.ErrNotExist) {
		if err := cloneFile(d.cfg.BaseDisk, cfg.DiskPath); err != nil {
			return nil, fmt.Errorf("clone the base disk: %w", err)
		}
	} else if err != nil {
		return nil, err
	}
	m := &machine{drv: d, cfg: cfg, exit: make(chan driver.Exit, 1)}
	m.net = cfg.Net
	m.net.Allow = append([]string{}, cfg.Net.Allow...)
	m.net.Rules = append([]sandboxfile.Rule{}, cfg.Net.Rules...)
	return m, nil
}

// Destroy removes the sandbox's disk.
func (d *Driver) Destroy(_ context.Context, cfg driver.Config) error {
	if err := os.Remove(cfg.DiskPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// cloneFile copies a file without copying its content where the file system
// can share it (APFS, and Linux file systems with reflinks).
func cloneFile(src, dst string) error {
	flag := "--reflink=auto"
	if runtime.GOOS == "darwin" {
		flag = "-c"
	}
	out, err := exec.Command("cp", flag, src, dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return os.Chmod(dst, 0o600)
}

type machine struct {
	drv *Driver
	cfg driver.Config

	mu      sync.Mutex
	daemon  *gondolind.Daemon
	agent   *gondolind.Process
	control *piadapter.Bridge
	relay   *relay
	exit    chan driver.Exit
	logf    *os.File

	// net is the network policy in force. decide reads it for every
	// request; SetNet replaces it. netChanges counts the changes, and
	// configured says that gondolind has been given a policy, so a change
	// made while the machine boots is not lost.
	net        driver.Net
	netChanges int
	configured bool

	// host is this computer's addresses and networks; nil means thisHost.
	host *hostNets
}

// hostNets returns what decides whether an address is this computer's or
// its network's.
func (m *machine) hostNets() *hostNets {
	if m.host != nil {
		return m.host
	}
	return thisHost
}

// Start boots the machine, prepares the guest and starts the agent.
func (m *machine) Start(ctx context.Context) error {
	if m.cfg.Model == nil {
		return errors.New(m.cfg.NoModel)
	}
	// gondolind's own output is appended over every start of the machine.
	// gondolind is another program, so its log is turned here, before a
	// start: one start's output is not bounded.
	enginePath := filepath.Join(m.cfg.Dir, "gondolind.log")
	if err := logfile.Turn(enginePath, logfile.EngineMax); err != nil {
		return err
	}
	logf, err := os.OpenFile(enginePath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	d, err := gondolind.Start(ctx, m.drv.cfg.Gondolind, nil, logf, func(msg gondolind.Message) {
		// What the daemon reports unasked goes to its log, for diagnosis.
		if msg.Type == "error" || msg.Type == "exit" {
			fmt.Fprintf(logf, "[groundstop] gondolind %s: %v\n", msg.Type, msg.P)
		}
	})
	if err != nil {
		logf.Close()
		return err
	}
	// The relay lives as long as gondolind does.
	rl, err := startRelay(m, fmt.Sprintf("http://%s", stdnet.JoinHostPort(m.cfg.Model.Host, fmt.Sprint(m.cfg.Model.Port))))
	if err != nil {
		d.Kill()
		logf.Close()
		return err
	}
	go func() { <-d.Done(); rl.close() }()
	m.mu.Lock()
	m.daemon, m.logf, m.relay = d, logf, rl
	m.mu.Unlock()
	if err := m.boot(ctx, d); err != nil {
		d.Kill()
		return err
	}
	return nil
}

func (m *machine) boot(ctx context.Context, d *gondolind.Daemon) error {
	// The guest trusts a certificate authority for the HTTPS gondolind
	// inspects; the certificate (never the key) is shown to the guest. Each
	// sandbox has an authority of its own, made by gondolind in the
	// sandbox's folder the first time and read again on every later start:
	// a key that got out of one sandbox's folder signs nothing another
	// sandbox trusts (SPEC 7). gondolind writes the key for its user only.
	caDir := m.caDir()
	if err := os.MkdirAll(caDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(caDir, 0o700); err != nil {
		return err
	}
	ca, err := d.Call(ctx, "mitm_ca", map[string]any{"dir": caDir})
	if err != nil {
		return err
	}
	cert, _ := ca["cert_pem"].(string)
	if cert == "" {
		return errors.New("gondolind gave no certificate for the sandbox's certificate authority")
	}

	// Requests are decided for as long as the machine lives, which is longer
	// than the call that starts it: the decisions get a context of their own.
	hookCtx, stopHooks := context.WithCancel(context.Background())
	go func() { <-d.Done(); stopHooks() }()
	d.Handle("hook_call", func(p map[string]any) (map[string]any, error) { return m.decide(hookCtx, d, p) })
	m.mu.Lock()
	net, changes := m.net, m.netChanges
	m.mu.Unlock()
	if _, err := d.Call(ctx, "configure", m.configure(cert, net)); err != nil {
		return err
	}
	// A change of policy that arrived while gondolind was being configured
	// is sent now; later ones SetNet sends itself.
	m.mu.Lock()
	m.configured = true
	net, changed := m.net, m.netChanges != changes
	m.mu.Unlock()
	if changed {
		if _, err := d.Call(ctx, "policy_update", map[string]any{"policy": m.netPolicy(net)}); err != nil {
			return err
		}
	}
	if _, err := d.Call(ctx, "start", nil); err != nil {
		return err
	}
	bootCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := d.Open(bootCtx, vfsMount, []string{caBind, agentBind, extBind}); err != nil {
		return err
	}
	// The guest mounts what gondolind serves a moment after it is up: the
	// agent, and Groundstop's extensions of it.
	const probe = "[ -x " + agentBind + "/bin/pi ] && [ -f " + extBind + "/gate.ts ]"
	wait := `for i in $(seq 1 100); do ` + probe + ` && exit 0; ` +
		`for d in ` + agentBind + ` ` + extBind + `; do mkdir -p $d; mountpoint -q $d || mount --bind ` + vfsMount + `$d $d 2>/dev/null; done; ` +
		probe + ` && exit 0; sleep 0.05; done; exit 1`
	if _, _, err := d.Run(bootCtx, gondolind.ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", wait}}, nil); err != nil {
		return fmt.Errorf("the agent did not appear in the guest (is pi installed? see: groundstop image agent): %w", err)
	}

	models, settings, err := m.guestModels(ctx)
	if err != nil {
		return err
	}
	if _, _, err := d.Run(bootCtx, gondolind.ExecOptions{Cmd: "/bin/mkdir", Argv: []string{"-p", guestWorkspace, "/root/.pi/agent"}}, nil); err != nil {
		return err
	}
	if err := d.WriteFile(bootCtx, "/root/.pi/agent/models.json", strings.NewReader(models)); err != nil {
		return err
	}
	if err := d.WriteFile(bootCtx, "/root/.pi/agent/settings.json", strings.NewReader(settings)); err != nil {
		return err
	}

	// The workspace is copied in once. A sandbox that is started again
	// finds on its disk what it left there.
	marker := filepath.Join(m.cfg.Dir, "workspace-copied-in")
	if _, err := os.Stat(marker); m.cfg.Workspace != "" && errors.Is(err, os.ErrNotExist) {
		if err := m.copyIn(ctx, d); err != nil {
			return fmt.Errorf("copy the workspace in: %w", err)
		}
		if err := os.WriteFile(marker, nil, 0o600); err != nil {
			return err
		}
	}

	thinking := m.cfg.Thinking
	if thinking == "" {
		thinking = "medium"
	}
	agent, err := d.Exec(gondolind.ExecOptions{
		Cmd: agentBind + "/bin/pi",
		// The workspace's AGENTS.md (or CLAUDE.md) is read as pi reads it
		// anywhere: it is the user's own project, and the guest is the
		// boundary, not what the model reads.
		Argv: append(append([]string{"--mode", "rpc", "--no-session", "--offline"}, piext.Args(guestWorkspace)...),
			"--no-prompt-templates",
			"--provider", "sandbox", "--model", m.cfg.Model.ID, "--thinking", thinking,
		),
		// The guest's environment is made here. Nothing of the host's is passed on.
		Env:   agentEnv(m.cfg.AgentEnv),
		Cwd:   guestWorkspace,
		Stdin: true,
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.agent, m.control = agent, piadapter.New(agent, piadapter.Options{Ask: m.cfg.ApprovalMode == "ask"})
	logf := m.logf
	m.mu.Unlock()

	// What the agent prints as diagnostics is guest text. It goes to a file
	// of its own, bounded, and nowhere else.
	go func() {
		f, err := os.OpenFile(filepath.Join(m.cfg.Dir, "agent-stderr.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			_, _ = io.Copy(io.Discard, agent.Stderr())
			return
		}
		defer f.Close()
		_, _ = io.Copy(f, io.LimitReader(agent.Stderr(), 1<<20))
		_, _ = io.Copy(io.Discard, agent.Stderr())
	}()
	// The machine is over when the agent ends or gondolind does.
	go func() {
		code, err := agent.Wait()
		select {
		case <-d.Done():
			m.exit <- driver.Exit{Code: -1, Err: fmt.Errorf("gondolind ended: %w", d.Err())}
		default:
			if err != nil {
				fmt.Fprintf(logf, "[groundstop] the agent ended: %v\n", err)
			}
			m.exit <- driver.Exit{Code: code}
		}
	}()
	return nil
}

// netPolicy is gondolind's declarative policy for a network policy: its
// NetPolicy, as configure carries it and policy_update replaces it.
//
// Every request is decided in decide, by package gateway. gondolind's own
// rules are a second fence behind it: the same lists again, with the
// relay's host added because that is where a model call is sent once
// decide has rewritten it (relay.go). Private addresses stay blocked, the
// relay's excepted, which only a rewritten model call can name.
func (m *machine) netPolicy(net driver.Net) map[string]any {
	allowed := []string{relayHost}
	switch net.Mode {
	case gateway.Open:
		allowed = []string{"*"}
	case gateway.Gated:
		allowed = append(allowed, net.Allow...)
		if net.Registries {
			allowed = append(allowed, gateway.RegistryHosts()...)
		}
	}
	rules := map[string]any{
		"allowed_hosts":            allowed,
		"allowed_internal_hosts":   []string{relayHost},
		"block_internal_ranges":    true,
		"secrets":                  []any{},
		"replace_secrets_in_query": false,
		"placeholder_mode":         "shared",
	}
	// gondolind lets upgrades through or not for the whole machine. Which
	// request may become a WebSocket is decided in decide, per rule.
	websockets := gateway.Policy{Mode: net.Mode, Allow: net.Allow, Rules: net.Rules}.AllowsWebSockets()
	return map[string]any{"rules": rules, "allow_websockets": websockets}
}

// SetNet replaces the network policy of the running machine. decide uses
// the new one for the next request at once; gondolind's own allow-list
// follows with policy_update.
func (m *machine) SetNet(ctx context.Context, net driver.Net) error {
	net.Allow = append([]string{}, net.Allow...)
	net.Rules = append([]sandboxfile.Rule{}, net.Rules...)
	m.mu.Lock()
	m.net = net
	m.netChanges++
	d, configured := m.daemon, m.configured
	m.mu.Unlock()
	if d == nil || !configured {
		return nil // boot sends it, or the next start uses it
	}
	if _, err := d.Call(ctx, "policy_update", map[string]any{"policy": m.netPolicy(net)}); err != nil {
		return fmt.Errorf("gondolind did not take the new network policy: %w", err)
	}
	return nil
}

// caDir is where the sandbox's own certificate authority is kept: ca.key
// and ca.crt, in the sandbox's folder on the host.
func (m *machine) caDir() string { return filepath.Join(m.cfg.Dir, "ca") }

// configure is the session configuration for gondolind.
func (m *machine) configure(caCert string, net driver.Net) map[string]any {
	g := m.drv.cfg
	return map[string]any{
		"vm": map[string]any{
			"vmm":              "krun",
			"krun_runner_path": g.KrunRunner,
			"kernel_path":      g.Kernel,
			"initrd_path":      g.Initrd,
			"root_disk":        map[string]any{"path": m.cfg.DiskPath, "format": "raw", "read_only": false, "snapshot": false},
			"memory":           fmt.Sprintf("%dM", m.cfg.MemoryBytes>>20),
			"cpus":             m.cfg.CPUs,
			"console":          "none",
		},
		"vfs": map[string]any{
			"mode":       "native",
			"fuse_mount": vfsMount,
			"binds":      []string{caBind, agentBind, extBind},
			"mounts": []any{
				map[string]any{"path": agentBind, "kind": "host", "root": g.AgentDir, "layers": []any{map[string]any{"kind": "readonly"}}},
				map[string]any{"path": caBind, "kind": "static", "layers": []any{}, "files": map[string]any{"/ca.crt": []byte(caCert)}},
				map[string]any{"path": extBind, "kind": "static", "layers": []any{}, "files": extFiles()},
			},
			"hooks":     map[string]any{"before": false, "events": false},
			"transport": "auto",
		},
		"net": map[string]any{
			"mode":   "native",
			"policy": m.netPolicy(net),
			// The sandbox's own certificate authority, the one boot showed
			// the guest; without this gondolind signs with one it keeps for
			// every machine of the user.
			"mitm_dir": m.caDir(),
			// Ask this controller about every request, and about every
			// address gondolind is about to connect to (decideAddress).
			// A request's body is not needed: a model call's is read by
			// the relay.
			"hooks": map[string]any{
				"is_request_allowed": false, "is_ip_allowed": true,
				"on_request": map[string]any{"body": false},
			},
			"limits": map[string]any{"max_request_body_bytes": gateway.MaxModelBody, "max_response_body_bytes": gateway.MaxModelBody},
			"stack": map[string]any{
				"guest_mac":        "02:00:00:00:00:01",
				"checksum_offload": true,
				"dns":              map[string]any{"mode": "synthetic", "synthetic_host_mapping": "per-host"},
			},
			"use_system_roots": true,
			"use_webpki_roots": true,
		},
	}
}

// decide answers gondolind's question about one request of the guest: let
// it through, send it to the model provider, or refuse it. The decision is
// package gateway's; this only carries it.
func (m *machine) decide(ctx context.Context, d *gondolind.Daemon, p map[string]any) (map[string]any, error) {
	phase, _ := p["phase"].(string)
	if phase == "is_ip_allowed" {
		return map[string]any{"action": "allowed", "allowed": m.decideAddress(p["ip"])}, nil
	}
	req, _ := p["request"].(map[string]any)
	if phase != "on_request" || req == nil {
		return map[string]any{"action": "continue"}, nil
	}
	method, _ := req["method"].(string)
	rawURL, _ := req["url"].(string)
	m.mu.Lock()
	net := m.net
	m.mu.Unlock()
	policy := gateway.Policy{
		Mode: net.Mode, Allow: net.Allow, Rules: net.Rules, Registries: net.Registries, ModelHost: modelHost,
		Upstream: fmt.Sprintf("http://%s:%d", m.cfg.Model.Host, m.cfg.Model.Port),
	}
	v := policy.Decide(method, rawURL, asksWebSocket(req["headers"]))
	refuse := func(status int, reason string) (map[string]any, error) {
		m.report(false, v.Model, reason, method, rawURL)
		return map[string]any{"action": "block", "status": status, "status_text": "Forbidden", "message": gateway.Refusal(net.Mode, reason)}, nil
	}
	switch {
	case !v.Allow:
		return refuse(403, v.Reason)
	case !v.Model:
		// gondolind refuses a name that resolves to a private address when
		// it connects. Looking first lets the record say so, instead of
		// "allow" for a request that never left (SPEC 7.3).
		// The same look refuses this computer's own addresses and the
		// networks it is on, which no list of private ranges holds.
		if m.leadsInside(ctx, rawURL) {
			return refuse(403, gateway.ErrInternalName.Error())
		}
		m.report(true, false, "", method, rawURL)
		return map[string]any{"action": "continue"}, nil
	}
	// A model call goes to the relay (relay.go), which checks its body and
	// makes the call to the provider. What the guest said about who it is
	// and where it is going is not passed on, and neither is a header of the
	// relay's own, which only this function sets.
	m.mu.Lock()
	rl := m.relay
	m.mu.Unlock()
	target, err := url.Parse(v.URL)
	if rl == nil || err != nil {
		return refuse(502, "the model relay is not running")
	}
	to := rl.base() + target.EscapedPath()
	if target.RawQuery != "" {
		to += "?" + target.RawQuery
	}
	headers := []any{}
	for _, h := range asList(req["headers"]) {
		pair := asList(h)
		if len(pair) != 2 {
			continue
		}
		name, _ := pair[0].(string)
		switch lower := strings.ToLower(name); {
		case lower == "host", lower == "authorization", lower == "cookie", lower == "transfer-encoding",
			strings.HasPrefix(lower, strings.ToLower(relayHeaderPrefix)):
		default:
			headers = append(headers, pair)
		}
	}
	headers = append(headers, []any{relayTokenHeader, rl.token}, []any{relayGuestURL, rawURL})
	head := map[string]any{"method": method, "url": to, "headers": headers}
	// The body goes on as the guest sent it; the relay reads and checks it.
	return map[string]any{"action": "request", "request": head, "body": map[string]any{"kind": "original"}}, nil
}

// asksWebSocket reports whether a request's headers ask to become a
// WebSocket, or to become anything but HTTP. It must say yes to every
// request gondolind would hand over as a tunnel, or a request judged here
// as a plain one could become a connection nothing records. gondolind
// takes a request for a WebSocket when Upgrade says websocket, or when
// Sec-WebSocket-Key or Sec-WebSocket-Version is there at all, with or
// without Upgrade; and it refuses any other upgrade. So every sign of an
// upgrade counts here: more than gondolind takes, never less.
func asksWebSocket(headers any) bool {
	for _, h := range asList(headers) {
		pair := asList(h)
		if len(pair) != 2 {
			continue
		}
		name, _ := pair[0].(string)
		value, _ := pair[1].(string)
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "upgrade", "sec-websocket-key", "sec-websocket-version":
			if value != "" {
				return true
			}
		case "connection":
			for _, token := range strings.Split(value, ",") {
				if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
					return true
				}
			}
		}
	}
	return false
}

// inside reports whether an address is one no sandbox may reach in any
// mode: the private ranges, this computer's own addresses, and the
// networks its interfaces are on.
func (m *machine) inside(ip stdnet.IP) bool {
	return gateway.InternalIP(ip) || m.hostNets().holds(ip)
}

// leadsInside reports whether the host of an allowed request is an address
// no sandbox may reach, or a name that resolves to one. A name that does
// not resolve is left to gondolind, which fails the request in the same
// way.
//
// This look is for the record and for a plain answer to the guest. What
// holds the line is decideAddress: gondolind resolves the name again when
// it connects, and asks about the address it got.
func (m *machine) leadsInside(ctx context.Context, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return true
	}
	host := u.Hostname()
	if ip := stdnet.ParseIP(host); ip != nil {
		return m.inside(ip)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := stdnet.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if m.inside(a.IP) {
			return true
		}
	}
	return false
}

// decideAddress answers gondolind's question about one address it is about
// to connect to, after it resolved the name itself: info is the hook
// call's "ip" (hostname, ip, port). gondolind connects to the address it
// asked about, so a name that answers with a public address when the
// request is decided and with this computer's when the connection is made
// gets nowhere.
//
// Loopback is allowed for one destination only: the relay's own address
// and port, where decide sends a model call. gondolind's own rules allow
// the relay's host on any port; this narrows it to the one.
func (m *machine) decideAddress(info any) bool {
	a, _ := info.(map[string]any)
	hostname, _ := a["hostname"].(string)
	text, _ := a["ip"].(string)
	ip := stdnet.ParseIP(text)
	if ip == nil {
		return false
	}
	var port int64 = -1
	switch n := a["port"].(type) {
	case int64:
		port = n
	case uint64:
		if n <= 65535 {
			port = int64(n)
		}
	}
	if !m.inside(ip) {
		return true
	}
	m.mu.Lock()
	rl := m.relay
	m.mu.Unlock()
	if rl == nil || hostname != relayHost {
		return false
	}
	at, ok := rl.ln.Addr().(*stdnet.TCPAddr)
	return ok && at.IP.Equal(ip) && int64(at.Port) == port
}

func (m *machine) report(allowed, model bool, reason, method, url string) {
	if m.cfg.OnRequest != nil {
		m.cfg.OnRequest(allowed, model, reason, method, url)
	}
}

func asList(v any) []any {
	list, _ := v.([]any)
	return list
}

// copyIn sends the workspace folder to the guest as one archive.
func (m *machine) copyIn(ctx context.Context, d *gondolind.Daemon) error {
	// -o: the files belong to the guest's root, whoever owns them here.
	p, err := d.Exec(gondolind.ExecOptions{Cmd: "/bin/tar", Argv: []string{"-x", "-o", "-C", guestWorkspace}, Stdin: true})
	if err != nil {
		return err
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout()) }()
	var stderr strings.Builder
	go func() {
		_, _ = io.Copy(&stderr, io.LimitReader(p.Stderr(), 16<<10))
		_, _ = io.Copy(io.Discard, p.Stderr())
	}()

	werr := writeTar(p, m.cfg.Workspace, m.cfg.Exclude)
	_ = p.CloseStdin()
	code, err := p.Wait()
	switch {
	case werr != nil:
		return werr
	case err != nil:
		return err
	case code != 0:
		return fmt.Errorf("the guest could not unpack the workspace: %s", strings.TrimSpace(stderr.String()))
	}
	return ctx.Err()
}

// writeTar archives a folder: regular files, folders and symbolic links.
// Anything else in it (sockets, devices) is left out, and so is every path
// exclude names, a folder with all that is in it.
func writeTar(w io.Writer, root string, exclude func(rel string) bool) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		if exclude != nil && exclude(filepath.ToSlash(rel)) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		link := ""
		switch {
		case info.Mode().IsRegular(), info.IsDir():
		case info.Mode()&fs.ModeSymlink != 0:
			if link, err = os.Readlink(path); err != nil {
				return err
			}
		default:
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			hdr.Name += "/"
		}
		// Who owns a file here says nothing in the guest.
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// Limits on what is taken out of a guest in one collection.
const (
	maxCollectFile  = 256 << 20
	maxCollectTotal = 2 << 30
	maxCollectFiles = 200000
)

// Collect copies the guest's workspace into dst on the host, which is made
// anew. The archive is written by the guest, so it is read as hostile: only
// regular files and folders are taken, under names that stay inside dst,
// within the limits above. Of a file's mode only whether it can be run is
// kept. Links are not followed and not created, so nothing the guest names
// can reach outside dst; a second name of a file (a hard link) comes back as
// a copy of it.
func (m *machine) Collect(ctx context.Context, dst string) ([]driver.Refused, error) {
	m.mu.Lock()
	d := m.daemon
	m.mu.Unlock()
	if d == nil {
		return nil, errors.New("the machine is not running")
	}
	tmp := dst + ".collecting"
	if err := os.RemoveAll(tmp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	p, err := d.Exec(gondolind.ExecOptions{Cmd: "/bin/tar", Argv: []string{"-c", "-C", guestWorkspace, "."}})
	if err != nil {
		return nil, err
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stderr()) }()
	type result struct {
		refused []driver.Refused
		err     error
	}
	done := make(chan result, 1)
	go func() {
		refused, err := readTar(p.Stdout(), tmp)
		_, _ = io.Copy(io.Discard, p.Stdout())
		done <- result{refused, err}
	}()
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		_ = p.Signal(9)
		res.err = ctx.Err()
	}
	if res.err != nil {
		os.RemoveAll(tmp)
		return nil, res.err
	}
	if err := os.RemoveAll(dst); err != nil {
		return nil, err
	}
	return res.refused, os.Rename(tmp, dst)
}

// maxRefusedListed bounds the list of paths a collection reports as not
// taken.
const maxRefusedListed = 1000

// readTar reads the guest's archive of its workspace into dst. It returns
// the paths it did not take although they are files of the guest: a name
// that is the same file as one already taken, on a file system that does
// not tell names apart by case, and a second name of a file that was not
// taken itself.
func readTar(r io.Reader, dst string) ([]driver.Refused, error) {
	tr := tar.NewReader(r)
	var total int64
	var refused []driver.Refused
	refuse := func(name, why string) {
		if len(refused) < maxRefusedListed {
			refused = append(refused, driver.Refused{Path: filepath.ToSlash(name), Why: why})
		}
	}
	// taken are the names written so far, as the archive spelled them.
	taken := map[string]bool{}
	// create makes a new file. Nothing is written through a name that
	// exists: a name the archive gives twice ends the collection, and a
	// name that only this file system takes for one already written (it
	// differs in case) is passed over.
	create := func(name string, exec bool) (*os.File, error) {
		target := filepath.Join(dst, name)
		if taken[name] {
			return nil, fmt.Errorf("the guest's archive names %q twice", filepath.ToSlash(name))
		}
		perm := fs.FileMode(0o644)
		if exec {
			perm = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			if collides(dst, name) {
				refuse(name, "its name differs only in case from another path, which this computer cannot tell apart")
				return nil, nil
			}
			return nil, err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			if collides(dst, name) {
				refuse(name, "its name differs only in case from another path, which this computer cannot tell apart")
				return nil, nil
			}
			return nil, err
		}
		if err = f.Chmod(perm); err != nil { // the umask does not decide
			f.Close()
			return nil, err
		}
		taken[name] = true
		return f, nil
	}
	for files := 0; ; files++ {
		hdr, err := tr.Next()
		if err == io.EOF {
			return refused, nil
		}
		if err != nil {
			return nil, err
		}
		if files > maxCollectFiles {
			return nil, errors.New("the guest's workspace has too many files to collect")
		}
		name := filepath.Clean(filepath.FromSlash(hdr.Name))
		if name == "." {
			continue
		}
		if !filepath.IsLocal(name) {
			return nil, fmt.Errorf("the guest's archive names a path outside the workspace: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(filepath.Join(dst, name), 0o755); err != nil {
				if collides(dst, name) {
					continue // its files say so, each for itself
				}
				return nil, err
			}
		case tar.TypeReg:
			if hdr.Size > maxCollectFile {
				return nil, fmt.Errorf("%q is larger than a collected file may be", hdr.Name)
			}
			if total += hdr.Size; total > maxCollectTotal {
				return nil, errors.New("the guest's workspace is larger than a collection may be")
			}
			f, err := create(name, hdr.Mode&0o111 != 0)
			if err != nil {
				return nil, err
			}
			if f == nil {
				continue
			}
			_, err = io.Copy(f, io.LimitReader(tr, hdr.Size))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return nil, err
			}
		case tar.TypeLink:
			// A second name of a file: tar writes the content once and the
			// other names as links to it. The name is taken as a copy of
			// that file, which must be one this collection wrote.
			first := filepath.Clean(filepath.FromSlash(hdr.Linkname))
			if !filepath.IsLocal(first) || !taken[first] {
				refuse(name, "it is a second name of a file that was not collected")
				continue
			}
			src, err := os.Open(filepath.Join(dst, first))
			if err != nil {
				return nil, err
			}
			fi, err := src.Stat()
			if err != nil || !fi.Mode().IsRegular() {
				src.Close()
				refuse(name, "it is a second name of a file that was not collected")
				continue
			}
			if total += fi.Size(); total > maxCollectTotal {
				src.Close()
				return nil, errors.New("the guest's workspace is larger than a collection may be")
			}
			f, err := create(name, fi.Mode()&0o111 != 0)
			if err != nil || f == nil {
				src.Close()
				if err != nil {
					return nil, err
				}
				continue
			}
			_, err = io.Copy(f, src)
			src.Close()
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return nil, err
			}
		default:
			// Symbolic links, devices and the rest are not taken.
		}
	}
}

// collides reports whether name cannot be made in dst because a path
// already there stands in its way: the file itself, or a file where one of
// its folders would be.
func collides(dst, name string) bool {
	for p := name; p != "." && p != string(filepath.Separator); p = filepath.Dir(p) {
		if fi, err := os.Lstat(filepath.Join(dst, p)); err == nil && (p == name || !fi.IsDir()) {
			return true
		}
	}
	return false
}

// Control is the agent, in the supervisor's guest protocol.
func (m *machine) Control() io.ReadWriteCloser {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.control
}

// Wait delivers one value when the machine is off.
func (m *machine) Wait() <-chan driver.Exit { return m.exit }

// Stop ends the agent and shuts the machine down.
func (m *machine) Stop(ctx context.Context) error {
	m.mu.Lock()
	d, control := m.daemon, m.control
	m.mu.Unlock()
	if d == nil {
		return nil
	}
	if control != nil {
		_ = control.Close()
	}
	err := d.Shutdown(ctx)
	m.closeLog()
	return err
}

// Kill turns the machine off at once.
func (m *machine) Kill() error {
	m.mu.Lock()
	d := m.daemon
	m.mu.Unlock()
	if d != nil {
		d.Kill()
		<-d.Done()
	}
	m.closeLog()
	return nil
}

func (m *machine) closeLog() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logf != nil {
		m.logf.Close()
		m.logf = nil
	}
}
