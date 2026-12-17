package eval

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ResultsFile is the name of a run's results inside its output folder: one
// Record per line.
const ResultsFile = "results.jsonl"

// Record is one task run once under one configuration.
type Record struct {
	Task     string `json:"task"`
	Config   string `json:"config"`
	Run      int    `json:"run"`
	Thinking string `json:"thinking"`
	Started  string `json:"started"`
	Sandbox  string `json:"sandbox,omitempty"`

	// Skipped says why the run was not tried. A skipped run is neither a
	// pass nor a failure.
	Skipped string `json:"skipped,omitempty"`
	Pass    bool   `json:"pass"`
	Reason  string `json:"reason,omitempty"`
	// Error is set when the harness, not the agent, failed.
	Error    string `json:"error,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`

	// BootMS is from the request to start the sandbox until the agent took
	// the task; WallMS from then until the agent's turn ended.
	BootMS int64 `json:"boot_ms,omitempty"`
	WallMS int64 `json:"wall_ms,omitempty"`

	ToolCalls   int            `json:"tool_calls"`
	ToolErrors  int            `json:"tool_errors"`
	ToolsByName map[string]int `json:"tools_by_name,omitempty"`
	Kit         KitCounts      `json:"kit"`
	FinalText   string         `json:"final_text,omitempty"`

	// From the sandbox's own counts.
	ModelCalls   int64 `json:"model_calls"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CachedTokens int64 `json:"cached_tokens"`
	Compactions  int64 `json:"compactions"`

	// What became of the agent's change set.
	Applied   int `json:"applied"`
	Held      int `json:"held"`
	Conflicts int `json:"conflicts"`
}

// KitCounts are the kit's interventions that the event log shows.
type KitCounts struct {
	// Repairs are tool results that carry the kit's note that the call was
	// corrected. The note is given once per kind of fix, so this counts
	// lessons, not every repaired call.
	Repairs int `json:"repairs"`
	// FormatErrors are calls that did not run because they were malformed
	// even after repair.
	FormatErrors int `json:"format_errors"`
	// The kit's notes, from the event log: every note, and by kind. A loop
	// trip is a hint, then a request for a new plan, then a stop.
	Notes        int `json:"notes"`
	FormatNudges int `json:"format_nudges"`
	LengthNudges int `json:"length_nudges"`
	LoopHints    int `json:"loop_hints"`
	Replans      int `json:"replans"`
	// Stops are runs the kit ended.
	Stops int `json:"stops"`
}

// ReadResults reads the records of an output folder.
func ReadResults(dir string) ([]Record, error) {
	f, err := os.Open(filepath.Join(dir, ResultsFile))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r Record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", ResultsFile, n, err)
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// Summarize makes the table of a set of records: one line per
// configuration, then pass counts per task and configuration, then the
// reason of every failure.
func Summarize(records []Record) string {
	var configs, tasks []string
	seenConfig, seenTask := map[string]bool{}, map[string]bool{}
	for _, r := range records {
		if !seenConfig[r.Config] {
			seenConfig[r.Config] = true
			configs = append(configs, r.Config)
		}
		if !seenTask[r.Task] {
			seenTask[r.Task] = true
			tasks = append(tasks, r.Task)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%-16s %-13s %11s %10s %11s %7s %9s %6s %10s %9s %11s %7s %14s\n",
		"config", "pass", "median wall", "tool calls", "tool errors", "repairs", "malformed", "nudges", "loop trips", "kit stops", "cache reuse", "skipped", "harness errors")
	for _, config := range configs {
		var tried []Record
		skipped := 0
		for _, r := range records {
			if r.Config != config {
				continue
			}
			if r.Skipped != "" {
				skipped++
				continue
			}
			tried = append(tried, r)
		}
		var passed, calls, toolErrors, repairs, malformed, nudges, loops, stops, harness int
		var input, cached int64
		var walls []int64
		for _, r := range tried {
			if r.Pass {
				passed++
			}
			if r.Error != "" {
				harness++
			}
			calls += r.ToolCalls
			toolErrors += r.ToolErrors
			repairs += r.Kit.Repairs
			malformed += r.Kit.FormatErrors
			nudges += r.Kit.FormatNudges + r.Kit.LengthNudges
			loops += r.Kit.LoopHints + r.Kit.Replans
			stops += r.Kit.Stops
			input += r.InputTokens
			cached += r.CachedTokens
			if r.WallMS > 0 {
				walls = append(walls, r.WallMS)
			}
		}
		pass := "-"
		if len(tried) > 0 {
			pass = fmt.Sprintf("%d/%d (%d%%)", passed, len(tried), 100*passed/len(tried))
		}
		wall := "-"
		if m, ok := median(walls); ok {
			wall = fmt.Sprintf("%d s", (m+500)/1000)
		}
		// The agent counts tokens read from the server's cache apart from
		// the ones it had to compute.
		reuse := "-"
		if input+cached > 0 {
			reuse = fmt.Sprintf("%d%%", 100*cached/(input+cached))
		}
		fmt.Fprintf(&b, "%-16s %-13s %11s %10d %11d %7d %9d %6d %10d %9d %11s %7d %14d\n",
			config, pass, wall, calls, toolErrors, repairs, malformed, nudges, loops, stops, reuse, skipped, harness)
	}

	fmt.Fprintf(&b, "\n%-24s", "task")
	for _, config := range configs {
		fmt.Fprintf(&b, "%16s", config)
	}
	b.WriteString("\n")
	for _, task := range tasks {
		fmt.Fprintf(&b, "%-24s", task)
		for _, config := range configs {
			cell := "-"
			var n, passed int
			skipped := false
			for _, r := range records {
				if r.Task != task || r.Config != config {
					continue
				}
				if r.Skipped != "" {
					skipped = true
					continue
				}
				n++
				if r.Pass {
					passed++
				}
			}
			if n > 0 {
				cell = fmt.Sprintf("%d/%d", passed, n)
			} else if skipped {
				cell = "skipped"
			}
			fmt.Fprintf(&b, "%16s", cell)
		}
		b.WriteString("\n")
	}

	var failures, skips []string
	skipReasons := map[string]bool{}
	for _, r := range records {
		switch {
		case r.Skipped != "":
			key := r.Config + ": " + r.Skipped
			if !skipReasons[key] {
				skipReasons[key] = true
				skips = append(skips, fmt.Sprintf("  %s %s: %s", r.Config, r.Task, r.Skipped))
			}
		case !r.Pass:
			failures = append(failures, fmt.Sprintf("  %s %s #%d: %s", r.Config, r.Task, r.Run, clip(r.Reason, 140)))
		}
	}
	if len(failures) > 0 {
		b.WriteString("\nfailures:\n" + strings.Join(failures, "\n") + "\n")
	}
	if len(skips) > 0 {
		b.WriteString("\nskipped (first of each reason):\n" + strings.Join(skips, "\n") + "\n")
	}
	return b.String()
}

// median is the lower middle value.
func median(values []int64) (int64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	s := append([]int64(nil), values...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[(len(s)-1)/2], true
}

// clip shortens text to at most n runes.
func clip(text string, n int) string {
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return string(r[:n]) + "…"
}
