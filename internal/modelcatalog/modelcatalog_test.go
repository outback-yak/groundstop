package modelcatalog

import (
	"encoding/json"
	"testing"
)

func TestQwen4(t *testing.T) {
	e, ok := Lookup("Qwen4-35B-A3B")
	if !ok || e.ContextWindow != 400000 || e.ThinkingBudgets["high"] != 25000 || !e.Images {
		t.Fatalf("entry: %+v, %v", e, ok)
	}

	// A server that says nothing: the catalog's figures, and no budget field.
	m := e.PiModel("qwen4-35b-a3b", Server{})
	if m["contextWindow"] != 400000 || m["maxTokens"] != 32768 || m["reasoning"] != true {
		t.Errorf("model: %v", m)
	}
	if _, has := m["compat"].(map[string]any)["thinkingTokenBudgetField"]; has {
		t.Error("a budget field was named for a server that named none")
	}

	// A server started with less context is the limit; one with more is not.
	if m := e.PiModel("x", Server{ContextWindow: 262144}); m["contextWindow"] != 262144 {
		t.Errorf("smaller server: %v", m["contextWindow"])
	}
	if m := e.PiModel("x", Server{ContextWindow: 1 << 20}); m["contextWindow"] != 400000 {
		t.Errorf("larger server: %v", m["contextWindow"])
	}

	// The server's budget field is added without changing the catalog.
	// A server started without the vision tower: the agent is told text only.
	if m := e.PiModel("x", Server{TextOnly: true}); len(m["input"].([]string)) != 1 {
		t.Errorf("a text-only server still takes %v", m["input"])
	}
	m = e.PiModel("x", Server{BudgetField: "thinking_token_budget"})
	compat := m["compat"].(map[string]any)
	if compat["thinkingTokenBudgetField"] != "thinking_token_budget" || compat["thinkingFormat"] != "chat-template" {
		t.Errorf("compat: %v", compat)
	}
	if _, has := e.Pi["compat"].(map[string]any)["thinkingTokenBudgetField"]; has {
		t.Error("PiModel wrote into the catalog")
	}
	if _, err := json.Marshal(m); err != nil {
		t.Error(err)
	}

	if got := e.PiSettings()["thinkingBudgets"].(map[string]int)["high"]; got != 25000 {
		t.Errorf("settings: %v", got)
	}
}

func TestDefault(t *testing.T) {
	if _, ok := Lookup("no-such-model"); ok {
		t.Fatal("found a model that is not listed")
	}
	e := Default()
	m := e.PiModel("m", Server{BudgetField: "thinking_budget_tokens", ContextWindow: 8192})
	if m["contextWindow"] != 8192 || len(m["input"].([]string)) != 1 {
		t.Errorf("model: %v", m)
	}
	if _, has := m["compat"]; has {
		t.Error("a model with no thinking budgets was given a budget field")
	}
	if len(e.PiSettings()) != 0 {
		t.Errorf("settings: %v", e.PiSettings())
	}
}

func TestThinkingOff(t *testing.T) {
	e, _ := Lookup("qwen4-35b-a3b")
	got, _ := json.Marshal(e.ThinkingOff())
	if string(got) != `{"chat_template_kwargs":{"enable_thinking":false,"preserve_thinking":true}}` {
		t.Errorf("qwen4: %s", got)
	}
	if off := Default().ThinkingOff(); off != nil {
		t.Errorf("a model the catalog does not list: %v", off)
	}
}
