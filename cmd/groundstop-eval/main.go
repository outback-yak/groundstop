// Command groundstop-eval is a developer tool that measures agents in
// Groundstop sandboxes. It drives a running daemon through its API, the one
// the command line uses, chosen by the same state directory rules
// (GROUNDSTOP_STATE_DIR, else the default).
//
//	groundstop-eval list
//	groundstop-eval selftest [--only id,…]
//	groundstop-eval run [--configs kit,…] [--runs n] [--only id,…] [--parallel n]
//	                    [--timeout 15m] [--provider name] [--out dir] [--keep]
//	groundstop-eval summary <dir>
//	groundstop-eval toolcalls --server http://127.0.0.1:8080 [--runs n] [--only case,…]
//	                    [--cache-tests | --cache-parts repeat,…] [--request file]
//	                    [--save-request file] [--provider name] [--out file]
//
// See package eval for the suite and the checks.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/eval"
)

const usage = `groundstop-eval measures agents in Groundstop sandboxes, through a running daemon.

Commands:
  list        the tasks and the configurations
  selftest    prove on this computer, without a sandbox or a model, that every
              check fails the untouched folder and passes the reference solution
  run         give the tasks to agents in sealed sandboxes and grade the results
  summary     print the table of an earlier run again: summary <dir>
  toolcalls   check how a model server returns pi's tool calls

Run "groundstop-eval <command> -h" for a command's flags.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	commands := map[string]func(context.Context, []string, io.Writer) error{
		"list":      list,
		"selftest":  selftest,
		"run":       runSuite,
		"summary":   summary,
		"toolcalls": toolcalls,
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "groundstop-eval: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	err := cmd(ctx, args[1:], stdout)
	var failed failures
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &failed):
		fmt.Fprintln(stderr, err)
		return 1
	default:
		fmt.Fprintf(stderr, "groundstop-eval %s: %v\n", args[0], err)
		return 2
	}
}

// failures means the command did its work and found failures.
type failures string

func (f failures) Error() string { return string(f) }

func newFlags(name string, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("groundstop-eval "+name, flag.ContinueOnError)
	fs.SetOutput(out)
	return fs
}

// split reads a comma-separated list.
func split(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func noArgs(fs *flag.FlagSet) error {
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return nil
}

func list(_ context.Context, args []string, stdout io.Writer) error {
	fs := newFlags("list", stdout)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := noArgs(fs); err != nil {
		return err
	}
	tasks, err := eval.Tasks()
	if err != nil {
		return err
	}
	for _, t := range tasks {
		fmt.Fprintf(stdout, "%-22s %s\n", t.ID, t.Title)
	}
	fmt.Fprintln(stdout, "\nconfigs:")
	for _, c := range eval.Configs {
		kit := c.Kit
		if kit == "" {
			kit = "defaults"
		}
		fmt.Fprintf(stdout, "  %-16s thinking %s, kit %s\n", c.Name, c.Thinking, kit)
	}
	return nil
}

// checker returns how checks run here: confined on macOS, and elsewhere
// only when the user said so.
func checker(unconfined bool) (eval.Checker, error) {
	if !unconfined && !eval.Confinable() {
		return eval.Checker{}, errors.New("checks run the agent's code on this computer, and only macOS's sandbox-exec confines them here; pass --unconfined-checks to run them anyway")
	}
	return eval.Checker{Unconfined: unconfined}, nil
}

func selftest(ctx context.Context, args []string, stdout io.Writer) error {
	fs := newFlags("selftest", stdout)
	only := fs.String("only", "", "comma-separated task ids")
	unconfined := fs.Bool("unconfined-checks", false, "run checks without sandbox-exec")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := noArgs(fs); err != nil {
		return err
	}
	tasks, err := selectTasks(*only)
	if err != nil {
		return err
	}
	c, err := checker(*unconfined)
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp("", "groundstop-selftest-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	bad := 0
	for _, r := range eval.SelfTest(ctx, tasks, c, scratch) {
		switch {
		case r.Skipped != "":
			fmt.Fprintf(stdout, "skip %-22s %s\n", r.Task, r.Skipped)
			continue
		case r.Good():
			fmt.Fprintf(stdout, "ok   %-22s untouched: %s\n", r.Task, clip(r.Untouched.Reason, 70))
			continue
		}
		bad++
		fmt.Fprintf(stdout, "BAD  %-22s untouched: %s\n", r.Task, clip(r.Untouched.Reason, 70))
		if !r.Solved.Pass {
			fmt.Fprintf(stdout, "       solution: %s\n", r.Solved.Reason)
		}
		if r.Untouched.Pass {
			fmt.Fprintln(stdout, "       the untouched folder passes, so the check proves nothing")
		}
	}
	if bad > 0 {
		return failures(fmt.Sprintf("%d task(s) need fixing", bad))
	}
	fmt.Fprintf(stdout, "\nevery check tried fails the untouched folder and passes the reference solution\n")
	return nil
}

func selectTasks(only string) ([]eval.Task, error) {
	tasks, err := eval.Tasks()
	if err != nil {
		return nil, err
	}
	return eval.Select(tasks, split(only))
}

func runSuite(ctx context.Context, args []string, stdout io.Writer) error {
	fs := newFlags("run", stdout)
	configs := fs.String("configs", "kit", "comma-separated configurations: "+strings.Join(eval.ConfigNames(), ", "))
	runs := fs.Int("runs", 1, "runs of each task under each configuration")
	only := fs.String("only", "", "comma-separated task ids")
	parallel := fs.Int("parallel", 1, "sandboxes at once; keep 1 for wall-clock numbers, as they share one model server")
	timeout := fs.Duration("timeout", 15*time.Minute, "time an agent gets before its turn is aborted")
	providerName := fs.String("provider", "", "the model provider the sandboxes use (default: the one local provider)")
	out := fs.String("out", "", "output folder (default: eval-results/<time> here)")
	keep := fs.Bool("keep", false, "keep the sandboxes, stopped, instead of removing them")
	unconfined := fs.Bool("unconfined-checks", false, "run checks without sandbox-exec")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := noArgs(fs); err != nil {
		return err
	}
	if *runs < 1 {
		return errors.New("--runs must be at least 1")
	}
	tasks, err := selectTasks(*only)
	if err != nil {
		return err
	}
	chosen, err := eval.FindConfigs(split(*configs))
	if err != nil {
		return err
	}
	if len(chosen) == 0 {
		return errors.New("no configuration chosen")
	}
	c, err := checker(*unconfined)
	if err != nil {
		return err
	}
	cl, version, err := eval.Dial(ctx)
	if err != nil {
		return err
	}
	p, err := eval.ModelProvider(ctx, cl, *providerName)
	if err != nil {
		return err
	}
	dir := *out
	if dir == "" {
		dir = filepath.Join("eval-results", time.Now().Format("2006-01-02T15-04-05"))
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return err
	}
	if err := eval.WriteMeta(dir, eval.Meta{
		Started: time.Now().UTC().Format(time.RFC3339), Daemon: version, Provider: p.Name, Model: p.Model,
		Configs: chosen, Runs: *runs, Tasks: eval.IDs(tasks), Parallel: *parallel, Timeout: timeout.String(),
	}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%d runs (%d tasks x %d configs x %d) on %s (%s), results in %s\n",
		len(tasks)*len(chosen)**runs, len(tasks), len(chosen), *runs, p.Model, p.Name, dir)
	records, err := eval.Run(ctx, tasks, eval.Options{
		Client: cl, Provider: p.Name, Configs: chosen, Runs: *runs, Parallel: *parallel,
		Timeout: *timeout, Out: dir, Keep: *keep, Checker: c, Log: stdout,
	})
	fmt.Fprintln(stdout)
	fmt.Fprint(stdout, eval.Summarize(records))
	return err
}

func summary(_ context.Context, args []string, stdout io.Writer) error {
	fs := newFlags("summary", stdout)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("name the output folder of a run: summary <dir>")
	}
	records, err := eval.ReadResults(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, eval.Summarize(records))
	return nil
}

func toolcalls(ctx context.Context, args []string, stdout io.Writer) error {
	fs := newFlags("toolcalls", stdout)
	server := fs.String("server", "", "the model server's address, such as http://127.0.0.1:8080")
	runs := fs.Int("runs", 2, "replies per case")
	only := fs.String("only", "", "comma-separated case names")
	cacheAll := fs.Bool("cache-tests", false, "also run every cache test; they evict the server's slots, so not on a server agents are using")
	cacheParts := fs.String("cache-parts", "", "run these cache tests: "+strings.Join(eval.CacheTestParts, ", "))
	request := fs.String("request", "", "replay this saved request instead of capturing pi's through the daemon")
	saveRequest := fs.String("save-request", "", "write the captured request to this file")
	providerName := fs.String("provider", "", "the provider whose settings the capture copies (default: the one local provider)")
	out := fs.String("out", "", "write the full report as JSON to this file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := noArgs(fs); err != nil {
		return err
	}
	if *server == "" {
		return errors.New("--server is required")
	}

	var base map[string]any
	if *request != "" {
		b, err := os.ReadFile(*request)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &base); err != nil {
			return fmt.Errorf("%s: %w", *request, err)
		}
	} else {
		fmt.Fprintln(stdout, "capturing pi's request through the daemon…")
		cl, _, err := eval.Dial(ctx)
		if err != nil {
			return err
		}
		if base, err = eval.CaptureRequest(ctx, cl, *providerName); err != nil {
			return err
		}
	}
	if *saveRequest != "" {
		b, _ := json.MarshalIndent(base, "", " ")
		if err := os.WriteFile(*saveRequest, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	parts := split(*cacheParts)
	if *cacheAll {
		parts = eval.CacheTestParts
	}
	rep, err := eval.CheckToolCalls(ctx, base, eval.ToolcallOptions{Server: *server, Runs: *runs, Only: split(*only), CacheParts: parts, Log: stdout})
	if err != nil {
		return err
	}
	if *out != "" {
		b, _ := json.MarshalIndent(rep, "", " ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "written %s\n", *out)
	}
	if rep.Failed > 0 {
		return failures(fmt.Sprintf("%d of %d replies failed", rep.Failed, rep.Replies))
	}
	return nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
