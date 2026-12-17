package supervisor

import (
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
