// Package modelcheck tries a served model the way an agent uses it: a
// short answer with thinking off, a tool call and a second one after its
// result, a thinking budget, an image inside a tool result, and decode and
// prefill speed. It is what "groundstop model check" runs once a model is
// ready, so a recipe someone wrote is known to work before an agent finds
// out it does not. It is not a benchmark: each check runs once.
package modelcheck

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/recipe"
)

// Options say what to check.
type Options struct {
	BaseURL string // the server, without /v1
	Model   string
	Entry   modelcatalog.Entry
	// BudgetField is where the server takes a thinking budget ("" skips
	// that check).
	BudgetField string
	Images      bool
	// PIDs are the server's processes, for its memory footprint.
	PIDs []int
	Log  io.Writer
}

type chat struct {
	opt    Options
	client *http.Client
}

type reply struct {
	Content   string
	Reasoning string
	Calls     []map[string]any
	Finish    string
	Prompt    int
	Completed int
	Seconds   float64
	Decode    float64 // tok/s the server reported, or 0
	Prefill   float64
}

func (c *chat) post(ctx context.Context, body map[string]any) (*reply, error) {
	body["model"] = c.opt.Model
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.opt.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(raw[:min(len(raw), 300)])))
	}
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string           `json:"content"`
				ReasoningContent string           `json:"reasoning_content"`
				Reasoning        string           `json:"reasoning"`
				ToolCalls        []map[string]any `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
		Timings struct {
			Predicted float64 `json:"predicted_per_second"`
			Prompt    float64 `json:"prompt_per_second"`
		} `json:"timings"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
		return nil, fmt.Errorf("the answer is not a chat completion: %.200s", raw)
	}
	m := out.Choices[0].Message
	r := &reply{Content: m.Content, Reasoning: m.ReasoningContent + m.Reasoning, Calls: m.ToolCalls, Finish: out.Choices[0].FinishReason,
		Prompt: out.Usage.Prompt, Completed: out.Usage.Completion, Seconds: time.Since(start).Seconds(),
		Decode: out.Timings.Predicted, Prefill: out.Timings.Prompt}
	return r, nil
}

// thinking returns the request fields that turn thinking on or off for
// this model, from its catalog entry, as an agent's request would.
func (c *chat) thinking(on bool, effort string) map[string]any {
	compat, _ := c.opt.Entry.Pi["compat"].(map[string]any)
	if compat == nil || compat["thinkingFormat"] != "chat-template" {
		return map[string]any{}
	}
	if !on {
		if off := c.opt.Entry.ThinkingOff(); off != nil {
			return off
		}
		return map[string]any{}
	}
	kwargs, _ := compat["chatTemplateKwargs"].(map[string]any)
	out := map[string]any{}
	for k, v := range kwargs {
		switch x := v.(type) {
		case map[string]any:
			switch x["$var"] {
			case "thinking.enabled":
				out[k] = true
			case "thinking.effort":
				out[k] = effort
			}
		default:
			out[k] = v
		}
	}
	return map[string]any{"chat_template_kwargs": out}
}

func (c *chat) thinks() bool {
	compat, _ := c.opt.Entry.Pi["compat"].(map[string]any)
	return compat != nil && compat["thinkingFormat"] == "chat-template"
}

func (c *chat) body(messages []any, think bool, effort string, maxTokens int, extra map[string]any) map[string]any {
	b := map[string]any{"messages": messages, "max_tokens": maxTokens}
	if sp, ok := c.opt.Entry.Pi["samplingParams"].(map[string]any); ok {
		for k, v := range sp {
			b[k] = v
		}
	}
	for k, v := range c.thinking(think, effort) {
		b[k] = v
	}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

var tools = []any{
	map[string]any{"type": "function", "function": map[string]any{
		"name": "read_file", "description": "Read a file from the workspace and return its contents.",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}}}},
	map[string]any{"type": "function", "function": map[string]any{
		"name": "screenshot", "description": "Take a screenshot of the browser page.",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{}}}},
}

