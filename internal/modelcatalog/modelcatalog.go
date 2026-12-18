// Package modelcatalog is what Groundstop knows about the models it serves
// to agents: how much context a model takes, how long it may think, and how
// the agent has to ask it to think at all.
//
// A model server does not say these things, and an agent that guesses them
// wrong compacts too early, thinks without end, or never thinks. The
// catalog is part of the binary, so a sandbox does not depend on a file of
// another program on the host. A model it does not list gets Default.
//
// What depends on the server rather than the model (the context it was
// started with, the request field that carries a thinking budget) is not
// here: package modelrunner asks the server (Describe), and Entry.For
// combines the two.
package modelcatalog

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed catalog.json
var catalogJSON []byte

// Entry is one model.
type Entry struct {
	// About is a sentence for people.
	About string `json:"about"`
	// ContextWindow is the most context the agent should fill, in tokens.
	// It may be less than the model was trained for: reading a long context
	// again is slow.
	ContextWindow int `json:"context_window"`
	// MaxOutputTokens is the longest reply, thinking included.
	MaxOutputTokens int `json:"max_output_tokens"`
	// Images says that the model reads images.
	Images bool `json:"images"`
	// ThinkingBudgets are the most tokens of thinking in one turn, by pi's
	// thinking level: minimal, low, medium and high. pi gives xhigh the
	// budget of high, so "high" is also the budget of the top level.
	ThinkingBudgets map[string]int `json:"thinking_budgets"`
	// Pi holds the keys of pi's model entry that say how this model is
	// asked to think and sampled. They are pi's own and are passed on as
	// they are.
	Pi map[string]any `json:"pi"`
}

// Default is the entry of a model the catalog does not list: a small
// context, text only, no thinking.
func Default() Entry {
	return Entry{ContextWindow: 32768, MaxOutputTokens: 8192}
}

var catalog = func() map[string]Entry {
	var m map[string]Entry
	if err := json.Unmarshal(catalogJSON, &m); err != nil {
		panic("modelcatalog: catalog.json: " + err.Error()) // part of the binary
	}
	return m
}()

// Extra, when set, is asked before the built-in catalog: it answers for
// models a user's recipe describes (package recipe sets it).
var Extra func(id string) (Entry, bool)

// Lookup returns the entry of a model by the name its server answers to.
func Lookup(id string) (Entry, bool) {
	if Extra != nil {
		if e, ok := Extra(id); ok {
			return e, true
		}
	}
	return Builtin(id)
}

// Builtin returns the entry the binary itself has for a model.
func Builtin(id string) (Entry, bool) {
	e, ok := catalog[strings.ToLower(id)]
	return e, ok
}

// IDs lists the models of the catalog.
func IDs() []string {
	out := make([]string, 0, len(catalog))
	for id := range catalog {
		out = append(out, id)
	}
	return out
}

// Server is what a model server said about itself. The zero value is a
// server that said nothing.
type Server struct {
	// ContextWindow is the context the server gives one conversation, or 0.
	ContextWindow int
	// BudgetField is the request field in which this server takes a
	// thinking budget, or "".
	BudgetField string
	// TextOnly says the server reads no images, whatever the model can do:
	// it was started without the model's vision tower.
	TextOnly bool
}

// PiModel returns the entry for the model in pi's format, as the one model
// of the provider the guest's pi is given. The server's context is the
// limit when it is smaller than the catalog's, because a conversation that
// outgrows the server fails, while one that compacts early only loses time.
func (e Entry) PiModel(id string, s Server) map[string]any {
	window := e.ContextWindow
	if s.ContextWindow > 0 && s.ContextWindow < window {
		window = s.ContextWindow
	}
	input := []string{"text"}
	if e.Images && !s.TextOnly {
		input = append(input, "image")
	}
	out := map[string]any{"id": id, "name": id, "contextWindow": window, "maxTokens": e.MaxOutputTokens, "input": input}
	for k, v := range e.Pi {
		out[k] = v
	}
	if s.BudgetField != "" && len(e.ThinkingBudgets) > 0 {
		compat := map[string]any{}
		if have, ok := e.Pi["compat"].(map[string]any); ok {
			for k, v := range have {
				compat[k] = v
			}
		}
		compat["thinkingTokenBudgetField"] = s.BudgetField
		out["compat"] = compat
	}
	return out
}

// PiSettings returns the keys of pi's settings that follow from the entry.
func (e Entry) PiSettings() map[string]any {
	out := map[string]any{}
	if len(e.ThinkingBudgets) > 0 {
		out["thinkingBudgets"] = e.ThinkingBudgets
	}
	return out
}

// ThinkingOff returns the request fields that ask the model to answer
// without thinking, for a call the host makes itself (SPEC 8.1). It reads
// the same keys of pi's entry the agent's own calls are made from: a
// chat-template model gets its template's switch turned off, and the keys
// that carry an effort are left out. A model the catalog does not list gets
// none, and the caller's token limit is then the guard.
func (e Entry) ThinkingOff() map[string]any {
	compat, _ := e.Pi["compat"].(map[string]any)
	if compat == nil || compat["thinkingFormat"] != "chat-template" {
		return nil
	}
	kwargs, _ := compat["chatTemplateKwargs"].(map[string]any)
	out := map[string]any{}
	for key, value := range kwargs {
		v, isVar := value.(map[string]any)
		switch {
		case !isVar:
			out[key] = value
		case v["$var"] == "thinking.enabled":
			out[key] = false
		}
	}
	if len(out) == 0 {
		return nil
	}
	return map[string]any{"chat_template_kwargs": out}
}
