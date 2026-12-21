//go:build unix

// Package host runs a sandbox's agent on this computer, with the user's
// rights, in the project folder itself (SPEC 14.1). It is the opposite of
// what Groundstop is for, and exists because some work needs what only the
// host has: Xcode, the simulators, a GPU, programs and settings the guest
// does not carry. The user switches it on in the host's settings, and
// confirms it, with a warning, every time such a sandbox starts.
//
// Nothing here is a boundary. The agent can read and change any file the
// user can, reach any address, and use the user's accounts; Groundstop
// neither limits nor records what it does. What the driver does is keep
// the agent from tripping over the user's own setup:
//
//   - pi gets a configuration folder of its own in the sandbox's folder, so
//     it never reads or changes the user's ~/.pi;
//   - the environment is the user's login shell's, so the programs of their
//     terminal are found, without the variables whose names look like
//     secrets;
//   - Groundstop's extensions and skills are written into the sandbox's
//     folder, rendered for the host (package piext), and pi loads those and
//     no others;
//   - pi and what it starts run in a process group of their own, which a
//     stop ends whole; pi ends by itself when its input closes, so the agent
//     dies with its supervisor.
package host

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/piadapter"
	"github.com/outback-yak/groundstop/internal/piconfig"
	"github.com/outback-yak/groundstop/internal/piext"
	"github.com/outback-yak/groundstop/internal/proc"
)

// Name selects this driver for a sandbox.
const Name = "host"

// Warning is shown wherever a sandbox of this driver is started or listed.
const Warning = "this agent runs on this computer with your user's rights, not in a sandbox: it can read and change any of your files, use your accounts and reach any address, and Groundstop neither limits nor records what it does"

// MinNode is the oldest Node.js the agent runs on (pi's package.json).
var MinNode = [3]int{22, 19, 0}

// Folder is the folder inside a sandbox's directory that this driver
// keeps: the extensions, pi's configuration, the kit's log, background
// jobs and checkpoints.
const Folder = "host"

var info = driver.Info{Name: Name, Isolation: driver.IsolationNone, Warning: Warning, Host: true}

// Info describes the driver without opening it.
func Info() driver.Info { return info }

// Driver runs agents on this computer.
type Driver struct {
	// AgentDir holds pi, the same install the guests are shown at /opt.
	AgentDir string
	// PiModels is a list of models in pi's own format, asked first
	// (gondolin.pi_models), or empty.
	PiModels string
	// DataDir is Groundstop's data directory: where a copy of
	// playwright-core for the page checker is looked for, under host/.
	DataDir string
	// Env returns the environment the agent starts from; nil means the
	// user's login shell's (LoginEnv). Tests set it.
	Env func(ctx context.Context) map[string]string
}

// New returns the driver for the agent that host configuration names.
func New(cfg hostconfig.Gondolin) (*Driver, error) {
	d := &Driver{AgentDir: cfg.AgentDir, PiModels: cfg.PiModels, DataDir: hostconfig.DataDir()}
	if _, err := os.Stat(d.piBin()); err != nil {
		return nil, fmt.Errorf("the agent is not installed (%s); run: groundstop setup", d.piBin())
	}
	return d, nil
}

func (d *Driver) piBin() string { return filepath.Join(d.AgentDir, "bin", "pi") }

// Info implements driver.Driver.
func (d *Driver) Info() driver.Info { return info }

// Check reports what stops an agent from starting on this computer: the
// agent missing, or Node.js. It is what the daemon asks before it offers
// the driver.
func (d *Driver) Check(ctx context.Context) error {
	_, err := d.node(d.env(ctx))
	return err
}

func (d *Driver) env(ctx context.Context) map[string]string {
	if d.Env != nil {
		return d.Env(ctx)
	}
	return LoginEnv(ctx)
}

// node finds Node.js on the PATH of env and checks its version.
func (d *Driver) node(env map[string]string) (string, error) {
	path := ""
	for _, dir := range filepath.SplitList(env["PATH"]) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, "node")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			path = p
			break
		}
	}
	need := fmt.Sprintf("%d.%d", MinNode[0], MinNode[1])
	if path == "" {
		return "", fmt.Errorf("an agent on this computer needs Node.js %s or later, and none is on your login shell's PATH; install it (for example: brew install node)", need)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("%s --version: %w", path, err)
	}
	if !atLeast(strings.TrimSpace(string(out)), MinNode) {
		return "", fmt.Errorf("an agent on this computer needs Node.js %s or later; %s is %s", need, path, strings.TrimSpace(string(out)))
	}
	return path, nil
}

