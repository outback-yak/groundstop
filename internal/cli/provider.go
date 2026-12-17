package cli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// The "provider" commands. A provider is a model endpoint (SPEC 8): a model
// server on this computer, which Groundstop can start and stop, or a remote
// service. The commands only ask the daemon; the work is in the packages
// provider and modelrunner.

// ---- provider ls ----

func (a *App) cmdProviderLs(args []string) int {
	const synopsis = "provider ls [--json]"
	c := a.newCommand("provider ls")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	list, err := cl.Providers(background())
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(api.ProviderList{Providers: list})
		return ExitOK
	}
	if len(list) == 0 {
		fmt.Fprintln(a.Stdout, "No model providers. Add one with: groundstop provider add <name> --url <url>")
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tWHERE\tSTATE\tADDRESS\tMODEL\tFILES\tABOUT")
	for _, p := range list {
		name := p.Name
		if p.Default {
			name += " (default)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", name, where(p), stateOf(p), p.BaseURL, p.Model, filesOf(p), p.Label)
	}
	tw.Flush()
	return ExitOK
}

func where(p api.Provider) string {
	if p.Remote {
		return "remote"
	}
	return "local"
}

// stateOf says what a provider's server is doing, in the words of a person.
func stateOf(p api.Provider) string {
	switch p.State {
	case api.ProviderRemote:
		return "-"
	case modelrunner.External:
		return "ready (not started by Groundstop)"
	case modelrunner.Stopped:
		if p.ServedBy != "" {
			return "stopped (" + p.ServedBy + " runs there)"
		}
		if !p.Startable() {
			return "not answering"
		}
	}
	return p.State
}

// filesOf says whether a provider's model files are there, and how far
// their download is.
func filesOf(p api.Provider) string {
	dl := p.Download
	switch {
	case dl == nil:
		return "-"
	case dl.State == api.DownloadRunning:
		return "downloading " + progress(dl)
	case p.Installed:
		return "installed"
	case dl.State == api.DownloadFailed:
		return "download failed"
	case p.Downloadable && dl.BytesDone > 0:
		return "partly downloaded " + progress(dl)
	case p.Downloadable:
		return "not downloaded"
	}
	return "missing"
}

// progress is "45% of 21.3 GB, 12.0 MB/s, 25 min left", as much of it as is known.
func progress(dl *api.Download) string {
	var parts []string
	if dl.BytesTotal > 0 {
		parts = append(parts, fmt.Sprintf("%d%% of %s", dl.BytesDone*100/dl.BytesTotal, size(dl.BytesTotal)))
	} else {
		parts = append(parts, size(dl.BytesDone))
	}
	if dl.BytesPerSecond != nil {
		parts = append(parts, size(int64(*dl.BytesPerSecond))+"/s")
	}
	if dl.ETASeconds != nil {
		parts = append(parts, (time.Duration(*dl.ETASeconds)*time.Second).Round(time.Second).String()+" left")
	}
	return strings.Join(parts, ", ")
}

// size writes a number of bytes the way a disk's maker does.
func size(n int64) string {
	switch {
	case n >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(n)/1e12)
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1f kB", float64(n)/1e3)
	}
	return fmt.Sprintf("%d B", n)
}

// ---- provider add ----

// stringList is a flag that may be given more than once.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, " ") }
func (l *stringList) Set(s string) error { *l = append(*l, s); return nil }

// byteSize is a flag that takes a number of bytes, with an optional unit:
// 21300000000, 21.3GB or 24GiB.
type byteSize int64

func (b *byteSize) String() string { return strconv.FormatInt(int64(*b), 10) }

func (b *byteSize) Set(s string) error {
	n, err := parseSize(s)
	*b = byteSize(n)
	return err
}

