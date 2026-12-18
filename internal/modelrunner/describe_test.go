package modelrunner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/outback-yak/groundstop/internal/modelcatalog"
)

func TestDescribe(t *testing.T) {
	serve := func(routes map[string]string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, ok := routes[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for name, c := range map[string]struct {
		routes map[string]string
		want   modelcatalog.Server
	}{
		"splash": {
			map[string]string{"/v1/models": `{"data":[{"id":"other","owned_by":"splash","context_length":9},{"id":"qwen4-35b-a3b","owned_by":"splash","max_model_len":400000,"context_length":400000}]}`},
			modelcatalog.Server{ContextWindow: 400000, BudgetField: "thinking_token_budget"},
		},
		"llama-server": {
			map[string]string{
				"/v1/models": `{"data":[{"id":"qwen4-35b-a3b","owned_by":"llamacpp","meta":{"n_ctx_train":1048576}}]}`,
				"/props":     `{"default_generation_settings":{"n_ctx":262144}}`,
			},
			modelcatalog.Server{ContextWindow: 262144, BudgetField: "thinking_budget_tokens"},
		},
		"llama-server with the vision tower": {
			map[string]string{
				"/v1/models": `{"data":[{"id":"qwen4-35b-a3b","owned_by":"llamacpp"}]}`,
				"/props":     `{"default_generation_settings":{"n_ctx":131072},"modalities":{"vision":true,"audio":false}}`,
			},
			modelcatalog.Server{ContextWindow: 131072, BudgetField: "thinking_budget_tokens"},
		},
		"llama-server without the vision tower": {
			map[string]string{
				"/v1/models": `{"data":[{"id":"qwen4-35b-a3b","owned_by":"llamacpp"}]}`,
				"/props":     `{"default_generation_settings":{"n_ctx":65536},"modalities":{"vision":false,"audio":false}}`,
			},
			modelcatalog.Server{ContextWindow: 65536, BudgetField: "thinking_budget_tokens", TextOnly: true},
		},
		"a server that says nothing": {
			map[string]string{"/v1/models": `{"data":[{"id":"m"}]}`},
			modelcatalog.Server{},
		},
		"no server": {map[string]string{}, modelcatalog.Server{}},
	} {
		// The base URL is given as providers write it, with and without /v1.
		for _, suffix := range []string{"", "/v1", "/v1/"} {
			if got := Describe(context.Background(), serve(c.routes)+suffix, "qwen4-35b-a3b"); got != c.want {
				t.Errorf("%s (%q): %+v, want %+v", name, suffix, got, c.want)
			}
		}
	}
}