// atLeast reports whether a version such as v26.9.0 is min or later.
func atLeast(v string, min [3]int) bool {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	for i := 0; i < 3; i++ {
		n := 0
		if i < len(parts) {
			digits := strings.TrimFunc(parts[i], func(r rune) bool { return r < '0' || r > '9' })
			n, _ = strconv.Atoi(digits)
		}
		if n != min[i] {
			return n > min[i]
		}
	}
	return true
}

// Create implements driver.Driver. Nothing is made before the start: the
// agent works in the project folder as it is.
func (d *Driver) Create(_ context.Context, cfg driver.Config) (driver.Machine, error) {
	if cfg.Mount != nil {
		return nil, errors.New("an agent on this computer works in its folder itself; mount mode does not apply")
	}
	if cfg.Workspace == "" {
		return nil, errors.New("an agent on this computer needs a folder to work in")
	}
	if fi, err := os.Stat(cfg.Workspace); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("the folder %s is not there", cfg.Workspace)
	}
	return &machine{d: d, cfg: cfg, exit: make(chan driver.Exit, 1)}, nil
}

// Destroy implements driver.Driver. It removes what the driver keeps in the
// sandbox's directory, never the project folder.
func (d *Driver) Destroy(_ context.Context, cfg driver.Config) error {
	return os.RemoveAll(filepath.Join(cfg.Dir, Folder))
}

type machine struct {
	d   *Driver
	cfg driver.Config

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.Reader
	control *piadapter.Bridge
	exit    chan driver.Exit
	done    chan struct{}
}

func (m *machine) folder(parts ...string) string {
	return filepath.Join(append([]string{m.cfg.Dir, Folder}, parts...)...)
}

// Start writes the agent's files and starts pi in the project folder.
func (m *machine) Start(ctx context.Context) error {
	if m.cfg.Model == nil {
		return errors.New(m.cfg.NoModel)
	}
	m.mu.Lock()
	started := m.cmd != nil
	m.mu.Unlock()
	if started {
		return errors.New("the agent was already started")
	}
	base := m.d.env(ctx)
	node, err := m.d.node(base)
	if err != nil {
		return err
	}
	lib := m.folder("lib")
	if err := writeLib(lib); err != nil {
		return fmt.Errorf("write the agent's extensions: %w", err)
	}
	piDir := m.folder("pi")
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		return err
	}
	server := "http://" + stdnet.JoinHostPort(m.cfg.Model.Host, strconv.Itoa(m.cfg.Model.Port))
	models, settings, err := piconfig.Files(ctx, m.cfg.Model.ID, server, server+"/v1", m.d.PiModels)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(piDir, "models.json"), []byte(models), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(piDir, "settings.json"), []byte(settings), 0o600); err != nil {
		return err
	}
	jobs := m.folder("jobs")
	if err := os.MkdirAll(jobs, 0o700); err != nil {
		return err
	}

	thinking := m.cfg.Thinking
	if thinking == "" {
		thinking = "medium"
	}
	args := append([]string{m.d.piBin(), "--mode", "rpc", "--no-session", "--offline"}, piext.ArgsAt(lib, m.cfg.Workspace)...)
	args = append(args, "--no-prompt-templates", "--provider", piconfig.Provider, "--model", m.cfg.Model.ID, "--thinking", thinking)
	cmd := exec.Command(node, args...)
	cmd.Dir = m.cfg.Workspace
	cmd.Env = agentEnv(base, m.cfg.AgentEnv, map[string]string{
		"PI_CODING_AGENT_DIR":          piDir,
		"GROUNDSTOP_PLACE":             string(piext.Host),
		"GROUNDSTOP_LIB":               lib,
		"GROUNDSTOP_WORKSPACE":         m.cfg.Workspace,
		"GROUNDSTOP_KIT_LOG":           m.folder("kit.jsonl"),
		"GROUNDSTOP_JOBS_DIR":          jobs,
		"GROUNDSTOP_CHECKPOINTS":       m.folder("checkpoints.git"),
		"GROUNDSTOP_PLAYWRIGHT":        m.d.playwright(node),
		"GROUNDSTOP_PLAYWRIGHT_PREFIX": filepath.Join(m.d.DataDir, "host"),
	}, filepath.Join(lib, "bin"))
	proc.NewGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	// What the agent prints as diagnostics goes to a file of its own,
	// bounded, as a guest's does.
	errLog, err := os.OpenFile(filepath.Join(m.cfg.Dir, "agent-stderr.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	cmd.Stderr = &limited{w: errLog, left: 1 << 20}
	if err := cmd.Start(); err != nil {
		errLog.Close()
		return fmt.Errorf("start the agent: %w", err)
	}
	a := &agent{stdin: stdin, stdout: stdout}
	m.mu.Lock()
	m.cmd, m.stdin, m.stdout = cmd, stdin, stdout
	m.control = piadapter.New(a, piadapter.Options{Ask: m.cfg.ApprovalMode == "ask"})
	m.done = make(chan struct{})
	done := m.done
	m.mu.Unlock()
	_ = os.WriteFile(m.folder("agent.pid"), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600)

	go func() {
		err := cmd.Wait()
		errLog.Close()
		ex := driver.Exit{Code: cmd.ProcessState.ExitCode()}
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			ex.Err = err
		}
		// What pi started in its group, and the background jobs the kit
		// started in groups of their own, end with it.
		_ = proc.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
		m.endJobs()
		close(done)
		m.exit <- ex
	}()
	return nil
}

