package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/hf"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/modelcheck"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/recipe"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// The "model" and "runtime" commands (docs/MODELS.md). A model is a
// recipe: its files on the Hub with their checksums, the runtime that
// serves it and with what. Groundstop serves each model as a provider, so
// "model start" and "provider start" are the same thing. What reads or
// writes files of this computer only (adding a recipe, installing a
// runtime) runs here; what must outlive this command (a download, a model
// server) the daemon runs.

const modelUsage = `Usage: groundstop model <command> [arguments] [--json]

A model is a recipe: which files, from where (with their checksums), which
runtime serves it and how. Built-in recipes are the models this project
tuned; your own are in the recipes folder of the state directory.

  ls                          list the models, whether each is downloaded and running
  show <id>                   a model's recipe, files and last check
  add <owner/repo>            make a recipe from a GGUF repository of Hugging Face
                              (--quant, --context, --lanes, --draft, --id; see --help)
  add <file.toml>             add a recipe file as it is, such as one from the model
                              catalog (--replace replaces yours of the same id)
  pull <id> [--from <dir>]    download its files and runtime, verified; --from links
                              files you already have instead (--cancel stops a download)
  check <id>                  start it and try it as an agent would: tools, thinking
                              budget, images, speed and memory; the result is kept
  start <id> [--switch]       start its server; --switch stops what is in the way
  stop [id]                   stop it
  log [id]                    print its server's output
  edit <id>                   open its recipe in $EDITOR (a built-in one is copied first)
  rm <id> [--files]           remove your recipe; --files also deletes its files
`

const runtimeUsage = `Usage: groundstop runtime <command> [arguments] [--json]

A runtime is a program that serves models: llama.cpp, Splash's M1/M2 fork,
"external" (a server you run yourself), or one you describe in a file.

  ls                          list the runtimes and their versions
  install <name>[@version]    download a version, checked by its checksum
          [--from <dir>]      or take it from a folder that holds it already
  update <name>               install the newest version this Groundstop knows
                              and use it; the one before stays installed
  use <name> <version>        use an installed version
  rm <name>@<version>         delete an installed version
  trust <name>                let a runtime of yours run, as its file and
                              program are now
`

func (a *App) store() (recipe.Store, error) {
	layout, err := statedir.Resolve()
	if err != nil {
		return recipe.Store{}, err
	}
	return recipe.Default(layout.ConfigFile()), nil
}

// ---- model ls ----

