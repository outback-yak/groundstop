package modelcheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/recipe"
)

// serve is a model server that asks for the files the way calls says and
// answers the turn after with say.
func serve(t *testing.T, calls []string, say string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role   string `json:"role"`
				CallID string `json:"tool_call_id"`
			} `json:"messages"`
			Tools []any `json:"tools"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		msg := map[string]any{"content": "pong"}
		if len(req.Tools) > 0 {
			answered := map[string]bool{}
			for _, m := range req.Messages {
				if m.Role == "tool" {
					answered[m.CallID] = true
				}
			}
			switch {
			case len(answered) == 0:
				var list []any
				for _, path := range calls {
					list = append(list, map[string]any{"id": path, "type": "function", "function": map[string]any{
						"name": "read_file", "arguments": `{"path":"` + path + `"}`}})
				}
				msg = map[string]any{"content": "", "tool_calls": list}
			case len(answered) != len(calls):
				msg = map[string]any{"content": "a call was left without its answer"}
			case len(calls) == 1 && say == "":
				msg = map[string]any{"content": "", "tool_calls": []any{map[string]any{"id": "2", "type": "function",
					"function": map[string]any{"name": "read_file", "arguments": `{"path":"config/b.json"}`}}}}
			default:
				msg = map[string]any{"content": say}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg, "finish_reason": "stop"}}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSecondToolCall(t *testing.T) {
	both := []string{"config/a.json", "config/b.json"}
	for _, c := range []struct {
		name  string
		calls []string
		say   string
		want  bool
	}{
		{"one after the other", both[:1], "", true},
		{"stops after the first", both[:1], "x is 41", false},
		{"both at once", both, "a.json has 41 and b.json has 17.", true},
		{"both at once, one made up", both, "Both are 41.", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := Run(context.Background(), Options{BaseURL: serve(t, c.calls, c.say), Model: "m"})
			var got *recipe.CheckResult
			for i := range m.Checks {
				if m.Checks[i].Name == "second tool call" {
					got = &m.Checks[i]
				}
			}
			if got == nil || got.Passed != c.want {
				t.Fatalf("got %+v, want passed %v", got, c.want)
			}
			if strings.Contains(got.Detail, "left without") {
				t.Fatal(got.Detail)
			}
		})
	}
}
