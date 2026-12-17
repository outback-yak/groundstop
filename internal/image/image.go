// Package image makes the two things every sandbox of the gondolin driver
// starts from: the base disk, which each sandbox gets a copy of, and the
// agent, which each sandbox is shown read-only.
//
// Both are made inside a virtual machine of their own, never on the host:
// the packages they install are other people's code, and the machine that
// installs them can reach the package hosts it needs and nothing else.
// Every host a build asked for is reported, so a package that calls home
// while it is installed is seen.
//
// This is not the image store of SPEC section 14 (OCI images by digest),
// which is not built. It is the one image this version runs.
package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/gondolind"
	"github.com/outback-yak/groundstop/internal/hostconfig"
)

const (
	// vfsMount and the binds are where the guest finds what gondolind serves.
	vfsMount = "/data"
	caBind   = "/etc/gondolin/mitm"
	optBind  = "/opt"

	// maxBody bounds a request or an answer of a build. Packages are large.
	maxBody = 1 << 30
)

// vm is a machine that lives for one build.
type vm struct {
	d   *gondolind.Daemon
	out io.Writer

	mu    sync.Mutex
	asked map[string]bool // hosts the guest asked for, and whether it was let through
}

// vmConfig says what a build's machine is made of.
type vmConfig struct {
	Parts hostconfig.Gondolin
	// Disk is the machine's root disk, which it may write.
	Disk     string
	MemoryMB int
	CPUs     int
	// Hosts are the only hosts the guest may reach.
	Hosts []string
	// Opt, when set, is a host folder the guest may write at /opt.
	Opt string
	// Log takes gondolind's own diagnostics; Out takes the progress.
	Log io.Writer
	Out io.Writer
}

// startVM boots a build's machine.
func startVM(ctx context.Context, cfg vmConfig) (*vm, error) {
	for name, path := range map[string]string{
		"gondolind": cfg.Parts.Gondolind, "the libkrun runner": cfg.Parts.KrunRunner,
		"the guest's kernel": cfg.Parts.Kernel, "the guest's initrd": cfg.Parts.Initrd,
	} {
		if _, err := os.Stat(path); err != nil {
			return nil, fmt.Errorf("%s is missing (%s): install the driver's parts with \"make runtime\" in a checkout of Groundstop", name, path)
		}
	}
	d, err := gondolind.Start(ctx, cfg.Parts.Gondolind, nil, cfg.Log, nil)
	if err != nil {
		return nil, err
	}
	v := &vm{d: d, out: cfg.Out, asked: map[string]bool{}}
	if err := v.boot(ctx, cfg); err != nil {
		d.Kill()
		return nil, err
	}
	return v, nil
}

