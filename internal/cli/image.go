package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/image"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// The "image" commands make what every sandbox starts from: the base disk
// and the agent. They do the work themselves, in a virtual machine of their
// own, and do not need the daemon. The work is in package image.

// imageParts reads where the driver's parts are: config.toml, and the data
// directory for what it leaves out.
func imageParts() (hostconfig.Runtime, hostconfig.Gondolin, error) {
	rt := hostconfig.DefaultRuntime()
	layout, err := statedir.Resolve()
	if err != nil {
		return rt, hostconfig.Gondolin{}, err
	}
	cfg, err := hostconfig.Load(layout.ConfigFile())
	return rt, cfg.Gondolin, err
}

// progress is where a build says what it is doing: the output, or the
// error output when the output is kept for JSON.
func (a *App) progress(c *command) io.Writer {
	if *c.json {
		return a.Stderr
	}
	return a.Stdout
}

// interruptible returns a context that ends when the user presses Ctrl-C,
// which stops a build's machine.
func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// ---- image build ----

func (a *App) cmdImageBuild(args []string) int {
	const synopsis = "image build [--size <GB>] [--package <name>]... [--playwright <version>] [--json]"
	c := a.newCommand("image build")
	c.about = "Builds the base disk, which every new sandbox gets a copy of: the stock guest, grown, with\n" +
		"git, ripgrep and a headless browser. The build runs in a virtual machine that may reach\n" +
		"Alpine's package host and the npm registry and nothing else, and it says which hosts it\n" +
		"reached. The disk that was there is kept as base.previous.img. It takes a few minutes."
	size := c.fs.Int("size", image.DefaultDiskGB, "the size of the disk in GB; it is sparse, so space is used as it is written")
	var extra stringList
	c.fs.Var(&extra, "package", "one more Alpine package to install; give one for each")
	playwright := c.fs.String("playwright", image.DefaultPlaywright, `the version of playwright-core to install beside the browser, or "none"`)
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	rt, parts, err := imageParts()
	if err != nil {
		return a.fail(c, err)
	}
	if *playwright == "none" {
		*playwright = ""
	}
	ctx, cancel := interruptible()
	defer cancel()
	err = image.Build(ctx, image.BuildOptions{
		Parts: parts, StockRootFS: rt.StockRootFS(), DiskGB: *size,
		Packages: append(append([]string{}, image.DefaultPackages...), extra...), Playwright: *playwright,
		Out: a.progress(c),
	})
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(image.Inspect(rt, parts))
	}
	return ExitOK
}

// ---- image agent ----

func (a *App) cmdImageAgent(args []string) int {
	const synopsis = "image agent [--version <version>] [--json]"
	c := a.newCommand("image agent")
	c.about = "Installs pi, the agent that runs in a sandbox, into the agent's folder, which every sandbox\n" +
		"is shown read-only. npm runs in a virtual machine that may reach the npm registry and\n" +
		"nothing else, with install scripts off. The folder that was there is kept with\n" +
		"\".previous\" added, so sandboxes that run from it keep running."
	version := c.fs.String("version", image.DefaultPi, "the version of pi")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	rt, parts, err := imageParts()
	if err != nil {
		return a.fail(c, err)
	}
	ctx, cancel := interruptible()
	defer cancel()
	if err := image.InstallAgent(ctx, image.AgentOptions{Parts: parts, StockRootFS: rt.StockRootFS(), Version: *version, Out: a.progress(c)}); err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(image.Inspect(rt, parts))
	}
	return ExitOK
}

// ---- image ls ----

func (a *App) cmdImageLs(args []string) int {
	const synopsis = "image ls [--json]"
	c := a.newCommand("image ls")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	rt, parts, err := imageParts()
	if err != nil {
		return a.fail(c, err)
	}
	info := image.Inspect(rt, parts)
	if *c.json {
		a.printJSON(info)
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	row := func(name string, d image.Disk, missing string) {
		if !d.Present {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", name, missing, d.Path)
			return
		}
		fmt.Fprintf(tw, "%s\t%d GB, %d MB on disk, built %s\t%s\n", name, d.Bytes>>30, d.OnDisk>>20, d.Built.Format("2006-01-02 15:04"), d.Path)
	}
	row("base disk", info.BaseDisk, "not built (groundstop image build)")
	row("previous", info.Previous, "none")
	agent := "not installed (groundstop image agent)"
	if info.Pi != "" {
		agent = "pi " + info.Pi
	}
	fmt.Fprintf(tw, "agent\t%s\t%s\n", agent, info.AgentDir)
	if info.Guest != "" {
		fmt.Fprintf(tw, "guest\tbuild %s\t%s\n", info.Guest, rt.Guest())
	}
	tw.Flush()
	return ExitOK
}
