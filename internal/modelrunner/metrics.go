package modelrunner

import (
	"bufio"
	"context"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// Metrics are a model server's own counters, as llama.cpp's llama-server
// offers them at /metrics when it is started with --metrics, or Splash at
// its /metrics. They describe the server as a whole, across every sandbox
// that uses it.
type Metrics struct {
	// Tokens over the server's life: generated, read from prompts, and
	// the part of the prompts that came from the server's cache.
	TokensGenerated int64 `json:"tokens_generated"`
	TokensPrompt    int64 `json:"tokens_prompt"`
	TokensCached    int64 `json:"tokens_cached"`
	// The seconds spent generating and reading prompts over the server's
	// life. Two readings of these and of the token counts give the speed
	// between them.
	GenerationSeconds float64 `json:"generation_seconds,omitempty"`
	PromptSeconds     float64 `json:"prompt_seconds,omitempty"`
	// Speeds the server reports, in tokens per second.
	TokensPerSecond       *float64 `json:"tokens_per_second,omitempty"`
	PromptTokensPerSecond *float64 `json:"prompt_tokens_per_second,omitempty"`
	// Requests being answered now, and those waiting for a free slot.
	RequestsProcessing *int64 `json:"requests_processing,omitempty"`
	RequestsDeferred   *int64 `json:"requests_deferred,omitempty"`
}

// maxMetricsBytes bounds what is read from /metrics.
const maxMetricsBytes = 1 << 20

// FetchMetrics asks a server on this computer for its /metrics. It returns
// nil when the server offers none in a form ParseMetrics reads. The caller must
// never use it on a remote provider.
func FetchMetrics(ctx context.Context, baseURL string) *Metrics {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1"), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/metrics", nil)
	if err != nil {
		return nil
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	return ParseMetrics(io.LimitReader(resp.Body, maxMetricsBytes))
}

// ParseMetrics reads llama.cpp's or Splash's Prometheus text. It returns nil
// when the text holds the counters of neither.
func ParseMetrics(r io.Reader) *Metrics {
	llama, splash := map[string]float64{}, map[string]float64{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		values, name := llama, ""
		switch {
		case strings.HasPrefix(line, "llamacpp:"):
			name = strings.TrimPrefix(line, "llamacpp:")
		case strings.HasPrefix(line, "splash_"):
			values, name = splash, strings.TrimPrefix(line, "splash_")
		default:
			continue // comments, and other programs' metrics
		}
		fields := strings.Fields(name)
		if len(fields) < 2 || strings.ContainsRune(fields[0], '{') {
			continue // a labelled series (a histogram's buckets) is not one of these
		}
		v, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		values[fields[0]] = v
	}
	switch {
	case len(llama) > 0:
		return fromLlama(llama)
	case len(splash) > 0:
		return fromSplash(splash)
	}
	return nil
}

func fromLlama(values map[string]float64) *Metrics {
	m := &Metrics{
		TokensGenerated:   int64(values["tokens_predicted_total"]),
		TokensPrompt:      int64(values["prompt_tokens_total"]),
		TokensCached:      int64(values["prompt_tokens_cached_total"]),
		GenerationSeconds: values["tokens_predicted_seconds_total"],
		PromptSeconds:     values["prompt_seconds_total"],
	}
	m.TokensPerSecond = speed(values, "predicted_tokens_seconds", "tokens_predicted_total", "tokens_predicted_seconds_total")
	m.PromptTokensPerSecond = speed(values, "prompt_tokens_seconds", "prompt_tokens_total", "prompt_seconds_total")
	m.RequestsProcessing = count(values, "requests_processing")
	m.RequestsDeferred = count(values, "requests_deferred")
	return m
}

// fromSplash reads Splash's names. Its times are in milliseconds.
func fromSplash(values map[string]float64) *Metrics {
	m := &Metrics{
		TokensGenerated:   int64(values["decode_output_tokens_total"]),
		TokensPrompt:      int64(values["prefill_input_tokens_total"]),
		TokensCached:      int64(values["cache_reused_tokens_total"]),
		GenerationSeconds: values["decode_wall_milliseconds_total"] / 1000,
		PromptSeconds:     values["prefill_wall_milliseconds_total"] / 1000,
	}
	values["decode_seconds_total"] = m.GenerationSeconds
	values["prefill_seconds_total"] = m.PromptSeconds
	m.TokensPerSecond = speed(values, "decode_tokens_per_second", "decode_output_tokens_total", "decode_seconds_total")
	m.PromptTokensPerSecond = speed(values, "prefill_tokens_per_second", "prefill_input_tokens_total", "prefill_seconds_total")
	m.RequestsProcessing = count(values, "frontend_active")
	m.RequestsDeferred = count(values, "frontend_waiting")
	return m
}

func count(values map[string]float64, name string) *int64 {
	v, ok := values[name]
	if !ok {
		return nil
	}
	n := int64(v)
	return &n
}

// speed is the server's own figure for a speed when it gives one, and else
// its tokens divided by the seconds they took.
func speed(values map[string]float64, gauge, tokens, seconds string) *float64 {
	if v, ok := values[gauge]; ok && v > 0 {
		v = math.Round(v*10) / 10
		return &v
	}
	if values[seconds] > 0 {
		v := math.Round(values[tokens]/values[seconds]*10) / 10
		return &v
	}
	return nil
}