func pngData(c color.RGBA) string {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

// Run makes the checks and returns what they found.
func Run(ctx context.Context, opt Options) *recipe.Measured {
	log := opt.Log
	if log == nil {
		log = io.Discard
	}
	c := &chat{opt: opt, client: &http.Client{Timeout: 10 * time.Minute}}
	m := &recipe.Measured{When: time.Now().UTC().Format(time.RFC3339), Passed: true, Speeds: map[string]float64{}}
	add := func(r recipe.CheckResult) {
		if !r.Passed {
			m.Passed = false
		}
		mark := "pass"
		if !r.Passed {
			mark = "FAIL"
		}
		fmt.Fprintf(log, "%s  %-22s %s\n", mark, r.Name, r.Detail)
		m.Checks = append(m.Checks, r)
	}
	user := func(s string) map[string]any { return map[string]any{"role": "user", "content": s} }

	// 1. A plain answer, thinking off.
	if r, err := c.post(ctx, c.body([]any{user("Reply with exactly: pong")}, false, "", 256, nil)); err != nil {
		add(recipe.CheckResult{Name: "answers", Detail: err.Error()})
		return m // nothing else will work
	} else {
		ok := strings.Contains(strings.ToLower(r.Content), "pong")
		add(recipe.CheckResult{Name: "answers", Passed: ok, Detail: fmt.Sprintf("%q in %.1f s", clip(r.Content), r.Seconds)})
	}

	// 2-3. A tool call, then another after its result.
	msgs := []any{
		map[string]any{"role": "system", "content": "You are a coding agent. Use tools; do not guess file contents."},
		user("Read config/a.json, then read config/b.json, then tell me both values of the key 'x'."),
	}
	r, err := c.post(ctx, c.body(msgs, c.thinks(), "low", 2048, map[string]any{"tools": tools}))
	switch {
	case err != nil:
		add(recipe.CheckResult{Name: "tool call", Detail: err.Error()})
	case len(r.Calls) == 0:
		add(recipe.CheckResult{Name: "tool call", Detail: fmt.Sprintf("no tool call; it said %q (finish %s)", clip(r.Content), r.Finish)})
	default:
		add(recipe.CheckResult{Name: "tool call", Passed: true, Detail: callName(r.Calls[0])})
		// A model may ask for both files in one turn. Every call gets its
		// answer, as an agent gives it: one left open confuses the next turn.
		msgs = append(msgs, map[string]any{"role": "assistant", "content": r.Content, "tool_calls": r.Calls})
		both := map[string]bool{}
		for _, call := range r.Calls {
			id, _ := call["id"].(string)
			content := `{"x": 41}`
			if strings.Contains(callArgs(call), "b.json") {
				content = `{"x": 17}`
			}
			both[content] = true
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": id, "content": content})
		}
		r2, err := c.post(ctx, c.body(msgs, c.thinks(), "low", 2048, map[string]any{"tools": tools}))
		switch {
		case err != nil:
			add(recipe.CheckResult{Name: "second tool call", Detail: err.Error()})
		case len(r2.Calls) > 0:
			add(recipe.CheckResult{Name: "second tool call", Passed: true, Detail: callName(r2.Calls[0])})
		case len(both) == 2:
			ok := strings.Contains(r2.Content, "41") && strings.Contains(r2.Content, "17")
			add(recipe.CheckResult{Name: "second tool call", Passed: ok, Detail: fmt.Sprintf("asked for both files at once, then said %q", clip(r2.Content))})
		default:
			add(recipe.CheckResult{Name: "second tool call", Detail: fmt.Sprintf("no second call; it said %q", clip(r2.Content))})
		}
	}

	// 4. A thinking budget holds.
	if c.thinks() && opt.BudgetField != "" {
		hard := []any{user("How many positive integers below 10000 have digits that sum to 20? Think it through carefully.")}
		r, err := c.post(ctx, c.body(hard, true, "high", 4096, map[string]any{opt.BudgetField: 300}))
		switch {
		case err != nil:
			add(recipe.CheckResult{Name: "thinking budget", Detail: err.Error()})
		default:
			// 300 tokens of thinking is about 1,200 characters; allow slack
			// for the closing of the thought.
			ok := len(r.Reasoning) < 3000 && r.Finish != "length"
			add(recipe.CheckResult{Name: "thinking budget", Passed: ok, Detail: fmt.Sprintf("300 asked, %d characters of thinking, %d tokens, finish %s", len(r.Reasoning), r.Completed, r.Finish)})
		}
	}

	// 5. An image inside a tool result, as a browser tool returns one.
	if opt.Images {
		img := []any{
			user("Take a screenshot and tell me the single dominant colour of the page, one word."),
			map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "call_0", "type": "function", "function": map[string]any{"name": "screenshot", "arguments": "{}"}}}},
			map[string]any{"role": "tool", "tool_call_id": "call_0", "content": []any{
				map[string]any{"type": "text", "text": "Screenshot attached."},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": pngData(color.RGBA{220, 20, 20, 255})}}}},
		}
		r, err := c.post(ctx, c.body(img, false, "", 256, map[string]any{"tools": tools}))
		if err != nil {
			add(recipe.CheckResult{Name: "image in tool result", Detail: err.Error()})
		} else {
			ok := strings.Contains(strings.ToLower(r.Content), "red")
			add(recipe.CheckResult{Name: "image in tool result", Passed: ok, Detail: fmt.Sprintf("red shown, it said %q", clip(r.Content))})
		}
	}

	// 6. Decode: a few hundred tokens of prose, thinking off.
	if r, err := c.post(ctx, c.body([]any{user(fmt.Sprintf("Write a 300-word story about a lighthouse keeper named %s.", randomName()))}, false, "", 512, nil)); err == nil {
		d := r.Decode
		if d == 0 && r.Seconds > 0 {
			d = float64(r.Completed) / r.Seconds
		}
		m.Speeds["decode_tok_s"] = round1(d)
		add(recipe.CheckResult{Name: "decode", Passed: true, Detail: fmt.Sprintf("%.1f tok/s over %d tokens", d, r.Completed), Decode: round1(d)})
	} else {
		add(recipe.CheckResult{Name: "decode", Detail: err.Error()})
	}

	// 7. Prefill: about 8,000 tokens of text never seen before.
	if r, err := c.post(ctx, c.body([]any{user(filler(4000) + "\n\nHow many lines above mention the number 7? Answer with a number only.")}, false, "", 16, nil)); err == nil {
		p := r.Prefill
		if p == 0 && r.Seconds > 0 {
			p = float64(r.Prompt) / r.Seconds
		}
		m.Speeds["prefill_tok_s"] = round1(p)
		add(recipe.CheckResult{Name: "prefill", Passed: true, Detail: fmt.Sprintf("%.0f tok/s over %d tokens", p, r.Prompt)})
	} else {
		add(recipe.CheckResult{Name: "prefill", Detail: err.Error()})
	}

	m.FootprintBytes = Footprint(opt.PIDs)
	if m.FootprintBytes > 0 {
		fmt.Fprintf(log, "      %-22s %.1f GB\n", "memory footprint", float64(m.FootprintBytes)/1e9)
	}
	return m
}