func (v *vm) boot(ctx context.Context, cfg vmConfig) error {
	ca, err := v.d.Call(ctx, "mitm_ca", nil)
	if err != nil {
		return err
	}
	cert, _ := ca["cert_pem"].(string)

	allowed := map[string]bool{}
	for _, h := range cfg.Hosts {
		allowed[h] = true
	}
	// Every request is put to this function. gondolind's own list is the
	// same list again, behind it.
	v.d.Handle("hook_call", func(p map[string]any) (map[string]any, error) {
		req, _ := p["request"].(map[string]any)
		if phase, _ := p["phase"].(string); phase != "on_request" || req == nil {
			return map[string]any{"action": "continue"}, nil
		}
		rawURL, _ := req["url"].(string)
		host := ""
		if u, err := url.Parse(rawURL); err == nil {
			host = strings.ToLower(u.Hostname())
		}
		v.mu.Lock()
		v.asked[host] = allowed[host]
		v.mu.Unlock()
		if !allowed[host] {
			return map[string]any{"action": "block", "status": 403, "status_text": "Forbidden", "message": "this build may not reach that host"}, nil
		}
		return map[string]any{"action": "continue"}, nil
	})

	binds := []string{caBind}
	mounts := []any{
		map[string]any{"path": caBind, "kind": "static", "layers": []any{}, "files": map[string]any{"/ca.crt": []byte(cert)}},
	}
	if cfg.Opt != "" {
		binds = append(binds, optBind)
		mounts = append(mounts, map[string]any{"path": optBind, "kind": "host", "root": cfg.Opt, "layers": []any{}})
	}
	configure := map[string]any{
		"vm": map[string]any{
			"vmm":              "krun",
			"krun_runner_path": cfg.Parts.KrunRunner,
			"kernel_path":      cfg.Parts.Kernel,
			"initrd_path":      cfg.Parts.Initrd,
			"root_disk":        map[string]any{"path": cfg.Disk, "format": "raw", "read_only": false, "snapshot": false},
			"memory":           fmt.Sprintf("%dM", cfg.MemoryMB),
			"cpus":             cfg.CPUs,
			"console":          "none",
		},
		"vfs": map[string]any{
			"mode": "native", "fuse_mount": vfsMount, "binds": binds, "mounts": mounts,
			"hooks": map[string]any{"before": false, "events": false}, "transport": "auto",
		},
		"net": map[string]any{
			"mode": "native",
			"policy": map[string]any{
				"rules": map[string]any{
					"allowed_hosts": cfg.Hosts, "allowed_internal_hosts": []string{}, "block_internal_ranges": true,
					"secrets": []any{}, "replace_secrets_in_query": false, "placeholder_mode": "shared",
				},
				"allow_websockets": false,
			},
			"hooks": map[string]any{
				"is_request_allowed": false, "is_ip_allowed": false,
				"on_request": map[string]any{"body": false},
			},
			"limits": map[string]any{"max_request_body_bytes": maxBody, "max_response_body_bytes": maxBody},
			"stack": map[string]any{
				"guest_mac": "02:00:00:00:00:01", "checksum_offload": true,
				"dns": map[string]any{"mode": "synthetic", "synthetic_host_mapping": "per-host"},
			},
			"use_system_roots": true,
			"use_webpki_roots": true,
		},
	}
	if _, err := v.d.Call(ctx, "configure", configure); err != nil {
		return err
	}
	if _, err := v.d.Call(ctx, "start", nil); err != nil {
		return err
	}
	bootCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := v.d.Open(bootCtx, vfsMount, binds); err != nil {
		return err
	}
	if cfg.Opt != "" {
		// The guest mounts what gondolind serves a moment after it is up.
		wait := `for i in $(seq 1 100); do mkdir -p /opt; mountpoint -q /opt || mount --bind ` + vfsMount + `/opt /opt 2>/dev/null; ` +
			`mountpoint -q /opt && exit 0; sleep 0.05; done; exit 1`
		if _, _, err := v.d.Run(bootCtx, gondolind.ExecOptions{Cmd: "/bin/sh", Argv: []string{"-c", wait}}, nil); err != nil {
			return fmt.Errorf("the folder for the agent did not appear in the guest: %w", err)
		}
	}
	return nil
}

// sh runs a shell command in the guest to its end, shows it and the last
// lines it printed, and returns everything it printed. A command that exits
// with another status than 0 is an error.
func (v *vm) sh(ctx context.Context, timeout time.Duration, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := time.Now()
	fmt.Fprintf(v.out, "$ %s\n", command)
	out, _, err := v.d.Run(ctx, gondolind.ExecOptions{
		Cmd: "/bin/sh", Argv: []string{"-c", "{ " + command + "\n} 2>&1"},
		Env: []string{"HOME=/root", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"},
	}, nil)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	for _, line := range lines {
		if line != "" {
			fmt.Fprintf(v.out, "  %s\n", line)
		}
	}
	fmt.Fprintf(v.out, "  (%s)\n", time.Since(started).Round(100*time.Millisecond))
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return out, fmt.Errorf("%q did not end within %s", command, timeout)
	}
	return out, err
}

// write puts a file into the guest.
func (v *vm) write(ctx context.Context, path, content string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return v.d.WriteFile(ctx, path, strings.NewReader(content))
}

// hosts lists the hosts the guest asked for: those it reached, and those it
// was refused.
func (v *vm) hosts() (reached, refused []string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for host, ok := range v.asked {
		if ok {
			reached = append(reached, host)
		} else {
			refused = append(refused, host)
		}
	}
	sort.Strings(reached)
	sort.Strings(refused)
	return reached, refused
}

// stop shuts the machine down in order, so that its disk is whole.
func (v *vm) stop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := v.d.Shutdown(ctx); err != nil {
		v.d.Kill()
		return err
	}
	return nil
}

// kill turns the machine off at once, for a build that failed.
func (v *vm) kill() { v.d.Kill() }

// clone copies a file without copying its content where the file system can
// share it (APFS, and Linux file systems with reflinks).
func clone(src, dst string) error {
	_ = os.Remove(dst)
	flag := "--reflink=auto"
	if runtime.GOOS == "darwin" {
		flag = "-c"
	}
	if out, err := exec.Command("cp", flag, src, dst).CombinedOutput(); err != nil {
		return fmt.Errorf("copy %s: %w: %s", filepath.Base(src), err, strings.TrimSpace(string(out)))
	}
	return os.Chmod(dst, 0o600)
}

// onDisk is the space a file takes, which for a sparse or shared file is
// less than its size.
func onDisk(path string) int64 {
	out, err := exec.Command("du", "-k", path).Output()
	if err != nil {
		return 0
	}
	var kb int64
	_, _ = fmt.Sscan(string(out), &kb)
	return kb << 10
}
