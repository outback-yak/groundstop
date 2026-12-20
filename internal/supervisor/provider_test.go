package supervisor

import (
	"context"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/provider"
)

// A sandbox uses the provider its file names; else the only local one;
// else, of several, the one whose model server Groundstop runs; else the
// default of config.toml.
func TestChooseProvider(t *testing.T) {
	local := func(name string) provider.Provider {
		return provider.Provider{Name: name, Kind: provider.KindOpenAIChat, BaseURL: "http://127.0.0.1:8080", Model: "m"}
	}
	def := func(name string) provider.Provider {
		p := local(name)
		p.Default = true
		return p
	}
	hosted := provider.Provider{Name: "hosted", Kind: provider.KindOpenAIChat, BaseURL: "https://api.example.com", Remote: true}
	runs := func(names ...string) func(string) bool {
		return func(name string) bool {
			for _, n := range names {
				if n == name {
					return true
				}
			}
			return false
		}
	}
	for _, tc := range []struct {
		about   string
		list    []provider.Provider
		named   string
		running func(string) bool
		want    string // a provider's name, or a piece of the reason
	}{
		{"named", []provider.Provider{local("a"), local("b")}, "b", runs("a"), "b"},
		{"named but unknown", []provider.Provider{local("a")}, "c", runs(), `no model provider named "c"`},
		{"the only local one, stopped", []provider.Provider{local("a"), hosted}, "", runs(), "a"},
		{"the one that runs", []provider.Provider{local("a"), local("b"), local("c")}, "", runs("b"), "b"},
		{"several, none runs", []provider.Provider{local("a"), local("b")}, "", runs(), "runs none of them"},
		{"several run", []provider.Provider{local("a"), local("b")}, "", runs("a", "b"), "a and b"},
		{"only remote", []provider.Provider{hosted}, "", runs(), "no local model provider"},
		{"none runs: the default", []provider.Provider{local("a"), def("b")}, "", runs(), "b"},
		{"one runs: it, not the default", []provider.Provider{local("a"), def("b")}, "", runs("a"), "a"},
		{"several run: the default", []provider.Provider{local("a"), def("b"), local("c")}, "", runs("a", "b"), "b"},
		{"several run, not the default", []provider.Provider{local("a"), def("b"), local("c")}, "", runs("a", "c"), "a and c"},
		{"named beats the default", []provider.Provider{local("a"), def("b")}, "a", runs("b"), "a"},
	} {
		p, why := chooseProvider(tc.list, tc.named, tc.running)
		got := why
		if p != nil {
			got = p.Name
		}
		if (p != nil && got != tc.want) || (p == nil && !strings.Contains(why, tc.want)) {
			t.Errorf("%s: got %q, want %q", tc.about, got, tc.want)
		}
	}
}

// A server the user runs, such as Ollama, is never started by Groundstop, so
// it counts as running while it answers. Without that, a computer with the
// built-in models and Ollama gave every sandbox the default model, which was
// not even downloaded, and Ollama could not be "started" to win.
func TestServingCountsServersTheUserRuns(t *testing.T) {
	up := map[string]bool{"http://127.0.0.1:11434": true, "http://127.0.0.1:9000": true}
	was := answers
	answers = func(_ context.Context, url string) bool { return up[url] }
	defer func() { answers = was }()

	ollama := provider.Provider{Name: "ollama", Kind: provider.KindOpenAIChat, BaseURL: "http://127.0.0.1:11434", Model: "qwen4:35b"}
	asleep := provider.Provider{Name: "asleep", Kind: provider.KindOpenAIChat, BaseURL: "http://127.0.0.1:7000", Model: "m"}
	recipe := provider.Provider{Name: "qwen4s", Kind: provider.KindOpenAIChat, Recipe: "qwen4s", BaseURL: "http://127.0.0.1:9000", Model: "m", Default: true}
	managed := provider.Provider{Name: "managed", Kind: provider.KindOpenAIChat, BaseURL: "http://127.0.0.1:11434", Model: "m", Command: []string{"/bin/server"}}
	list := []provider.Provider{ollama, asleep, recipe, managed}
	none := func(string) bool { return false }
	serving := Serving(list, none)
	for name, want := range map[string]bool{
		"ollama":  true,  // answers, and Groundstop cannot start it
		"asleep":  false, // does not answer
		"qwen4s":  false, // a recipe's model counts only when Groundstop runs it
		"managed": false, // Groundstop starts it, so it counts only when it does
		"missing": false,
	} {
		if got := serving(name); got != want {
			t.Errorf("Serving(%s) = %v, want %v", name, got, want)
		}
	}
	if !Serving(list, func(n string) bool { return n == "qwen4s" })("qwen4s") {
		t.Error("a model Groundstop runs does not count")
	}

	// The default is not running, Ollama answers: the sandbox gets Ollama.
	p, why := chooseProvider(list, "", serving)
	if p == nil || p.Name != "ollama" {
		t.Fatalf("chose %v (%s), want ollama", p, why)
	}
	// Ollama stops answering: the default again.
	up["http://127.0.0.1:11434"] = false
	if p, why := chooseProvider(list, "", Serving(list, none)); p == nil || p.Name != "qwen4s" {
		t.Fatalf("chose %v (%s), want the default qwen4s", p, why)
	}
}