var sizeShape = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*([kKMGTP]?)(i?)[bB]?$`)

func parseSize(s string) (int64, error) {
	m := sizeShape.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, fmt.Errorf("%q is not a size; give bytes, or a number with kB, MB, GB, TB, KiB, MiB, GiB or TiB", s)
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	unit := float64(1000)
	if m[3] == "i" {
		unit = 1024
	} else if m[2] == "" && strings.Contains(m[1], ".") {
		return 0, fmt.Errorf("%q: a number of bytes has no fraction", s)
	}
	if m[2] != "" {
		power := strings.Index("KMGTP", strings.ToUpper(m[2])) + 1
		v *= math.Pow(unit, float64(power))
	}
	if v > 1<<62 {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return int64(v), nil
}

func (a *App) cmdProviderAdd(args []string) int {
	const synopsis = "provider add <name> --url <url> [--model <id>] [--secret <reference>] [--file <path>]... " +
		"[--download <program> [--download-arg <argument>]...] [--download-bytes <size>] [--memory-bytes <size>] [--json] [-- <program> <argument>...]"
	c := a.newCommand("provider add")
	c.about = "Adds a model provider to this computer's configuration.\n\n" +
		"A provider on this computer (a loopback address) is local. Give the command that starts its model\n" +
		"server after \"--\", and Groundstop can start and stop it for you:\n" +
		"  groundstop provider add local --url http://127.0.0.1:8080 --model qwen4-35b-a3b -- /path/to/start-model-server\n\n" +
		"A provider anywhere else is remote. Using one sends the conversation off this computer, so a\n" +
		"sandbox that names it has to be accepted first:\n" +
		"  groundstop provider add hosted --url https://api.example.com/v1 --model example-large --secret env:EXAMPLE_KEY\n\n" +
		"A local provider may name its model's files, and the command that downloads them; then\n" +
		"\"groundstop provider download\" fetches them and shows how far it is:\n" +
		"  groundstop provider add local --url http://127.0.0.1:8080 \\\n" +
		"    --file /models/qwen4/model.gguf --download-bytes 21.3GB --memory-bytes 24GB \\\n" +
		"    --download /path/to/download.sh --download-arg qwen4 \\\n" +
		"    -- /path/to/start-model-server qwen4"
	baseURL := c.fs.String("url", "", "address of the endpoint, such as http://127.0.0.1:8080")
	model := c.fs.String("model", "", "model to ask for, replacing the one a sandbox names")
	secret := c.fs.String("secret", "", `where the secret is kept: "env:NAME" or "keychain:service/account"; never the secret itself`)
	var files, downloadArgs stringList
	var downloadBytes, memoryBytes byteSize
	c.fs.Var(&files, "file", "a model file by its absolute path; give one --file for each")
	download := c.fs.String("download", "", "the program, by its absolute path, that downloads the model files")
	c.fs.Var(&downloadArgs, "download-arg", "an argument for the download program; give one for each, in order")
	c.fs.Var(&downloadBytes, "download-bytes", "the size of the model files once downloaded, such as 21.3GB")
	c.fs.Var(&memoryBytes, "memory-bytes", "the memory the model needs when served, such as 24GB")
	if code := a.parse(c, synopsis, args, 1, 64); code >= 0 {
		return code
	}
	if *baseURL == "" {
		return a.usageError(c, synopsis, "--url is needed")
	}
	if *download == "" && len(downloadArgs) > 0 {
		return a.usageError(c, synopsis, "--download-arg needs --download, the program it is an argument for")
	}
	p := provider.Provider{
		Name: c.args[0], Kind: provider.KindOpenAIChat, BaseURL: *baseURL,
		Model: *model, Secret: *secret, Command: c.args[1:],
		Files: files, DownloadBytes: int64(downloadBytes), MemoryBytes: int64(memoryBytes),
	}
	if *download != "" {
		p.Download = append([]string{*download}, downloadArgs...)
	}
	// Where the address is decides whether the provider is remote; the
	// user is told, not asked.
	local, err := provider.OnThisComputer(p.BaseURL)
	if err != nil {
		return a.usageError(c, synopsis, err.Error())
	}
	p.Remote = !local
	if err := p.Validate(); err != nil {
		return a.usageError(c, synopsis, err.Error())
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	added, err := cl.AddProvider(background(), p)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(added)
		return ExitOK
	}
	switch {
	case added.Remote:
		fmt.Fprintf(a.Stdout, "Added the remote provider %s. A sandbox that uses it sends the conversation to %s.\n", added.Name, added.BaseURL)
	case added.Downloadable && !added.Installed:
		fmt.Fprintf(a.Stdout, "Added the local provider %s. Its model files are not there yet; download them with: groundstop provider download %s\n", added.Name, added.Name)
	case added.Startable():
		fmt.Fprintf(a.Stdout, "Added the local provider %s. Start its model server with: groundstop provider start %s\n", added.Name, added.Name)
	default:
		fmt.Fprintf(a.Stdout, "Added the local provider %s. It has no command, so you start its model server yourself.\n", added.Name)
	}
	return ExitOK
}

// ---- provider rm ----

func (a *App) cmdProviderRm(args []string) int {
	const synopsis = "provider rm <name> [--json]"
	c := a.newCommand("provider rm")
	c.about = "Removes a provider from this computer's configuration. A model server Groundstop started is stopped first, by you."
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	name, code := a.providerName(c, synopsis, c.args[0])
	if code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	if err := cl.RemoveProvider(background(), name); err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(api.Removed{ID: name, Removed: true})
	} else {
		fmt.Fprintf(a.Stdout, "Removed the provider %s.\n", name)
	}
	return ExitOK
}

// ---- provider start ----

func (a *App) cmdProviderStart(args []string) int {
	const synopsis = "provider start [name] [--switch] [--no-wait] [--json]"
	c := a.newCommand("provider start")
	c.about = "Starts a local provider's model server and waits until the model is loaded. The server keeps\n" +
		"running when the daemon stops. With one startable provider, or a default in config.toml\n" +
		"([models] default), the name can be left out.\n\n" +
		"Providers may share an address, such as one model in several quantizations or on several\n" +
		"runtimes, and only one of them can run there. --switch stops the one that runs and starts this\n" +
		"one; agents at work lose their model until it has loaded. A sandbox file that names no provider\n" +
		"uses the one that runs, or the default when none or several run."
	noWait := c.fs.Bool("no-wait", false, "return at once instead of waiting for the model to load")
	switchOver := c.fs.Bool("switch", false, "stop the provider whose model server runs at the same address first")
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	name, code := a.startable(c, cl, synopsis, false)
	if code >= 0 {
		return code
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	p, err := cl.StartProvider(ctx, name, *switchOver)
	if err != nil {
		return a.fail(c, err)
	}
	if p.State == modelrunner.Starting && !*noWait {
		if !*c.json {
			fmt.Fprintf(a.Stderr, "Started %s (process %d). Waiting for the model to load; its output is in %s\n", name, p.PID, p.Log)
		}
		for p.State == modelrunner.Starting {
			select {
			case <-ctx.Done():
				return a.fail(c, fmt.Errorf("stopped waiting; the model server of %s is still starting. See: groundstop provider ls", name))
			case <-time.After(500 * time.Millisecond):
			}
			if p, err = cl.Provider(ctx, name); err != nil {
				return a.fail(c, err)
			}
		}
	}
	if p.State == modelrunner.Stopped {
		msg := fmt.Sprintf("the model server of %s started and then stopped", name)
		if p.LogTail != "" {
			msg += ". Its output ends with:\n" + p.LogTail
		}
		return a.fail(c, &api.Error{Code: "provider_failed", Message: msg})
	}
	if *c.json {
		a.printJSON(p)
		return ExitOK
	}
	switch p.State {
	case modelrunner.Ready:
		fmt.Fprintf(a.Stdout, "The provider %s is ready at %s.\n", name, p.BaseURL)
	case modelrunner.External:
		fmt.Fprintf(a.Stdout, "Something already answers at %s that Groundstop did not start. It is used as it is; nothing was started.\n", p.BaseURL)
	default:
		fmt.Fprintf(a.Stdout, "The provider %s is %s (process %d).\n", name, p.State, p.PID)
	}
	return ExitOK
}

// ---- provider stop ----

func (a *App) cmdProviderStop(args []string) int {
	const synopsis = "provider stop [name] [--json]"
	c := a.newCommand("provider stop")
	c.about = "Stops a model server that Groundstop started. A server started some other way is left alone.\n" +
		"Without a name it stops the one Groundstop runs. It works without the daemon too, since a model\n" +
		"server outlives it."
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	// A model server keeps running when the daemon stops, so stopping one
	// must not need the daemon.
	if _, err := cl.Version(background()); errors.Is(err, client.ErrNotRunning) {
		return a.stopWithoutDaemon(c, synopsis)
	}
	name, code := a.startable(c, cl, synopsis, true)
	if code >= 0 {
		return code
	}
	before, err := cl.Provider(background(), name)
	if err != nil {
		return a.fail(c, err)
	}
	p, err := cl.StopProvider(background(), name)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(p)
		return ExitOK
	}
	switch {
	case before.PID != 0:
		fmt.Fprintf(a.Stdout, "Stopped the model server of %s.\n", name)
	case p.State == modelrunner.External:
		fmt.Fprintf(a.Stdout, "Groundstop did not start what answers at %s, so it was left running.\n", p.BaseURL)
	default:
		fmt.Fprintf(a.Stdout, "The model server of %s is not running.\n", name)
	}
	return ExitOK
}

// stopWithoutDaemon stops a model server straight from the state directory.
func (a *App) stopWithoutDaemon(c *command, synopsis string) int {
	layout, err := statedir.Resolve()
	if err != nil {
		return a.fail(c, err)
	}
	list, err := provider.All(layout.ConfigFile())
	if err != nil {
		return a.fail(c, err)
	}
	runner := &modelrunner.Runner{Dir: layout.Models()}
	var name string
	if len(c.args) == 1 {
		var code int
		if name, code = a.providerName(c, synopsis, c.args[0]); code >= 0 {
			return code
		}
	} else {
		var names, running []string
		for _, p := range list {
			if p.Startable() {
				names = append(names, p.Name)
				if runner.Running(p.Name) {
					running = append(running, p.Name)
				}
			}
		}
		switch {
		case len(running) == 1:
			name = running[0]
		case len(names) == 1:
			name = names[0]
		default:
			return a.usageError(c, synopsis, "name the provider whose model server to stop")
		}
	}
	stopped, err := runner.Stop(name)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		p, _ := provider.Find(list, name)
		a.printJSON(api.Provider{Provider: p, State: modelrunner.Stopped})
	} else if stopped {
		fmt.Fprintf(a.Stdout, "Stopped the model server of %s.\n", name)
	} else {
		fmt.Fprintf(a.Stdout, "Groundstop runs no model server for %s.\n", name)
	}
	return ExitOK
}

// ---- provider log ----

func (a *App) cmdProviderLog(args []string) int {
	const synopsis = "provider log [name] [--lines <n>] [--follow] [--json]"
	c := a.newCommand("provider log")
	c.about = "Prints the output of a model server Groundstop started: the end of it, or with --follow\n" +
		"everything it prints from then on, until Ctrl-C. Without a name it is the one that runs.\n" +
		"The output stays after the server stops, until it is started again."
	lines := c.fs.Int("lines", 40, "how many lines of the end to print")
	follow := c.fs.Bool("follow", false, "keep printing what the server prints")
	if code := a.parse(c, synopsis, args, 0, 1); code >= 0 {
		return code
	}
	if *lines < 0 {
		return a.usageError(c, synopsis, "--lines must be 0 or more")
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	name, code := a.startable(c, cl, synopsis, true)
	if code >= 0 {
		return code
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// The end: enough bytes for the lines asked for, most of the time.
	chunk, err := cl.ProviderLog(ctx, name, -1, int64(*lines+1)*400+1)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json && !*follow {
		a.printJSON(chunk)
		return ExitOK
	}
	text := chunk.Text
	if all := strings.SplitAfter(text, "\n"); len(all) > *lines+1 {
		text = strings.Join(all[len(all)-*lines-1:], "")
	}
	if *lines == 0 {
		text = ""
	}
	fmt.Fprint(a.Stdout, text)
	if !*follow {
		if !chunk.Running {
			fmt.Fprintf(a.Stderr, "(%s is not running; this is the output of its last run, in %s)\n", name, chunk.Path)
		}
		return ExitOK
	}
	next := chunk.To
	for {
		select {
		case <-ctx.Done():
			return ExitOK
		case <-time.After(500 * time.Millisecond):
		}
		more, err := cl.ProviderLog(ctx, name, next, 256<<10)
		if ctx.Err() != nil {
			return ExitOK
		}
		if err != nil {
			return a.fail(c, err)
		}
		if more.From < next && more.From == 0 {
			fmt.Fprintf(a.Stderr, "(the model server of %s was started again)\n", name)
		}
		fmt.Fprint(a.Stdout, more.Text)
		next = more.To
	}
}

// providerName checks a provider name the user typed.
func (a *App) providerName(c *command, synopsis, name string) (string, int) {
	if !provider.ValidName(name) {
		return "", a.usageError(c, synopsis, fmt.Sprintf("%q is not a provider name; see: groundstop provider ls", name))
	}
	return name, -1
}

// startable returns the provider to start or stop: the one named, or the
// only one that has a command when none is named. To stop, of several, the
// one whose server Groundstop runs is meant; to start, the default of
// config.toml's [models] table.
func (a *App) startable(c *command, cl *client.Client, synopsis string, stopping bool) (string, int) {
	if len(c.args) == 1 {
		return a.providerName(c, synopsis, c.args[0])
	}
	list, err := cl.Providers(background())
	if err != nil {
		return "", a.fail(c, err)
	}
	var names, running []string
	var def string
	for _, p := range list {
		if p.Startable() {
			names = append(names, p.Name)
			if p.PID != 0 {
				running = append(running, p.Name)
			}
			if p.Default {
				def = p.Name
			}
		}
	}
	if stopping && len(running) == 1 {
		return running[0], -1
	}
	if !stopping && def != "" {
		return def, -1
	}
	switch len(names) {
	case 1:
		return names[0], -1
	case 0:
		return "", a.fail(c, &api.Error{Code: api.CodeNotFound, Message: "no provider has a command to start; add one with: groundstop provider add <name> --url <url> -- <program> <argument>..."})
	default:
		return "", a.usageError(c, synopsis, "name one of: "+strings.Join(names, ", "))
	}
}
