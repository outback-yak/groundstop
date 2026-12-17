package image

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// Defaults of the base disk.
const (
	DefaultDiskGB     = 8
	DefaultPlaywright = "1.63.0"
)

// DefaultPackages are the Alpine packages of the base disk beyond the stock
// root file system: git and ripgrep for the agent's own work, and a
// headless browser so that an agent can look at the pages it builds.
// Alpine's Chromium is used because the builds that Playwright and
// Puppeteer download need glibc. The guest has no GPU, so WebGL runs on
// Mesa's software renderer.
var DefaultPackages = []string{"git", "ripgrep", "chromium", "mesa-egl", "mesa-gles", "mesa-dri-gallium", "font-noto"}

// The hosts a build of the base disk may reach.
const (
	alpineHost = "dl-cdn.alpinelinux.org"
	npmHost    = "registry.npmjs.org"
)

// chromiumConf is appended to Chromium's own flags by Alpine's launcher.
const chromiumConf = `# Groundstop sandbox defaults, appended to chromium.conf by the launcher (written by "groundstop image build").
# There is no display and no GPU: always headless, and WebGL on Mesa's llvmpipe, which Chromium
# blocklists unless told otherwise. It runs as root inside the machine, which is the boundary, so
# Chromium's own sandbox is off. The last group stops Chromium calling Google at start.
CHROMIUM_FLAGS="$CHROMIUM_FLAGS --headless --no-sandbox --disable-dev-shm-usage --use-angle=gl-egl --ignore-gpu-blocklist"
CHROMIUM_FLAGS="$CHROMIUM_FLAGS --disable-component-update --disable-background-networking --disable-features=NetworkTimeServiceQuerying --no-first-run --no-default-browser-check"
# The account lookup (accounts.google.com/ListAccounts) ignores the sign-in policy: send it to a closed local port.
CHROMIUM_FLAGS="$CHROMIUM_FLAGS --gaia-url=http://127.0.0.1:9"
`

// chromiumPolicy says the same as managed policies. Flags alone do not
// hold: Playwright adds its own --disable-features after the launcher's,
// and policies apply however Chromium is started.
const chromiumPolicy = `{
  "BrowserNetworkTimeQueriesEnabled": false,
  "ComponentUpdatesEnabled": false,
  "MetricsReportingEnabled": false,
  "BrowserSignin": 0,
  "SyncDisabled": true,
  "SpellcheckEnabled": false,
  "TranslateEnabled": false,
  "DefaultSearchProviderEnabled": false,
  "SearchSuggestEnabled": false,
  "NetworkPredictionOptions": 2
}
`

// smoke is a bare launch, as an agent would write it. It must report Mesa's
// llvmpipe, and Chromium's own record of the network must stay empty.
const smoke = `import { chromium } from "playwright-core";
const browser = await chromium.launch({ executablePath: "/usr/bin/chromium", args: ["--log-net-log=/tmp/net-playwright.json"] });
const page = await browser.newPage();
console.log("webgl:", await page.evaluate(() => {
  const gl = document.createElement("canvas").getContext("webgl2");
  return gl ? gl.getParameter(gl.getExtension("WEBGL_debug_renderer_info").UNMASKED_RENDERER_WEBGL) : "none";
}));
await browser.close();
`

// BuildOptions say how the base disk is built.
type BuildOptions struct {
	// Parts are the driver's parts; Parts.BaseDisk is where the disk goes.
	Parts hostconfig.Gondolin
	// StockRootFS is the root file system the build starts from.
	StockRootFS string
	// DiskGB is the size of the disk. It is sparse: space is used as it is
	// written.
	DiskGB int
	// Packages are the Alpine packages to add.
	Packages []string
	// Playwright is the version of playwright-core to install beside
	// Chromium, or "" for none.
	Playwright string
	// Out takes the progress.
	Out io.Writer
}

var (
	packageShape = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]*$`)
	versionShape = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.]+)?$`)
)