// writeLib writes Groundstop's extensions and skills, rendered for the
// host, into dir, replacing what an earlier start left there: the files
// are this binary's.
func writeLib(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	for name, data := range piext.FilesFor(piext.Host, dir) {
		p := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(name, "/")))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o444)
		if strings.HasPrefix(name, "/bin/") {
			mode = 0o555
		}
		if err := os.WriteFile(p, data, mode); err != nil {
			return err
		}
	}
	return nil
}

// playwright returns a copy of playwright-core for the page checker: the
// one in Groundstop's data directory, else the one installed globally
// beside node, else "".
func (d *Driver) playwright(node string) string {
	for _, dir := range []string{
		filepath.Join(d.DataDir, "host", "node_modules", "playwright-core"),
		filepath.Join(filepath.Dir(filepath.Dir(node)), "lib", "node_modules", "playwright-core"),
	} {
		if _, err := os.Stat(filepath.Join(dir, "index.mjs")); err == nil {
			return dir
		}
	}
	return ""
}

// endJobs ends the kit's background jobs that are still running. The kit
// ends them itself when pi exits normally; this covers a pi that was
// killed. Only the jobs of this start are named in the folder.
func (m *machine) endJobs() {
	dir := m.folder("jobs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".pid") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 1 {
				_ = proc.SignalGroup(pid, syscall.SIGKILL)
			}
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

func (m *machine) Control() io.ReadWriteCloser {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.control
}

func (m *machine) Wait() <-chan driver.Exit { return m.exit }

// Stop closes pi's input, which ends it, and ends its group by force once
// half of ctx's time has passed, and at once when ctx is done.
func (m *machine) Stop(ctx context.Context) error {
	m.mu.Lock()
	cmd, stdin, done := m.cmd, m.stdin, m.done
	m.mu.Unlock()
	if cmd == nil {
		return nil
	}
	_ = stdin.Close()
	grace := time.Second
	if deadline, ok := ctx.Deadline(); ok {
		grace = time.Until(deadline) / 2
	}
	select {
	case <-done:
		return nil
	case <-time.After(grace):
	case <-ctx.Done():
	}
	_ = proc.SignalGroup(cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}
	_ = proc.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
	<-done
	return nil
}

// Kill ends pi and its group at once.
func (m *machine) Kill() error {
	m.mu.Lock()
	cmd := m.cmd
	m.mu.Unlock()
	if cmd == nil {
		return nil
	}
	return proc.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
}

// agent is pi as the pi adapter sees it.
type agent struct {
	stdin  io.WriteCloser
	stdout io.Reader
}

func (a *agent) Write(p []byte) (int, error) { return a.stdin.Write(p) }
func (a *agent) CloseStdin() error           { return a.stdin.Close() }
func (a *agent) Stdout() io.Reader           { return a.stdout }

// limited writes up to left bytes to w and drops the rest.
type limited struct {
	w    io.Writer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := len(p)
	if l.left <= 0 {
		return n, nil
	}
	if len(p) > l.left {
		p = p[:l.left]
	}
	l.left -= len(p)
	_, err := l.w.Write(p)
	return n, err
}

// secretName matches the names of environment variables that are left out
// of the agent's environment because they look like secrets. It is a guard
// against a secret ending up in the model's context or a log by accident,
// not a boundary: the agent can read the user's files.
var secretName = regexp.MustCompile(`(?i)(KEY|SECRET|TOKEN|PASSWORD|PASSWD|PASSPHRASE|CREDENTIAL|AUTH|COOKIE|SESSION|PRIVATE)`)

// shellOnly are variables of the shell that read the environment, or of the
// user's own agent and Groundstop, that mean nothing to the agent's.
var shellOnly = map[string]bool{
	"_": true, "PWD": true, "OLDPWD": true, "SHLVL": true, "PS1": true, "PS2": true, "PROMPT": true, "RPROMPT": true,
	"TERM_PROGRAM": true, "TERM_PROGRAM_VERSION": true, "TMUX": true, "TMUX_PANE": true, "STY": true,
	"NODE_OPTIONS": true, "COLORTERM": true,
}

// agentEnv is the agent's environment: the base (the login shell's) without
// what looks like a secret and without anything of pi's or Groundstop's,
// then what the sandbox file asks for (agent.env), then the driver's own,
// which wins, with bin put first on the PATH. GROUNDSTOP_KIT is the one
// name of the driver's that a sandbox file may set.
func agentEnv(base, asked, own map[string]string, bin string) []string {
	env := map[string]string{}
	for k, v := range base {
		if secretName.MatchString(k) || shellOnly[k] || strings.HasPrefix(k, "PI_") || strings.HasPrefix(k, "GROUNDSTOP_") {
			continue
		}
		env[k] = v
	}
	if env["PATH"] == "" {
		env["PATH"] = defaultPath()
	}
	env["GROUNDSTOP_KIT"] = "{}"
	for k, v := range asked {
		env[k] = v
	}
	for k, v := range map[string]string{
		"PI_OFFLINE": "1", "PI_SKIP_VERSION_CHECK": "1", "PI_TELEMETRY": "0",
		"TERM": "dumb", "PAGER": "cat", "GIT_PAGER": "cat",
	} {
		env[k] = v
	}
	for k, v := range own {
		if v == "" {
			delete(env, k)
			continue
		}
		env[k] = v
	}
	if bin != "" {
		env["PATH"] = bin + string(filepath.ListSeparator) + env["PATH"]
	}
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, k := range names {
		out = append(out, k+"="+env[k])
	}
	return out
}

// defaultPath is the PATH used when the login shell gave none: the
// system's, with Homebrew's in front.
func defaultPath() string {
	if runtime.GOOS == "darwin" {
		return "/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	}
	return "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
}

// Markers around the environment the login shell prints.
const (
	envStart = "__GROUNDSTOP_ENV_START__"
	envEnd   = "__GROUNDSTOP_ENV_END__"
)

// LoginEnv returns the environment the user's login shell sets up: what
// their terminal has, which the daemon, started by the login service, does
// not. The shell runs as a login shell, and interactively so that what
// version managers add in an rc file is there too, with no terminal and
// for at most ten seconds. When that fails it is tried without -i, and when
// that fails too the daemon's own environment is used, with a PATH that
// has Homebrew's programs.
func LoginEnv(ctx context.Context) map[string]string {
	shell := os.Getenv("SHELL")
	if shell == "" || !filepath.IsAbs(shell) {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	script := "printf '%s' '" + envStart + "'; /usr/bin/env -0; printf '%s' '" + envEnd + "'"
	for _, flags := range [][]string{{"-l", "-i", "-c"}, {"-l", "-c"}} {
		if env := shellEnv(ctx, shell, flags, script); env != nil && env["PATH"] != "" {
			return env
		}
	}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	env["PATH"] = defaultPath() + ":" + env["PATH"]
	return env
}

func shellEnv(ctx context.Context, shell string, flags []string, script string) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, append(flags, script)...)
	cmd.Dir = os.Getenv("HOME")
	// A shell with no terminal and its own session cannot take the user's
	// terminal, wherever the daemon was started from.
	proc.Detach(cmd)
	cmd.Env = os.Environ()
	var out bytes.Buffer
	cmd.Stdout = &limited{w: &out, left: 4 << 20}
	if err := cmd.Run(); err != nil && out.Len() == 0 {
		return nil
	}
	data := out.Bytes()
	i := bytes.LastIndex(data, []byte(envStart))
	if i < 0 {
		return nil
	}
	data = data[i+len(envStart):]
	j := bytes.Index(data, []byte(envEnd))
	if j < 0 {
		return nil
	}
	env := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data[:j]))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	sc.Split(func(b []byte, atEOF bool) (int, []byte, error) {
		if k := bytes.IndexByte(b, 0); k >= 0 {
			return k + 1, b[:k], nil
		}
		if atEOF && len(b) > 0 {
			return len(b), b, nil
		}
		return 0, nil, nil
	})
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && k != "" {
			env[k] = v
		}
	}
	return env
}

var (
	_ driver.Driver  = (*Driver)(nil)
	_ driver.Machine = (*machine)(nil)
)
