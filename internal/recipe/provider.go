package recipe

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"

	"github.com/outback-yak/groundstop/internal/hostconfig"
	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// Ports of recipes that do not name one are taken from this range and
// kept in <state>/recipes/ports.json, so a model keeps its address.
const (
	PortFirst = 8180
	PortLast  = 8299
)

var portMu sync.Mutex

// Ports assigns every recipe without a port one of its own, the same
// each time.
func (s Store) Ports(list []*Recipe) map[string]int {
	portMu.Lock()
	defer portMu.Unlock()
	path := filepath.Join(s.RecipeDir(), "ports.json")
	saved := map[string]int{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &saved)
	}
	taken := map[int]string{}
	out := map[string]int{}
	for _, r := range list {
		if r.Port != 0 {
			out[r.ID] = r.Port
			taken[r.Port] = r.ID
		}
	}
	ids := make([]string, 0, len(list))
	for _, r := range list {
		if r.Port == 0 && r.URL == "" {
			ids = append(ids, r.ID)
		}
	}
	sort.Strings(ids)
	changed := false
	for _, id := range ids {
		if p, ok := saved[id]; ok && p >= PortFirst && p <= PortLast && taken[p] == "" {
			out[id], taken[p] = p, id
		}
	}
	for _, id := range ids {
		if _, ok := out[id]; ok {
			continue
		}
		h := fnv.New32a()
		h.Write([]byte(id))
		span := PortLast - PortFirst + 1
		p := PortFirst + int(h.Sum32()%uint32(span))
		for i := 0; i < span && taken[p] != ""; i++ {
			p = PortFirst + (p-PortFirst+1)%span
		}
		out[id], taken[p] = p, id
		saved[id] = p
		changed = true
	}
	if changed {
		if os.MkdirAll(s.RecipeDir(), 0o700) == nil {
			if b, err := json.MarshalIndent(saved, "", "  "); err == nil {
				_ = os.WriteFile(path, append(b, '\n'), 0o600)
			}
		}
	}
	return out
}

