package image

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// DefaultPi is the version of pi that Groundstop's adapter and extensions
// were written against.
const DefaultPi = "1.5.2"

// piPackage is pi's package in the npm registry.
const piPackage = "@earendil-works/pi-coding-agent"

// AgentOptions say how the agent is installed.
type AgentOptions struct {
	// Parts are the driver's parts; Parts.AgentDir is where the agent goes.
	Parts hostconfig.Gondolin
	// StockRootFS is the root file system the installing machine boots.
	StockRootFS string
	// Version is the version of pi.
	Version string
	// Out takes the progress.
	Out io.Writer
}

// InstallAgent installs pi for the guest into the agent's folder. npm runs
// in a machine that can reach the npm registry and nothing else, with
// install scripts off, and writes into a new folder that takes the place of
// the old one only when pi answers in it. The folder that was there is kept
// beside it with ".previous" added, so that machines which run from it keep
// running.
func InstallAgent(ctx context.Context, opt AgentOptions) error {
	if !versionShape.MatchString(opt.Version) {
		return fmt.Errorf("%q is not a version of pi", opt.Version)
	}
	if _, err := os.Stat(opt.StockRootFS); err != nil {
		return fmt.Errorf("the stock root file system is missing (%s): install it with \"make runtime\" in a checkout of Groundstop", opt.StockRootFS)
	}
	agent := filepath.Clean(opt.Parts.AgentDir)
	parent := filepath.Dir(agent)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	building := agent + ".building"
	if err := os.RemoveAll(building); err != nil {
		return err
	}
	if err := os.Mkdir(building, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(building)

	// The machine boots a throwaway copy of the stock root file system,
	// grown so that npm has room for its cache.
	disk := filepath.Join(parent, filepath.Base(agent)+".building.img")
	defer os.Remove(disk)
	if err := clone(opt.StockRootFS, disk); err != nil {
		return err
	}
	if err := os.Truncate(disk, 4<<30); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(parent, filepath.Base(agent)+".install.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()

	fmt.Fprintf(opt.Out, "Installing pi %s in a machine that may reach %s.\n", opt.Version, npmHost)
	v, err := startVM(ctx, vmConfig{Parts: opt.Parts, Disk: disk, MemoryMB: 4096, CPUs: 4, Hosts: []string{npmHost}, Opt: building, Log: logf, Out: opt.Out})
	if err != nil {
		return err
	}
	defer v.kill()
	if _, err := v.sh(ctx, time.Minute, "resize2fs /dev/vda 2>&1 | tail -1"); err != nil {
		return err
	}
	install := "npm install -g --prefix /opt --cache /tmp/npm-cache --ignore-scripts --no-audit --no-fund " + piPackage + "@" + opt.Version + " 2>&1 | tail -5"
	if _, err := v.sh(ctx, 20*time.Minute, install); err != nil {
		return err
	}
	out, err := v.sh(ctx, time.Minute, "/opt/bin/pi --version")
	if err != nil {
		return fmt.Errorf("pi does not answer where it was installed: %w", err)
	}
	if !strings.Contains(out, opt.Version) {
		return fmt.Errorf("pi says it is version %q, not %s", strings.TrimSpace(out), opt.Version)
	}
	_ = v.stop(ctx)
	reached, refused := v.hosts()
	fmt.Fprintf(opt.Out, "Hosts the install reached: %s\n", orNone(reached))
	if len(refused) > 0 {
		return fmt.Errorf("the install asked for hosts it may not reach (%s), so it is not used", strings.Join(refused, ", "))
	}

	previous := agent + ".previous"
	if err := os.RemoveAll(previous); err != nil {
		return err
	}
	if err := os.Rename(agent, previous); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(building, agent); err != nil {
		return err
	}
	fmt.Fprintf(opt.Out, "Installed pi %s in %s. Sandboxes started from now on use it.\n", opt.Version, agent)
	return nil
}

// Info is what "groundstop image ls" shows.
type Info struct {
	// DataDir is where the driver's parts are.
	DataDir string `json:"data_dir"`
	// BaseDisk is the disk every sandbox starts from; Previous is the one
	// before the last build. A disk that is not there has no size.
	BaseDisk Disk `json:"base_disk"`
	Previous Disk `json:"previous_base_disk"`
	// AgentDir is the agent's folder and Pi the version of pi in it, or "".
	AgentDir string `json:"agent_dir"`
	Pi       string `json:"pi_version,omitempty"`
	// Guest is the build of the stock guest the kernel is from, or "".
	Guest string `json:"guest_build,omitempty"`
}

// Disk is one base disk.
type Disk struct {
	Path string `json:"path"`
	// Bytes is the size the guest sees, OnDisk what the file takes.
	Bytes   int64      `json:"bytes,omitempty"`
	OnDisk  int64      `json:"bytes_on_disk,omitempty"`
	Built   *time.Time `json:"built,omitempty"`
	Present bool       `json:"present"`
}

// Inspect reports what is installed.
func Inspect(rt hostconfig.Runtime, parts hostconfig.Gondolin) Info {
	info := Info{
		DataDir:  rt.Root,
		BaseDisk: disk(parts.BaseDisk),
		Previous: disk(filepath.Join(filepath.Dir(parts.BaseDisk), "base.previous.img")),
		AgentDir: parts.AgentDir,
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if data, err := os.ReadFile(filepath.Join(parts.AgentDir, "lib", "node_modules", filepath.FromSlash(piPackage), "package.json")); err == nil && json.Unmarshal(data, &pkg) == nil {
		info.Pi = pkg.Version
	}
	if data, err := os.ReadFile(filepath.Join(rt.Guest(), "BUILD")); err == nil {
		info.Guest = strings.TrimSpace(string(data))
	}
	return info
}

func disk(path string) Disk {
	d := Disk{Path: path}
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		t := fi.ModTime()
		d.Present, d.Bytes, d.OnDisk, d.Built = true, fi.Size(), onDisk(path), &t
	}
	return d
}