func (a *App) cmdModelLs(args []string) int {
	const synopsis = "model ls [--json]"
	c := a.newCommand("model ls")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	list, err := cl.Models(background())
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(list)
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tRUNTIME\tSTATE\tFILES\tMEMORY\tCHECKED\tABOUT")
	for _, m := range list.Models {
		checked := "-"
		if ms := m.Recipe.Measured; ms != nil {
			checked = "passed"
			if !ms.Passed {
				checked = "FAILED"
			}
			if d := ms.Speeds["decode_tok_s"]; d > 0 {
				checked += fmt.Sprintf(", %.0f tok/s", d)
			}
		}
		state := stateOf(m.Provider)
		if m.Problem != "" && m.Provider.Installed {
			state = "can't start"
		}
		src := ""
		if m.Recipe.Source != "builtin" {
			src = " (yours)"
		}
		if m.Provider.Default {
			src += " (default)"
		}
		fmt.Fprintf(tw, "%s%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Recipe.ID, src, m.Recipe.Runtime, state, modelFiles(m), size(m.Memory), checked, m.Recipe.Label)
	}
	tw.Flush()
	for id, why := range list.Invalid {
		fmt.Fprintf(a.Stderr, "WARNING: the recipe %s is not used: %s\n", id, why)
	}
	for name, why := range list.InvalidRuntimes {
		fmt.Fprintf(a.Stderr, "WARNING: the runtime %s is not used: %s\n", name, why)
	}
	for _, m := range list.Models {
		if m.Problem != "" && m.Provider.Installed {
			fmt.Fprintf(a.Stderr, "%s can't start: %s\n", m.Recipe.ID, m.Problem)
		}
	}
	return ExitOK
}

func modelFiles(m api.Model) string {
	p := m.Provider
	if p.Download == nil {
		return "-"
	}
	if p.Installed {
		return size(m.Bytes)
	}
	return filesOf(p)
}

// ---- model show ----

func (a *App) cmdModelShow(args []string) int {
	const synopsis = "model show <id> [--json]"
	c := a.newCommand("model show")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	m, err := cl.Model(background(), c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(m)
		return ExitOK
	}
	r := m.Recipe
	fmt.Fprintf(a.Stdout, "%s  %s\n", r.ID, r.Label)
	if r.Note != "" {
		fmt.Fprintf(a.Stdout, "  %s\n", r.Note)
	}
	src := "built in"
	if r.Source != "builtin" {
		src = r.Source
	}
	fmt.Fprintf(a.Stdout, "\nRecipe     %s\nModel      %s (the name agents ask for)\nRuntime    %s\nAddress    %s\nState      %s\n", src, r.Model, r.Runtime, m.Provider.BaseURL, stateOf(m.Provider))
	s := r.Serve
	fmt.Fprintf(a.Stdout, "Serving    %d lanes of %d tokens sharing %d, KV %s, draft %s", s.Lanes, s.Context, s.Pool, s.KV, s.Draft)
	if s.Ngram {
		fmt.Fprint(a.Stdout, " + n-gram")
	}
	if s.Images {
		fmt.Fprint(a.Stdout, ", reads images")
	}
	fmt.Fprintf(a.Stdout, "\nMemory     about %s\n", size(m.Memory))
	if m.Problem != "" {
		fmt.Fprintf(a.Stdout, "Problem    %s\n", m.Problem)
	}
	fmt.Fprintf(a.Stdout, "\nFiles (%s, %s):\n", size(m.Bytes), map[bool]string{true: "verified", false: "not all verified"}[m.Verified])
	for _, f := range r.Files {
		rev := f.Revision
		if len(rev) > 10 {
			rev = rev[:10]
		}
		fmt.Fprintf(a.Stdout, "  %-7s %s/%s @%s  %s\n", f.Role, f.Repo, f.Path, rev, size(f.Size))
	}
	if ms := r.Measured; ms != nil {
		fmt.Fprintf(a.Stdout, "\nLast check %s on %s:\n", ms.When, ms.Runtime)
		for _, ch := range ms.Checks {
			mark := "pass"
			if !ch.Passed {
				mark = "FAIL"
			}
			fmt.Fprintf(a.Stdout, "  %s  %-22s %s\n", mark, ch.Name, ch.Detail)
		}
		if ms.FootprintBytes > 0 {
			fmt.Fprintf(a.Stdout, "        %-22s %s\n", "memory footprint", size(ms.FootprintBytes))
		}
	}
	return ExitOK
}

// ---- model add ----

func (a *App) cmdModelAdd(args []string) int {
	const synopsis = "model add <owner/repo> [--quant Q] [--id ID] [--context N] [--lanes N] [--kv TYPE] [--draft owner/repo] [--runtime NAME] [--revision SHA] [--no-images] [--pull] [--yes] [--json]\n       groundstop model add <file.toml> [--replace] [--pull] [--yes] [--json]"
	c := a.newCommand("model add")
	c.about = "Makes a recipe for a GGUF repository of Hugging Face, without downloading the model: it lists\n" +
		"the files with their checksums, reads the model's header to size its KV cache, picks the largest\n" +
		"quant that fits this computer's memory with that cache, and works out from the chat template how\n" +
		"an agent turns thinking on and off. The recipe is written to the recipes folder, where you can\n" +
		"edit it; then: groundstop model pull <id>, and groundstop model check <id>."
	quant := c.fs.String("quant", "", "the quantization, such as Q4_K_M or UD-Q4_K_XL (default: the largest that fits)")
	id := c.fs.String("id", "", "the model's id in Groundstop (default: from the repository and quant)")
	ctxTokens := c.fs.Int("context", 0, "tokens of context per lane (default: 65536, or less if the model was trained for less)")
	lanes := c.fs.Int("lanes", 0, "conversations served at once, sharing one KV pool of twice the context (default 4)")
	kv := c.fs.String("kv", "", "the KV cache type (default: the runtime's, f16 for llama.cpp)")
	draft := c.fs.String("draft", "", "a GGUF draft model's repository, for speculative decoding")
	runtimeName := c.fs.String("runtime", "", "the runtime (default llama.cpp)")
	revision := c.fs.String("revision", "", "the commit to pin (default: the newest)")
	noImages := c.fs.Bool("no-images", false, "leave out the vision tower even when the repository has one")
	pull := c.fs.Bool("pull", false, "download it at once")
	yes := c.fs.Bool("yes", false, "write the recipe without asking")
	replace := c.fs.Bool("replace", false, "with a recipe file: replace your recipe of the same id")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	if strings.HasSuffix(c.args[0], ".toml") {
		if *quant != "" || *id != "" || *ctxTokens != 0 || *lanes != 0 || *kv != "" || *draft != "" || *runtimeName != "" || *revision != "" || *noImages {
			return a.usageError(c, synopsis, "a recipe file is added as it is: edit the file, or add it and then: groundstop model edit <id>")
		}
		return a.addRecipeFile(c, store, c.args[0], *replace, *yes, *pull)
	}
	if *replace {
		return a.usageError(c, synopsis, "--replace is for a recipe file")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !*c.json {
		fmt.Fprintf(a.Stderr, "Reading %s on Hugging Face…\n", c.args[0])
	}
	res, err := store.Add(ctx, hf.FromEnv(), recipe.AddOptions{
		Repo: c.args[0], Revision: *revision, Quant: *quant, ID: *id, Runtime: *runtimeName,
		Context: *ctxTokens, Lanes: *lanes, KV: *kv, Draft: *draft, NoImages: *noImages,
		MemoryBytes: hostinfo.Read().MemoryBytes,
	})
	if err != nil {
		return a.fail(c, err)
	}
	r := res.Recipe
	if *c.json && !*yes {
		a.printJSON(res)
		return ExitOK
	}
	if !*c.json {
		fmt.Fprintf(a.Stdout, "Quants of %s:\n", c.args[0])
		for _, q := range res.Quants {
			mark := " "
			if q.Files[0].Path == r.Role("model")[0].Path {
				mark = "*"
			}
			fmt.Fprintf(a.Stdout, "  %s %-14s %s\n", mark, q.Name, size(q.Bytes))
		}
		fmt.Fprintf(a.Stdout, "\nThe recipe %s: %s\n", r.ID, r.Label)
		fmt.Fprintf(a.Stdout, "  architecture %s, KV %s per token at f16", r.Shape.Arch, size(r.Shape.KVBytesPerTokenF16))
		if r.Shape.Loops > 1 {
			fmt.Fprintf(a.Stdout, " (layers run %dx)", r.Shape.Loops)
		}
		fmt.Fprintf(a.Stdout, "\n  %d lanes of %d tokens sharing %d, KV %s; files %s; memory about %s\n", r.Serve.Lanes, r.Serve.Context, r.Serve.Pool, r.Serve.KV, size(r.Bytes()), size(r.MemoryBytes()))
		thinking := "no thinking switch found in its template"
		if pi, ok := r.Agent["pi"].(map[string]any); ok && pi["reasoning"] == true {
			thinking = "thinking on and off through its chat template"
		}
		fmt.Fprintf(a.Stdout, "  %s; images %t\n", thinking, r.Serve.Images)
		for _, n := range res.Notes {
			fmt.Fprintf(a.Stdout, "  note: %s\n", n)
		}
	}
	if !*yes {
		if !a.Interactive {
			fmt.Fprintln(a.Stdout, "\nNothing written. Add --yes to write the recipe.")
			return ExitWaiting
		}
		if !a.confirm("\nWrite this recipe?") {
			fmt.Fprintln(a.Stdout, "Nothing written.")
			return ExitWaiting
		}
	}
	path, err := store.Write(r, false)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(map[string]any{"id": r.ID, "path": path, "recipe": r})
	} else {
		fmt.Fprintf(a.Stdout, "Wrote %s\n", path)
	}
	if *pull {
		return a.cmdModelPull([]string{r.ID})
	}
	if !*c.json {
		fmt.Fprintf(a.Stdout, "Next: groundstop model pull %s  (%s), then: groundstop model check %s\n", r.ID, size(r.Bytes()), r.ID)
	}
	return ExitOK
}

// addRecipeFile adds a recipe file as it is: read, checked against its
// runtime, and copied into the recipes folder with its comments.
func (a *App) addRecipeFile(c *command, store recipe.Store, path string, replace, yes, pull bool) int {
	text, err := os.ReadFile(path)
	if err != nil {
		return a.fail(c, err)
	}
	r, err := recipe.Parse(text)
	if err != nil {
		return a.fail(c, fmt.Errorf("%s: %w", path, err))
	}
	if !*c.json {
		fmt.Fprintf(a.Stdout, "The recipe %s: %s\n", r.ID, r.Label)
		fmt.Fprintf(a.Stdout, "  runtime %s; %d files, %s; memory about %s\n", r.Runtime, len(r.Files), size(r.Bytes()), size(r.MemoryBytes()))
	}
	if !yes {
		if !a.Interactive {
			fmt.Fprintln(a.Stdout, "\nNothing written. Add --yes to write the recipe.")
			return ExitWaiting
		}
		if !a.confirm("\nAdd this recipe?") {
			fmt.Fprintln(a.Stdout, "Nothing written.")
			return ExitWaiting
		}
	}
	r, dest, err := store.WriteText(text, replace)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(map[string]any{"id": r.ID, "path": dest, "recipe": r})
	} else {
		fmt.Fprintf(a.Stdout, "Wrote %s\n", dest)
	}
	if pull {
		return a.cmdModelPull([]string{r.ID})
	}
	if !*c.json {
		fmt.Fprintf(a.Stdout, "Next: groundstop model pull %s  (%s), then: groundstop model check %s\n", r.ID, size(r.Bytes()), r.ID)
	}
	return ExitOK
}