// Self is the program that downloads a recipe's files ("groundstop model
// pull --here"). It is the running binary.
var Self = func() string {
	p, err := os.Executable()
	if err != nil {
		return "groundstop"
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// Provider turns a recipe into a provider: its command, its files and its
// download come from the recipe and its runtime, never typed by hand. A
// recipe whose runtime is missing or not trusted still becomes a provider,
// without a command, and why is returned.
func (s Store) Provider(r *Recipe, port int) (provider.Provider, string) {
	p := provider.Provider{
		Name: r.ID, Kind: provider.KindOpenAIChat, Label: r.Label, Note: r.Note,
		Model: r.Model, Recipe: r.ID,
	}
	rts := s.Runtimes()
	rt, err := rts.Find(r.Runtime)
	if err != nil {
		return p, err.Error()
	}
	if rt.External {
		// "remote" decides whether a sandbox may use the provider without
		// the user's acceptance, so it is local only when the address was
		// read and is this computer's. One that cannot be read is remote,
		// and cannot be used.
		p.BaseURL = r.URL
		local, err := provider.OnThisComputer(r.URL)
		p.Remote = err != nil || !local
		if err != nil {
			return p, "url: " + err.Error()
		}
		return p, ""
	}
	p.BaseURL = "http://127.0.0.1:" + strconv.Itoa(port)
	for _, f := range r.Files {
		p.Files = append(p.Files, s.FilePath(f))
	}
	p.DownloadBytes = r.Bytes()
	p.MemoryBytes = r.MemoryBytes()
	p.Download = []string{Self(), "model", "pull", r.ID, "--here"}
	version := rts.Want(rt)
	if engine := rts.EnginePath(rt, version); engine != "" {
		p.Files = append(p.Files, engine)
	}
	if !rts.Trusted(rt) {
		return p, fmt.Sprintf("the runtime %s is a program of yours that you have not trusted yet; see: groundstop runtime trust %s", rt.Name, rt.Name)
	}
	argv, err := rt.Build(BuildInput{Root: rts.Root(rt, version), Recipe: r, Port: port, Weights: s.FilePath})
	if err != nil {
		return p, err.Error()
	}
	p.Command = argv
	if !rt.IsUser() && !rts.Installed(rt, version) {
		return p, fmt.Sprintf("its runtime %s %s is not installed; groundstop model pull %s installs it, or: groundstop runtime install %s", rt.Name, version, r.ID, rt.Name)
	}
	return p, ""
}

// Providers returns the providers of the host: the ones config.toml names
// and one for every recipe that is installed or being downloaded, a user's
// own, or named by a provider of config.toml ("recipe = ..."); a built-in
// recipe none of whose files are here yet is not listed. A provider
// of config.toml with a recipe's id replaces that recipe's provider.
func Providers(configPath string, store Store) ([]provider.Provider, error) {
	list, err := provider.Load(configPath)
	if err != nil {
		return nil, err
	}
	recipes, _, err := store.Load()
	if err != nil {
		// A broken runtime file must not hide the providers of config.toml.
		return list, nil
	}
	ports := store.Ports(recipes)
	byID := map[string]*Recipe{}
	for _, r := range recipes {
		byID[r.ID] = r
	}
	named := map[string]bool{}
	for i, p := range list {
		named[p.Name] = true
		if p.Recipe == "" {
			continue
		}
		r, ok := byID[p.Recipe]
		if !ok {
			return nil, fmt.Errorf("providers.%s: there is no model %q; see: groundstop model ls", p.Name, p.Recipe)
		}
		derived, problem := store.Provider(r, ports[r.ID])
		derived.Problem = problem
		derived.Name = p.Name
		if p.Label != "" {
			derived.Label = p.Label
		}
		if p.Note != "" {
			derived.Note = p.Note
		}
		if p.BaseURL != "" && p.BaseURL != derived.BaseURL {
			// The user moved it to another address.
			derived.BaseURL = p.BaseURL
		}
		list[i] = derived
	}
	for _, r := range recipes {
		if named[r.ID] {
			continue
		}
		if r.Source == "builtin" && !store.present(r) {
			continue
		}
		p, problem := store.Provider(r, ports[r.ID])
		p.Problem = problem
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// present reports whether any file of a recipe is on disk, whole or in
// part: a built-in model shows among the providers once it is being
// downloaded.
func (s Store) present(r *Recipe) bool {
	for _, f := range r.Files {
		p := s.FilePath(f)
		for _, c := range []string{p, p + ".part"} {
			if _, err := os.Stat(c); err == nil {
				return true
			}
		}
	}
	return false
}

// Installed reports whether every file of a recipe is on disk at its size.
func (s Store) Installed(r *Recipe) bool {
	for _, f := range r.Files {
		fi, err := os.Stat(s.FilePath(f))
		if err != nil || fi.Size() != f.Size {
			return false
		}
	}
	return true
}

// Default is the store of this computer: <state> from the configuration's
// folder, <data> from package hostconfig.
func Default(configPath string) Store {
	return Store{State: filepath.Dir(configPath), Data: hostconfig.DataDir()}
}

// LoadProviders is Providers with the default store.
func LoadProviders(configPath string) ([]provider.Provider, error) {
	return Providers(configPath, Default(configPath))
}

// Install makes recipes part of Groundstop: provider.All lists their
// providers, and modelcatalog.Lookup answers for models whose recipes
// describe them. Every command calls it first (package cli).
func Install() {
	provider.Source = LoadProviders
	modelcatalog.Extra = func(id string) (modelcatalog.Entry, bool) {
		layout, err := statedir.Resolve()
		if err != nil {
			return modelcatalog.Entry{}, false
		}
		recipes, _, err := Default(layout.ConfigFile()).Load()
		if err != nil {
			return modelcatalog.Entry{}, false
		}
		for _, r := range recipes {
			if r.Model == id && len(r.Agent) > 0 {
				if e, err := r.AgentEntry(); err == nil {
					return e, true
				}
			}
		}
		return modelcatalog.Entry{}, false
	}
}
