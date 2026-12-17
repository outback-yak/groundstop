package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/event"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// Config is what one arm of a comparison changes about the agent.
type Config struct {
	Name     string `json:"name"`
	Thinking string `json:"thinking"`
	// Kit is the kit's setting (internal/piext/kit.ts): empty for its
	// defaults, "off", or a JSON object of toggles.
	Kit string `json:"kit,omitempty"`
}

// Configs are the configurations a run can compare.
var Configs = []Config{
	{Name: "kit", Thinking: "medium"},
	{Name: "no-kit", Thinking: "medium", Kit: "off"},
	{Name: "kit-think-off", Thinking: "off"},
	{Name: "kit-think-low", Thinking: "low"},
	{Name: "kit-think-high", Thinking: "high"},
}

// ConfigNames returns the names of Configs.
func ConfigNames() []string {
	names := make([]string, len(Configs))
	for i, c := range Configs {
		names[i] = c.Name
	}
	return names
}

// FindConfigs returns the configurations named.
func FindConfigs(names []string) ([]Config, error) {
	var out []Config
	for _, name := range names {
		found := false
		for _, c := range Configs {
			if c.Name == name {
				out = append(out, c)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("no config %s; configs: %s", name, strings.Join(ConfigNames(), ", "))
		}
	}
	return out, nil
}

// Dial connects to the daemon of the state directory the command line
// would use, and checks that it answers.
func Dial(ctx context.Context) (*client.Client, api.Version, error) {
	layout, err := statedir.Resolve()
	if err != nil {
		return nil, api.Version{}, err
	}
	cl := client.New(layout.Socket())
	v, err := cl.Version(ctx)
	if err != nil {
		return nil, v, fmt.Errorf("the daemon of %s: %s", layout.Root, client.Describe(err))
	}
	return cl, v, nil
}

// ModelProvider returns the provider a sandbox will use: the one named, or
// the one local provider. Its model server must answer.
func ModelProvider(ctx context.Context, cl *client.Client, name string) (api.Provider, error) {
	list, err := cl.Providers(ctx)
	if err != nil {
		return api.Provider{}, err
	}
	var chosen *api.Provider
	for i := range list {
		p := &list[i]
		switch {
		case name != "" && p.Name == name:
			chosen = p
		case name == "" && !p.Remote:
			if chosen != nil {
				return api.Provider{}, errors.New("the daemon has more than one local provider; name one with --provider")
			}
			chosen = p
		}
	}
	if chosen == nil {
		if name != "" {
			return api.Provider{}, fmt.Errorf("the daemon has no provider named %q", name)
		}
		return api.Provider{}, errors.New("the daemon has no local provider")
	}
	if chosen.State != "ready" && chosen.State != "external" {
		return *chosen, fmt.Errorf("the model server of the provider %q is %s; start it first", chosen.Name, chosen.State)
	}
	return *chosen, nil
}

// Options configure Run.
type Options struct {
	Client *client.Client
	// Provider is the model provider the sandboxes use: its name, as
	// ModelProvider found it.
	Provider string
	Configs  []Config
	// Runs is how many times each task runs under each configuration.
	Runs int
	// Parallel is how many sandboxes run at once. They share one model
	// server, so wall-clock numbers mean something only at 1.
	Parallel int
	// Timeout bounds one agent's work. It is then aborted.
	Timeout time.Duration
	// Out is the output folder: results, and per run the project folder as
	// the agent left it and the sandbox's event log.
	Out string
	// Keep leaves the sandboxes in place, stopped, for a look.
	Keep    bool
	Checker Checker
	// Log receives one line per finished run.
	Log io.Writer
}

type job struct {
	task   Task
	config Config
	run    int
}

// Run runs tasks under each configuration, Runs times, and appends a
// Record per run to Out/results.jsonl as it finishes. Runs are interleaved
// by configuration, so a slow drift (heat, a battery) does not land on one
// configuration.
func Run(ctx context.Context, tasks []Task, opt Options) ([]Record, error) {
	if err := os.MkdirAll(opt.Out, 0o755); err != nil {
		return nil, err
	}
	results, err := os.OpenFile(filepath.Join(opt.Out, ResultsFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	defer results.Close()
	if opt.Log == nil {
		opt.Log = io.Discard
	}

	var jobs []job
	for run := 1; run <= opt.Runs; run++ {
		for _, t := range tasks {
			for _, c := range opt.Configs {
				jobs = append(jobs, job{task: t, config: c, run: run})
			}
		}
	}
	queue := make(chan job)
	go func() {
		defer close(queue)
		for _, j := range jobs {
			select {
			case queue <- j:
			case <-ctx.Done():
				return
			}
		}
	}()

	var (
		mu      sync.Mutex
		records []Record
		wg      sync.WaitGroup
	)
	workers := opt.Parallel
	if workers < 1 {
		workers = 1
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range queue {
				rec := runOne(ctx, opt, j)
				line, _ := json.Marshal(rec)
				mu.Lock()
				records = append(records, rec)
				_, _ = results.Write(append(line, '\n'))
				fmt.Fprintln(opt.Log, recordLine(rec))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return records, ctx.Err()
}

// recordLine is how a finished run is reported as it happens.
func recordLine(r Record) string {
	verdict := "fail"
	switch {
	case r.Skipped != "":
		return fmt.Sprintf("skip  %-14s %-22s #%d  %s", r.Config, r.Task, r.Run, r.Skipped)
	case r.Pass:
		verdict = "PASS"
	}
	return fmt.Sprintf("%s  %-14s %-22s #%d  %3d s  %2d tools  %s", verdict, r.Config, r.Task, r.Run, (r.WallMS+500)/1000, r.ToolCalls, clip(r.Reason, 90))
}

func runOne(ctx context.Context, opt Options, j job) Record {
	rec := Record{Task: j.task.ID, Config: j.config.Name, Run: j.run, Thinking: j.config.Thinking, Started: time.Now().UTC().Format(time.RFC3339)}
	if why := MissingPrograms(j.task); why != "" {
		rec.Skipped = why
		return rec
	}
	runDir := filepath.Join(opt.Out, "runs", j.config.Name, j.task.ID, strconv.Itoa(j.run))
	project := filepath.Join(runDir, "project")
	harness := func(err error) Record {
		rec.Error = clip(err.Error(), 500)
		rec.Reason = "harness: " + rec.Error
		return rec
	}
	if err := os.RemoveAll(runDir); err != nil {
		return harness(err)
	}
	if err := os.MkdirAll(project, 0o755); err != nil {
		return harness(err)
	}
	if err := Prepare(ctx, project, j.task, false); err != nil {
		return harness(err)
	}
	if err := agentRun(ctx, opt, j, project, runDir, &rec); err != nil {
		return harness(err)
	}
	out := opt.Checker.Check(ctx, j.task, project, filepath.Join(runDir, "check"))
	rec.Pass = out.Pass && !rec.TimedOut
	rec.Reason = out.Reason
	if rec.TimedOut {
		rec.Reason = fmt.Sprintf("timed out after %s; check: %s", opt.Timeout, out.Reason)
	}
	return rec
}

// agentRun puts the task to an agent in a new sandbox on project, waits for
// its turn to end, applies its change set to project, and records what the
// sandbox says about the run. The sandbox is removed afterwards unless
// opt.Keep.
func agentRun(ctx context.Context, opt Options, j job, project, runDir string, rec *Record) (err error) {
	cl := opt.Client
	spec := map[string]any{"spec": 1, "name": fmt.Sprintf("eval %s %s %d", j.task.ID, j.config.Name, j.run)}
	if opt.Provider != "" {
		spec["model"] = map[string]any{"provider": opt.Provider}
	}
	if j.config.Kit != "" {
		// The driver hands this one variable of the sandbox file to the kit.
		spec["agent"] = map[string]any{"env": map[string]any{"GROUNDSTOP_KIT": j.config.Kit}}
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	prompt := j.task.Prompt
	requested := time.Now()
	sb, err := cl.Create(ctx, api.CreateRequest{Spec: specJSON, BaseDir: project, Task: &prompt, Thinking: j.config.Thinking, ApprovalMode: "auto"})
	if err != nil {
		return fmt.Errorf("start a sandbox: %s", client.Describe(err))
	}
	id := sb.ID
	rec.Sandbox = id
	defer func() {
		// The sandbox goes even when the run was interrupted.
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, stopErr := cl.Stop(cleanup, id); stopErr != nil && err == nil {
			err = fmt.Errorf("stop the sandbox: %s", client.Describe(stopErr))
		}
		if !opt.Keep {
			if rmErr := cl.Remove(cleanup, id); rmErr != nil && err == nil {
				err = fmt.Errorf("remove the sandbox: %s", client.Describe(rmErr))
			}
		}
	}()

	w := waitTurn(ctx, cl, id, requested, opt.Timeout)
	rec.BootMS, rec.WallMS, rec.TimedOut = w.bootMS, w.wallMS, w.timedOut
	if w.err != nil {
		return w.err
	}

	// Stopping collects the final change set (SPEC 5).
	if _, err := cl.Stop(ctx, id); err != nil {
		return fmt.Errorf("stop the sandbox: %s", client.Describe(err))
	}
	detail, err := cl.Get(ctx, id)
	if err != nil {
		return err
	}
	if u := detail.Usage; u != nil {
		rec.InputTokens, rec.OutputTokens, rec.CachedTokens, rec.Compactions = u.InputTokens, u.OutputTokens, u.CachedTokens, u.Compactions
	}
	if n := detail.Network; n != nil {
		rec.ModelCalls = n.ModelCalls
	}
	changes, err := cl.Changes(ctx, id)
	if err != nil {
		return fmt.Errorf("read the change set: %s", client.Describe(err))
	}
	if changes.N > 0 {
		applied, err := cl.Apply(ctx, id, changes.N, api.ApplyRequest{})
		if err != nil {
			return fmt.Errorf("apply the change set: %s", client.Describe(err))
		}
		rec.Applied, rec.Held, rec.Conflicts = len(applied.Applied), len(applied.Held), len(applied.Conflicts)
	}

	events, raw, err := readEvents(ctx, cl, id)
	if err != nil {
		return fmt.Errorf("read the event log: %s", client.Describe(err))
	}
	if err := os.WriteFile(filepath.Join(runDir, "events.jsonl"), raw, 0o644); err != nil {
		return err
	}
	st := Tally(events)
	rec.ToolCalls, rec.ToolErrors, rec.ToolsByName, rec.Kit, rec.FinalText = st.ToolCalls, st.ToolErrors, st.ToolsByName, st.Kit, st.FinalText
	return nil
}

// waited is how an agent's turn went.
type waited struct {
	bootMS, wallMS int64
	timedOut       bool
	err            error
}

// abortPatience is how long an aborted turn gets to end.
const abortPatience = time.Minute

// waitTurn follows a sandbox's events until the turn that answers its task
// ends. A turn that runs past timeout is aborted.
func waitTurn(ctx context.Context, cl *client.Client, id string, requested time.Time, timeout time.Duration) waited {
	var w waited
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	evs := make(chan event.Event, 64)
	streamErr := make(chan error, 1)
	go func() {
		defer close(evs)
		streamErr <- cl.Events(ctx, id, 0, true, func(e client.Event) error {
			var ev event.Event
			if err := json.Unmarshal(e.Raw, &ev); err != nil {
				return err
			}
			select {
			case evs <- ev:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()

	var taken time.Time
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case ev, open := <-evs:
			if !open {
				w.err = errors.New("the event stream ended before the agent's turn did")
				if err := <-streamErr; err != nil {
					w.err = fmt.Errorf("the event stream broke: %s", client.Describe(err))
				}
				return w
			}
			switch ev.Type {
			case event.TypeUserMessage:
				if taken.IsZero() {
					taken = time.Now()
					w.bootMS = taken.Sub(requested).Milliseconds()
				}
			case typeTurn:
				// A turn before the task, if any, is not the task's.
				if !taken.IsZero() {
					w.wallMS = time.Since(taken).Milliseconds()
					return w
				}
			case event.TypeSandboxState:
				state, _ := ev.Data["state"].(string)
				if source, _ := ev.Data["source"].(string); source == "host" && (state == "failed" || state == "stopped") {
					why, _ := ev.Data["error"].(string)
					w.err = fmt.Errorf("the sandbox %s: %s", state, why)
					return w
				}
			}
		case <-deadline.C:
			if w.timedOut {
				w.err = fmt.Errorf("the agent's turn did not end within %s of its abort", abortPatience)
				return w
			}
			w.timedOut = true
			if _, err := cl.Abort(ctx, id); err != nil {
				w.err = fmt.Errorf("abort the agent: %s", client.Describe(err))
				return w
			}
			deadline.Reset(abortPatience)
		case <-ctx.Done():
			w.err = ctx.Err()
			return w
		}
	}
}

// readEvents reads a sandbox's whole event log, parsed and as it came.
func readEvents(ctx context.Context, cl *client.Client, id string) ([]event.Event, []byte, error) {
	var events []event.Event
	var raw []byte
	err := cl.Events(ctx, id, 0, false, func(e client.Event) error {
		var ev event.Event
		if err := json.Unmarshal(e.Raw, &ev); err != nil {
			return err
		}
		events = append(events, ev)
		raw = append(append(raw, e.Raw...), '\n')
		return nil
	})
	return events, raw, err
}

// Meta is written beside the results, to say what was run.
type Meta struct {
	Started  string      `json:"started"`
	Daemon   api.Version `json:"daemon"`
	Provider string      `json:"provider"`
	Model    string      `json:"model"`
	Configs  []Config    `json:"configs"`
	Runs     int         `json:"runs"`
	Tasks    []string    `json:"tasks"`
	Parallel int         `json:"parallel"`
	Timeout  string      `json:"timeout"`
}

// WriteMeta writes meta.json into dir.
func WriteMeta(dir string, m Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "meta.json"), append(b, '\n'), 0o644)
}