// ---- model pull ----

// hubToken is the token for Hugging Face of this command's environment:
// HF_TOKEN, or what the file HF_TOKEN_FILE names holds. It goes to the
// daemon with a request to download, which is started by the system and
// does not have this environment.
func hubToken() string { return hf.FromEnv().Token }

func (a *App) cmdModelPull(args []string) int {
	const synopsis = "model pull <id> [--from <dir>]... [--cancel] [--no-wait] [--json]"
	c := a.newCommand("model pull")
	c.about = "Downloads a model's files from Hugging Face, each checked against its checksum, and installs its\n" +
		"runtime when it is missing. The download runs on its own: Ctrl-C stops following it, not the\n" +
		"download, and running this again resumes or follows it. --cancel stops it and keeps what came.\n\n" +
		"--from takes files you already have, found by name and size under the folders given and checked\n" +
		"by checksum, and links them into place (no copy, no space) instead of downloading them."
	var from stringList
	c.fs.Var(&from, "from", "a folder to take files from (repeatable)")
	cancelIt := c.fs.Bool("cancel", false, "stop the download; what came is kept")
	noWait := c.fs.Bool("no-wait", false, "return at once instead of following the download")
	here := c.fs.Bool("here", false, "download in this process (what the daemon runs)")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	id := c.args[0]
	if *here || len(from) > 0 {
		store, err := a.store()
		if err != nil {
			return a.fail(c, err)
		}
		r, err := store.Find(id)
		if err != nil {
			return a.fail(c, err)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		var dirs []string
		for _, d := range from {
			abs, err := filepath.Abs(d)
			if err != nil {
				return a.fail(c, err)
			}
			dirs = append(dirs, abs)
		}
		err = store.Pull(ctx, r, recipe.PullOptions{From: dirs, Runtime: true, NoDownload: len(from) > 0 && !*here, Log: a.Stdout})
		if err != nil {
			if len(from) > 0 && !*here {
				return a.fail(c, fmt.Errorf("%w\nWhat was found is linked; download the rest with: groundstop model pull %s", err, id))
			}
			return a.fail(c, err)
		}
		return ExitOK
	}
	// The daemon runs the download; it is the provider's download.
	if *cancelIt {
		return a.cmdProviderDownload([]string{id, "--cancel"})
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	m, err := cl.Model(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if m.Provider.Installed && m.Verified {
		fmt.Fprintf(a.Stdout, "The files of %s are all there. Start it with: groundstop model start %s\n", id, id)
		return ExitOK
	}
	if !*c.json {
		remaining := m.Bytes - downloaded(m.Provider)
		fmt.Fprintf(a.Stderr, "Downloading %s: %s of files", id, size(remaining))
		if m.Problem != "" && strings.Contains(m.Problem, "runtime") {
			fmt.Fprint(a.Stderr, ", and its runtime")
		}
		fmt.Fprintln(a.Stderr, ".")
	}
	if _, err := cl.PullModel(background(), id, hubToken()); err != nil {
		return a.fail(c, err)
	}
	rest := []string{id}
	if *noWait {
		rest = append(rest, "--no-wait")
	}
	if *c.json {
		rest = append(rest, "--json")
	}
	return a.cmdProviderDownload(rest)
}

// ---- model check ----

func (a *App) cmdModelCheck(args []string) int {
	const synopsis = "model check <id> [--switch] [--keep] [--json]"
	c := a.newCommand("model check")
	c.about = "Starts a model when it is not running and tries it the way an agent uses it: an answer with\n" +
		"thinking off, a tool call and a second one after its result, a thinking budget, an image inside a\n" +
		"tool result (when it reads images), then decode and prefill speed and its memory footprint. The\n" +
		"result is kept beside its recipe and shown by: groundstop model show <id>. A model the check\n" +
		"started is stopped afterwards unless --keep. Each check runs once: it is not a benchmark."
	switchOver := c.fs.Bool("switch", false, "stop what is in its way (another model at its address, or using the memory it needs)")
	keep := c.fs.Bool("keep", false, "leave it running afterwards")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	id := c.args[0]
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m, err := cl.Model(ctx, id)
	if err != nil {
		return a.fail(c, err)
	}
	if !m.Provider.Installed {
		return a.fail(c, fmt.Errorf("the files of %s are not all there; download them with: groundstop model pull %s", id, id))
	}
	p := m.Provider
	started := false
	readySeconds := 0.0
	if p.State != modelrunner.Ready && p.State != modelrunner.External {
		begin := time.Now()
		if p, err = cl.StartProvider(ctx, id, *switchOver); err != nil {
			return a.fail(c, err)
		}
		started = true
		if !*c.json {
			fmt.Fprintf(a.Stderr, "Started %s; waiting for the model to load…\n", id)
		}
		for p.State == modelrunner.Starting {
			select {
			case <-ctx.Done():
				return a.fail(c, errors.New("stopped waiting; the model is still starting"))
			case <-time.After(500 * time.Millisecond):
			}
			if p, err = cl.Provider(ctx, id); err != nil {
				return a.fail(c, err)
			}
		}
		if p.State != modelrunner.Ready {
			msg := "the model server started and then stopped"
			if p.LogTail != "" {
				msg += ". Its output ends with:\n" + p.LogTail
			}
			return a.fail(c, errors.New(msg))
		}
		readySeconds = time.Since(begin).Seconds()
		if !*c.json {
			fmt.Fprintf(a.Stderr, "Ready in %.0f s.\n", readySeconds)
		}
	}
	if started && !*keep {
		defer func() {
			if _, err := cl.StopProvider(context.Background(), id); err == nil && !*c.json {
				fmt.Fprintf(a.Stderr, "Stopped %s.\n", id)
			}
		}()
	}
	entry, ok := modelcatalog.Lookup(m.Recipe.Model)
	if !ok {
		entry = modelcatalog.Default()
	}
	srv := modelrunner.Describe(ctx, p.BaseURL, m.Recipe.Model)
	log := a.Stdout
	if *c.json {
		log = a.Stderr
	}
	result := modelcheck.Run(ctx, modelcheck.Options{
		BaseURL: p.BaseURL, Model: m.Recipe.Model, Entry: entry, BudgetField: srv.BudgetField,
		Images: m.Recipe.Serve.Images, PIDs: groupPIDs(p.PID), Log: log,
	})
	result.ReadySeconds = readySeconds
	result.Runtime = m.Recipe.Runtime
	if list, err := cl.Models(ctx); err == nil {
		for _, rt := range list.Runtimes {
			if rt.Name == m.Recipe.Runtime && rt.InUse != "" {
				result.Runtime += " " + rt.InUse
			}
		}
	}
	if store, err := a.store(); err == nil {
		if err := store.SaveMeasured(id, result); err != nil {
			fmt.Fprintf(a.Stderr, "WARNING: the result was not saved: %v\n", err)
		}
	}
	if *c.json {
		a.printJSON(result)
	} else if result.Passed {
		fmt.Fprintf(a.Stdout, "\n%s passed every check.\n", id)
	} else {
		fmt.Fprintf(a.Stdout, "\n%s failed a check; agents may stumble where it did. Its output: groundstop model log %s\n", id, id)
	}
	if !result.Passed {
		return ExitFailure
	}
	return ExitOK
}

// groupPIDs lists the processes of a model server: it runs in a process
// group of its own, led by the process Groundstop started.
func groupPIDs(pid int) []int {
	if pid <= 0 {
		return nil
	}
	out, err := exec.Command("/usr/bin/pgrep", "-g", strconv.Itoa(pid)).Output()
	if err != nil {
		return []int{pid}
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil {
			pids = append(pids, n)
		}
	}
	if len(pids) == 0 {
		return []int{pid}
	}
	return pids
}

// ---- model edit ----

func (a *App) cmdModelEdit(args []string) int {
	const synopsis = "model edit <id> [--path]"
	c := a.newCommand("model edit")
	c.about = "Opens a model's recipe in $EDITOR. A built-in recipe is first copied to your recipes folder;\n" +
		"your copy then replaces the built-in one. --path only prints where the file is."
	onlyPath := c.fs.Bool("path", false, "print the recipe's path instead of opening it")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	r, err := store.Find(c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	path := r.Source
	if r.Source == "builtin" {
		if path, err = store.Write(r, false); err != nil {
			return a.fail(c, err)
		}
		fmt.Fprintf(a.Stderr, "Copied the built-in recipe to %s\n", path)
	}
	if *onlyPath || os.Getenv("EDITOR") == "" || !a.Interactive {
		fmt.Fprintln(a.Stdout, path)
		return ExitOK
	}
	cmd := exec.Command("/bin/sh", "-c", `$EDITOR "$1"`, "editor", path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return a.fail(c, err)
	}
	if _, err := store.Find(c.args[0]); err != nil {
		fmt.Fprintf(a.Stderr, "WARNING: the recipe is not valid now, so it is not used: %v\n", err)
		return ExitFailure
	}
	return ExitOK
}

// ---- model rm ----

func (a *App) cmdModelRm(args []string) int {
	const synopsis = "model rm <id> [--files] [--yes] [--json]"
	c := a.newCommand("model rm")
	c.about = "Removes your recipe of a model. --files also deletes its files, except those another model uses;\n" +
		"for a built-in model, --files is the only thing to remove."
	files := c.fs.Bool("files", false, "also delete the model's files")
	yes := c.fs.Bool("yes", false, "do not ask")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	m, err := cl.Model(background(), c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	if m.Recipe.Source == "builtin" && !*files {
		return a.fail(c, fmt.Errorf("%s is built in; there is no recipe of yours to remove. To free its %s of files: groundstop model rm %s --files", m.Recipe.ID, size(m.Bytes), m.Recipe.ID))
	}
	if !*yes {
		what := "the recipe " + m.Recipe.Source
		if *files {
			what = fmt.Sprintf("%s and up to %s of files", what, size(m.Bytes))
			if m.Recipe.Source == "builtin" {
				what = fmt.Sprintf("up to %s of files", size(m.Bytes))
			}
		}
		if !a.Interactive || *c.json {
			return a.fail(c, &api.Error{Code: "confirm", Message: "this deletes " + what + "; add --yes"})
		}
		if !a.confirm("Delete " + what + "?") {
			return ExitWaiting
		}
	}
	out, err := cl.RemoveModel(background(), c.args[0], *files)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(out)
		return ExitOK
	}
	if freed, ok := out["freed_bytes"].(float64); ok {
		fmt.Fprintf(a.Stdout, "Deleted the files of %s; %s freed.\n", c.args[0], size(int64(freed)))
	}
	if out["removed"] == true {
		fmt.Fprintf(a.Stdout, "Removed the recipe %s.\n", c.args[0])
	}
	return ExitOK
}

// ---- runtime ----

func (a *App) cmdRuntimeLs(args []string) int {
	const synopsis = "runtime ls [--json]"
	c := a.newCommand("runtime ls")
	if code := a.parse(c, synopsis, args, 0, 0); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	rts := store.Runtimes()
	all, unusable, err := rts.Load()
	if err != nil {
		return a.fail(c, err)
	}
	type row struct {
		Name, Kind, InUse, About string
		Installed, Known         []string
		Trusted                  bool
	}
	var rows []row
	for _, rt := range all {
		r := row{Name: rt.Name, About: rt.About, Kind: "built in", Trusted: rts.Trusted(rt)}
		switch {
		case rt.External:
			r.Kind = "external"
		case rt.IsUser():
			r.Kind = "yours: " + rt.File
		default:
			r.Installed = rts.InstalledVersions(rt)
			r.InUse = rts.Pinned(rt)
			for _, v := range rt.Versions {
				r.Known = append(r.Known, v.Version)
			}
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if *c.json {
		a.printJSON(rows)
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tIN USE\tINSTALLED\tKNOWN\tKIND")
	for _, r := range rows {
		inUse := r.InUse
		if inUse == "" {
			inUse = "-"
		}
		installed := strings.Join(r.Installed, " ")
		if installed == "" {
			installed = "-"
		}
		kind := r.Kind
		if strings.HasPrefix(kind, "yours") && !r.Trusted {
			kind += " (not trusted)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, inUse, installed, strings.Join(r.Known, " "), kind)
	}
	tw.Flush()
	for name, why := range unusable {
		fmt.Fprintf(a.Stderr, "WARNING: the runtime %s is not used: %s\n", name, why)
	}
	for _, r := range rows {
		if len(r.Known) > 0 && len(r.Installed) > 0 && r.Installed[0] != r.Known[0] {
			fmt.Fprintf(a.Stdout, "\n%s %s is newer than what is installed: groundstop runtime update %s\n", r.Name, r.Known[0], r.Name)
		}
	}
	return ExitOK
}

func (a *App) runtimeArg(c *command, store recipe.Store, arg string) (*recipe.Runtime, string, error) {
	name, version, _ := strings.Cut(arg, "@")
	rt, err := store.Runtimes().Find(name)
	if err != nil {
		return nil, "", err
	}
	return rt, version, nil
}

func (a *App) cmdRuntimeInstall(args []string) int {
	const synopsis = "runtime install <name>[@version] [--from <dir>] [--json]"
	c := a.newCommand("runtime install")
	c.about = "Installs a version of a runtime: downloads its release, checks the release's checksum and its\n" +
		"program's, and unpacks it in the data directory. Nothing from the release runs while installing.\n" +
		"--from takes a folder that holds the release already, recognised by its program's checksum."
	from := c.fs.String("from", "", "a folder that holds the release already")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	rt, version, err := a.runtimeArg(c, store, c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	if rt.External || rt.IsUser() {
		return a.fail(c, fmt.Errorf("%s is not installed by Groundstop", rt.Name))
	}
	rts := store.Runtimes()
	if *from != "" {
		v, err := rts.InstallFrom(rt, *from, a.Stdout)
		if err != nil {
			return a.fail(c, err)
		}
		fmt.Fprintf(a.Stdout, "%s %s is installed.\n", rt.Name, v)
		return ExitOK
	}
	if version == "" {
		version = rt.Versions[0].Version
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rts.Install(ctx, rt, version, a.Stdout); err != nil {
		return a.fail(c, err)
	}
	return ExitOK
}

func (a *App) cmdRuntimeUpdate(args []string) int {
	const synopsis = "runtime update <name> [--json]"
	c := a.newCommand("runtime update")
	c.about = "Installs the newest version of a runtime this Groundstop knows and makes models use it. The\n" +
		"version before stays installed: go back with: groundstop runtime use <name> <version>.\n" +
		"Models that run keep their version until they are started again; check one with: groundstop model check."
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	rt, _, err := a.runtimeArg(c, store, c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	if len(rt.Versions) == 0 {
		return a.fail(c, fmt.Errorf("%s has no versions Groundstop installs", rt.Name))
	}
	rts := store.Runtimes()
	before := rts.Pinned(rt)
	newest := rt.Versions[0]
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rts.Install(ctx, rt, newest.Version, a.Stdout); err != nil {
		return a.fail(c, err)
	}
	if err := rts.Pin(rt, newest.Version); err != nil {
		return a.fail(c, err)
	}
	if before == newest.Version {
		fmt.Fprintf(a.Stdout, "%s is at %s, the newest this Groundstop knows.\n", rt.Name, newest.Version)
		return ExitOK
	}
	fmt.Fprintf(a.Stdout, "Models now use %s %s (was %s). %s\nGo back with: groundstop runtime use %s %s\n", rt.Name, newest.Version, orDash(before), newest.Note, rt.Name, orDash(before))
	return ExitOK
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (a *App) cmdRuntimeUse(args []string) int {
	const synopsis = "runtime use <name> <version>"
	c := a.newCommand("runtime use")
	if code := a.parse(c, synopsis, args, 2, 2); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	rt, _, err := a.runtimeArg(c, store, c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	rts := store.Runtimes()
	if !rts.Installed(rt, c.args[1]) {
		return a.fail(c, fmt.Errorf("%s %s is not installed; install it with: groundstop runtime install %s@%s", rt.Name, c.args[1], rt.Name, c.args[1]))
	}
	if err := rts.Pin(rt, c.args[1]); err != nil {
		return a.fail(c, err)
	}
	fmt.Fprintf(a.Stdout, "Models now use %s %s; a model that runs keeps its version until it is started again.\n", rt.Name, c.args[1])
	return ExitOK
}

func (a *App) cmdRuntimeRm(args []string) int {
	const synopsis = "runtime rm <name>@<version>"
	c := a.newCommand("runtime rm")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	rt, version, err := a.runtimeArg(c, store, c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	if version == "" {
		return a.usageError(c, synopsis, "name the version: "+rt.Name+"@<version>")
	}
	rts := store.Runtimes()
	if rts.Pinned(rt) == version && len(rts.InstalledVersions(rt)) == 1 {
		fmt.Fprintf(a.Stderr, "WARNING: models of %s cannot start until another version is installed.\n", rt.Name)
	}
	if err := rts.Remove(rt, version); err != nil {
		return a.fail(c, err)
	}
	fmt.Fprintf(a.Stdout, "Removed %s %s.\n", rt.Name, version)
	return ExitOK
}

func (a *App) cmdRuntimeTrust(args []string) int {
	const synopsis = "runtime trust <name> [--yes]"
	c := a.newCommand("runtime trust")
	c.about = "A runtime of yours is a program and the arguments it gets: it runs only once you trust it, as\n" +
		"its file and its program are now. A change to either asks again."
	yes := c.fs.Bool("yes", false, "do not ask")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	store, err := a.store()
	if err != nil {
		return a.fail(c, err)
	}
	rt, _, err := a.runtimeArg(c, store, c.args[0])
	if err != nil {
		return a.fail(c, err)
	}
	if !rt.IsUser() {
		fmt.Fprintf(a.Stdout, "%s is built in; it needs no trust.\n", rt.Name)
		return ExitOK
	}
	if !*yes {
		if rt.Like != "" {
			fmt.Fprintf(a.Stdout, "%s runs %s with the arguments Groundstop gives %s.\n", rt.Name, rt.Program, rt.Like)
		} else {
			fmt.Fprintf(a.Stdout, "%s runs %s with:\n  %s\n", rt.Name, rt.Program, strings.Join(rt.Args, " "))
		}
		if !a.Interactive || !a.confirm("Let it run?") {
			return ExitWaiting
		}
	}
	if err := store.Runtimes().TrustRuntime(rt); err != nil {
		return a.fail(c, err)
	}
	fmt.Fprintf(a.Stdout, "%s is trusted as it is now.\n", rt.Name)
	return ExitOK
}
