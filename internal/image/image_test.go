package image

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/hostconfig"
)

func TestGrown(t *testing.T) {
	for df, want := range map[string]bool{
		"resize2fs 1.47.3 (8-Jul-2025)\n/dev/root              8001740    174092   7821876   2% /": true,
		"/dev/root              1998672    174092   1700000   9% /":                                false, // still the stock size
		"/dev/root":         false,
		"":                  false,
		"/dev/root x y z /": false,
	} {
		if got := grown(df, 8); got != want {
			t.Errorf("grown(%q) = %v, want %v", df, got, want)
		}
	}
}

// What is asked for is checked before anything is copied or started: these
// words end up in a shell command in the build's machine.
func TestBuildRefusesBadRequests(t *testing.T) {
	dir := t.TempDir()
	stock := filepath.Join(dir, "rootfs.ext4")
	if err := os.WriteFile(stock, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	parts := hostconfig.Runtime{Root: dir}.Gondolin()
	ok := BuildOptions{Parts: parts, StockRootFS: stock, DiskGB: 8, Packages: []string{"git"}, Playwright: "1.63.0", Out: &bytes.Buffer{}}
	for name, c := range map[string]struct {
		change func(*BuildOptions)
		want   string
	}{
		"a disk too small":       {func(o *BuildOptions) { o.DiskGB = 1 }, "2 to 1024 GB"},
		"a package with a shell": {func(o *BuildOptions) { o.Packages = []string{"git; curl evil"} }, "Alpine package"},
		"a package with a flag":  {func(o *BuildOptions) { o.Packages = []string{"--allow-untrusted"} }, "Alpine package"},
		"a version with a shell": {func(o *BuildOptions) { o.Playwright = "1.0.0 && id" }, "playwright-core"},
		"no stock file system":   {func(o *BuildOptions) { o.StockRootFS = filepath.Join(dir, "none") }, "groundstop start"},
	} {
		opt := ok
		c.change(&opt)
		if err := Build(context.Background(), opt); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, c.want)
		}
	}
	if _, err := os.Stat(parts.BaseDisk); err == nil {
		t.Error("a refused build left a base disk")
	}
	for _, version := range []string{"latest", "1.5", "1.5.2; id", ""} {
		err := InstallAgent(context.Background(), AgentOptions{Parts: parts, StockRootFS: stock, Version: version, Out: &bytes.Buffer{}})
		if err == nil || !strings.Contains(err.Error(), "version of pi") {
			t.Errorf("pi %q: %v", version, err)
		}
	}
}

func TestInspect(t *testing.T) {
	dir := t.TempDir()
	rt := hostconfig.Runtime{Root: dir}
	parts := rt.Gondolin()

	// Nothing installed.
	info := Inspect(rt, parts)
	if info.BaseDisk.Present || info.Previous.Present || info.Pi != "" || info.Guest != "" {
		t.Fatalf("empty data directory: %+v", info)
	}

	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(parts.BaseDisk, "disk")
	write(filepath.Join(parts.AgentDir, "lib", "node_modules", "@earendil-works", "pi-coding-agent", "package.json"), `{"version":"1.5.2"}`)
	write(filepath.Join(rt.Guest(), "BUILD"), "abc-123\n")
	info = Inspect(rt, parts)
	if !info.BaseDisk.Present || info.BaseDisk.Bytes != 4 || info.BaseDisk.Built == nil || info.Previous.Present {
		t.Errorf("disks: %+v, %+v", info.BaseDisk, info.Previous)
	}
	if info.Pi != "1.5.2" || info.Guest != "abc-123" || info.AgentDir != parts.AgentDir {
		t.Errorf("agent and guest: %+v", info)
	}
}