func callName(call map[string]any) string {
	f, _ := call["function"].(map[string]any)
	name, _ := f["name"].(string)
	return name + " " + clip(callArgs(call))
}

func callArgs(call map[string]any) string {
	f, _ := call["function"].(map[string]any)
	args, _ := f["arguments"].(string)
	return args
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

var names = []string{"Ama", "Bikash", "Chen", "Dolma", "Esra", "Farid", "Gita", "Hana", "Ivo", "Jun"}

func randomName() string { return names[rand.Intn(len(names))] + strconv.Itoa(rand.Intn(1000)) }

// filler is about n tokens of lines that differ, so no cache has them.
func filler(n int) string {
	var b strings.Builder
	seed := rand.Int63()
	r := rand.New(rand.NewSource(seed))
	for i := 0; b.Len() < n*4; i++ {
		fmt.Fprintf(&b, "Line %d: shipment %d left depot %d with %d crates at %02d:%02d.\n", i, r.Intn(100000), r.Intn(50), r.Intn(900), r.Intn(24), r.Intn(60))
	}
	return b.String()
}

var footprintRe = regexp.MustCompile(`Footprint:\s*([0-9.]+)\s*(KB|MB|GB|B)`)

// Footprint adds up the memory footprint of processes, as macOS counts
// it (including memory the GPU uses for them). It is 0 when it cannot be
// read.
func Footprint(pids []int) int64 {
	var total int64
	for _, pid := range pids {
		out, err := exec.Command("/usr/bin/footprint", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			continue
		}
		mm := footprintRe.FindSubmatch(out)
		if mm == nil {
			continue
		}
		v, _ := strconv.ParseFloat(string(mm[1]), 64)
		switch string(mm[2]) {
		case "KB":
			v *= 1 << 10
		case "MB":
			v *= 1 << 20
		case "GB":
			v *= 1 << 30
		}
		total += int64(v)
	}
	return total
}