// Build makes the base disk. The disk that was there is kept beside it as
// base.previous.img, and nothing replaces it unless every check passed.
func Build(ctx context.Context, opt BuildOptions) error {
	if opt.DiskGB < 2 || opt.DiskGB > 1024 {
		return fmt.Errorf("the disk must be 2 to 1024 GB, not %d", opt.DiskGB)
	}
	for _, p := range opt.Packages {
		if !packageShape.MatchString(p) {
			return fmt.Errorf("%q is not the name of an Alpine package", p)
		}
	}
	if opt.Playwright != "" && !versionShape.MatchString(opt.Playwright) {
		return fmt.Errorf("%q is not a version of playwright-core", opt.Playwright)
	}
	if _, err := os.Stat(opt.StockRootFS); err != nil {
		return fmt.Errorf("the stock root file system is missing (%s): install it with \"make runtime\" in a checkout of Groundstop", opt.StockRootFS)
	}
	base := opt.Parts.BaseDisk
	dir := filepath.Dir(base)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	building := filepath.Join(dir, "base.building.img")
	defer os.Remove(building)
	if err := clone(opt.StockRootFS, building); err != nil {
		return err
	}
	if err := os.Truncate(building, int64(opt.DiskGB)<<30); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(dir, "build.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()

	browser := false
	for _, p := range opt.Packages {
		browser = browser || p == "chromium"
	}
	hosts := []string{alpineHost}
	if browser && opt.Playwright != "" {
		hosts = append(hosts, npmHost)
	}
	fmt.Fprintf(opt.Out, "Building the base disk (%d GB, sparse) in a machine that may reach %s.\n", opt.DiskGB, strings.Join(hosts, " and "))
	v, err := startVM(ctx, vmConfig{Parts: opt.Parts, Disk: building, MemoryMB: 2048, CPUs: 4, Hosts: hosts, Log: logf, Out: opt.Out})
	if err != nil {
		return err
	}
	if err := buildInGuest(ctx, v, opt, browser); err != nil {
		v.kill()
		return err
	}
	if err := v.stop(ctx); err != nil {
		return fmt.Errorf("the build's machine did not shut down in order, so its disk is not used: %w", err)
	}
	reached, refused := v.hosts()
	fmt.Fprintf(opt.Out, "Hosts the build reached: %s\n", orNone(reached))
	if len(refused) > 0 {
		return fmt.Errorf("the build asked for hosts it may not reach (%s), so its disk is not used", strings.Join(refused, ", "))
	}

	if _, err := os.Stat(base); err == nil {
		if err := clone(base, filepath.Join(dir, "base.previous.img")); err != nil {
			return err
		}
	}
	if err := os.Chmod(building, 0o600); err != nil {
		return err
	}
	if err := os.Rename(building, base); err != nil {
		return err
	}
	fmt.Fprintf(opt.Out, "Built %s: %d GB, %d MB on disk. Sandboxes started from now on use it.\n", base, opt.DiskGB, onDisk(base)>>20)
	return nil
}

func buildInGuest(ctx context.Context, v *vm, opt BuildOptions, browser bool) error {
	// The file system still has the size of the stock image.
	out, err := v.sh(ctx, time.Minute, "resize2fs /dev/vda 2>&1 | tail -1; df -k / | tail -1")
	if err != nil {
		return err
	}
	if !grown(out, opt.DiskGB) {
		return errors.New("the root file system did not grow to the size of the disk")
	}
	if _, err := v.sh(ctx, time.Minute, "touch /usr/local/probe && rm /usr/local/probe && mkdir -p /workspace && echo the root file system is writable"); err != nil {
		return err
	}
	if len(opt.Packages) > 0 {
		if _, err := v.sh(ctx, 20*time.Minute, "apk add --no-cache "+strings.Join(opt.Packages, " ")+" 2>&1 | tail -3"); err != nil {
			return err
		}
	}
	if browser {
		if err := v.write(ctx, "/etc/chromium/groundstop.conf", chromiumConf); err != nil {
			return err
		}
		if _, err := v.sh(ctx, time.Minute, "mkdir -p /etc/chromium/policies/managed"); err != nil {
			return err
		}
		if err := v.write(ctx, "/etc/chromium/policies/managed/groundstop.json", chromiumPolicy); err != nil {
			return err
		}
		if opt.Playwright != "" {
			if err := checkBrowser(ctx, v, opt.Playwright); err != nil {
				return err
			}
		}
		// What the checks left behind must not be in every sandbox.
		if _, err := v.sh(ctx, time.Minute, "rm -rf /tmp/smoke.mjs /tmp/smoke.png /tmp/net-*.json /root/.config/chromium /root/.cache /root/.npm /root/.pki; chromium --version"); err != nil {
			return err
		}
	}
	_, err = v.sh(ctx, time.Minute, "git --version; rg --version | head -1; sync")
	return err
}

// checkBrowser installs playwright-core and proves the browser: a bare
// launch must draw WebGL on the software renderer and contact nothing.
func checkBrowser(ctx context.Context, v *vm, version string) error {
	// Linked at /node_modules, so that a script anywhere can import it.
	if _, err := v.sh(ctx, 10*time.Minute, "npm install -g --no-audit --no-fund playwright-core@"+version+" 2>&1 | tail -2 && ln -sfn /usr/local/lib/node_modules /node_modules"); err != nil {
		return err
	}
	if err := v.write(ctx, "/tmp/smoke.mjs", smoke); err != nil {
		return err
	}
	_, before := v.hosts()
	out, err := v.sh(ctx, 3*time.Minute, "cd /tmp && node smoke.mjs 2>&1 | tail -5")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "llvmpipe") {
		return errors.New("the browser check failed: a bare launch did not draw WebGL on llvmpipe")
	}
	// And the way an agent might use it without Playwright, which turns
	// most of Chromium's calls home off by itself.
	if _, err := v.sh(ctx, 3*time.Minute, "chromium --screenshot=/tmp/smoke.png --window-size=400,300 --virtual-time-budget=3000 --log-net-log=/tmp/net-cli.json 'data:text/html,<h1>ok</h1>' 2>&1 | grep -c 'bytes written'"); err != nil {
		return err
	}
	// HTTPS calls fail at the handshake, since Chromium does not trust the
	// machine's certificate authority, and so never reach the host's record.
	// Chromium's own record of the network has them.
	called, err := v.sh(ctx, time.Minute, `grep -ohE '"url":"(https?|wss?)://[^"/]+' /tmp/net-*.json | cut -d'"' -f4 | grep -vE '://(127\.0\.0\.1|localhost)(:|$)' | sort -u; true`)
	if err != nil {
		return err
	}
	_, after := v.hosts()
	if strings.TrimSpace(called) != "" || len(after) != len(before) {
		return fmt.Errorf("the browser check failed: a bare launch must contact nothing, and it tried %s %s",
			strings.Join(strings.Fields(called), ", "), strings.Join(after, ", "))
	}
	return nil
}

// grown reports whether df's last line shows a file system close to the
// size of the disk.
func grown(df string, diskGB int) bool {
	lines := strings.Split(strings.TrimSpace(df), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 2 {
		return false
	}
	var kb int64
	if _, err := fmt.Sscan(fields[1], &kb); err != nil {
		return false
	}
	return kb >= int64(diskGB)<<20*85/100 // ext4 keeps some of the disk for itself
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}
