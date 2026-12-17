package daemon

import (
	"fmt"
	"net/http"
	"sort"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/recipe"
)

// Models (docs/MODELS.md). A model is a recipe (package recipe);
// it is served as a provider, so starting, stopping and the download's
// progress are the provider routes'. These routes list recipes with their
// state, download a recipe's files before it is a provider (a built-in
// model shows among the providers once its files are coming), and remove
// a recipe or its files.

func (d *Daemon) store() recipe.Store { return recipe.Default(d.layout.ConfigFile()) }

func (d *Daemon) routeModels(w http.ResponseWriter, r *http.Request, rest []string) {
	switch {
	case len(rest) == 0:
		if method(w, r, http.MethodGet) {
			d.handleModelList(w, r)
		}
	case !provider.ValidName(rest[0]):
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such model")
	case len(rest) == 1 && r.Method == http.MethodDelete:
		d.handleModelRemove(w, r, rest[0])
	case len(rest) == 1:
		if method(w, r, http.MethodGet, http.MethodDelete) {
			d.withModel(w, r, rest[0], func(m api.Model, _ *recipe.Recipe, _ provider.Provider, _ []provider.Provider) {
				writeJSON(w, http.StatusOK, m)
			})
		}
	case len(rest) == 2 && rest[1] == "pull":
		if method(w, r, http.MethodPost) {
			d.withModel(w, r, rest[0], func(_ api.Model, _ *recipe.Recipe, p provider.Provider, list []provider.Provider) {
				d.handleDownload(w, r, p, list)
			})
		}
	default:
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
	}
}

// models describes every recipe, with the providers of the host.
func (d *Daemon) modelList(r *http.Request) (api.ModelList, []*recipe.Recipe, []provider.Provider, error) {
	store := d.store()
	recipes, bad, err := store.Load()
	if err != nil {
		return api.ModelList{}, nil, nil, err
	}
	list, err := provider.All(d.layout.ConfigFile())
	if err != nil {
		return api.ModelList{}, nil, nil, err
	}
	ports := store.Ports(recipes)
	out := api.ModelList{MemoryBytes: hostinfo.Read().MemoryBytes, RecipeDir: store.RecipeDir()}
	if len(bad) > 0 {
		out.Invalid = map[string]string{}
		for id, why := range bad {
			out.Invalid[id] = why.Error()
		}
	}
	if _, badRuntimes, err := store.Runtimes().Load(); err == nil && len(badRuntimes) > 0 {
		out.InvalidRuntimes = map[string]string{}
		for name, why := range badRuntimes {
			out.InvalidRuntimes[name] = why.Error()
		}
	}
	for _, rc := range recipes {
		p, found := provider.Find(list, rc.ID)
		if !found || p.Recipe != rc.ID {
			var why string
			p, why = store.Provider(rc, ports[rc.ID])
			p.Problem = why
		}
		described := d.describe(r.Context(), p, list, false)
		out.Models = append(out.Models, api.Model{
			Recipe: rc, Provider: described, Bytes: rc.Bytes(), Memory: rc.MemoryBytes(),
			Verified: store.Verified(rc), Problem: p.Problem,
		})
	}
	out.Runtimes = d.runtimes()
	return out, recipes, list, nil
}

func (d *Daemon) runtimes() []api.Runtime {
	rts := d.store().Runtimes()
	all, err := rts.All()
	if err != nil {
		return nil
	}
	var out []api.Runtime
	for _, rt := range all {
		a := api.Runtime{Name: rt.Name, About: rt.About, Kind: "builtin", Program: rt.Program, Trusted: rts.Trusted(rt), File: rt.File}
		switch {
		case rt.External:
			a.Kind = "external"
		case rt.IsUser():
			a.Kind = "user"
		default:
			for _, v := range rt.Versions {
				a.Versions = append(a.Versions, v.Version)
			}
			a.Installed = rts.InstalledVersions(rt)
			a.InUse = rts.Pinned(rt)
			if len(rt.Versions) > 0 && len(a.Installed) > 0 && a.Installed[0] != rt.Versions[0].Version {
				a.Update = rt.Versions[0].Version
			}
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *Daemon) handleModelList(w http.ResponseWriter, r *http.Request) {
	out, _, _, err := d.modelList(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInvalidConfig, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *Daemon) withModel(w http.ResponseWriter, r *http.Request, id string, fn func(api.Model, *recipe.Recipe, provider.Provider, []provider.Provider)) {
	store := d.store()
	rc, err := store.Find(id)
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
		return
	}
	list, err := provider.All(d.layout.ConfigFile())
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInvalidConfig, err.Error())
		return
	}
	recipes, _, _ := store.Load()
	p, found := provider.Find(list, id)
	if !found {
		var why string
		p, why = store.Provider(rc, store.Ports(recipes)[id])
		p.Problem = why
		list = append(list, p)
	}
	described := d.describe(r.Context(), p, list, true)
	fn(api.Model{Recipe: rc, Provider: described, Bytes: rc.Bytes(), Memory: rc.MemoryBytes(), Verified: store.Verified(rc), Problem: p.Problem}, rc, p, list)
}

func (d *Daemon) handleModelRemove(w http.ResponseWriter, r *http.Request, id string) {
	d.withModel(w, r, id, func(_ api.Model, rc *recipe.Recipe, p provider.Provider, _ []provider.Provider) {
		if d.models.Running(p.Name) {
			writeError(w, http.StatusConflict, api.CodeProviderRunning, "the model is being served; stop it first with: groundstop model stop "+id)
			return
		}
		if d.models.DownloadStatus(p.Name).Running {
			writeError(w, http.StatusConflict, api.CodeProviderRunning, "the model is being downloaded; stop that first with: groundstop model pull "+id+" --cancel")
			return
		}
		store := d.store()
		out := map[string]any{"id": id}
		if r.URL.Query().Get("files") == "true" {
			recipes, _, _ := store.Load()
			freed, err := store.RemoveFiles(rc, recipes)
			if err != nil {
				writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
				return
			}
			out["freed_bytes"] = freed
			d.log.Info("model files removed", "model", id, "freed", freed)
		}
		if rc.Source != "builtin" {
			if err := store.Remove(id); err != nil {
				writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
				return
			}
			out["removed"] = true
			d.log.Info("model recipe removed", "model", id)
		}
		writeJSON(w, http.StatusOK, out)
	})
}

// admit checks that a model fits in memory beside the model servers that
// run, and with switchOver stops the ones started longest ago until it
// does. It returns false after writing the error.
func (d *Daemon) admit(w http.ResponseWriter, r *http.Request, p provider.Provider, list []provider.Provider, switchOver bool) bool {
	if p.MemoryBytes <= 0 {
		return true
	}
	total := hostinfo.Read().MemoryBytes
	if total <= 0 {
		return true
	}
	budget := total * 85 / 100
	type run struct {
		name    string
		bytes   int64
		started string
	}
	var running []run
	var used int64
	for _, o := range list {
		if o.Name == p.Name || o.Remote || !d.models.Running(o.Name) {
			continue
		}
		st := d.models.Status(r.Context(), server(o))
		running = append(running, run{o.Name, o.MemoryBytes, st.Started})
		used += o.MemoryBytes
	}
	if p.MemoryBytes > budget {
		writeError(w, http.StatusConflict, api.CodeNotEnoughMemory, fmt.Sprintf(
			"%s needs about %s of memory and this computer has %s (Groundstop keeps 15%% for the system); give it a smaller context or fewer lanes in its recipe",
			p.Name, gigabytes(p.MemoryBytes), gigabytes(total)))
		return false
	}
	if used+p.MemoryBytes <= budget {
		return true
	}
	if !switchOver {
		names := ""
		for i, o := range running {
			if i > 0 {
				names += ", "
			}
			names += o.name
		}
		writeError(w, http.StatusConflict, api.CodeNotEnoughMemory, fmt.Sprintf(
			"%s needs about %s and %s already hold %s of the %s Groundstop uses; start it with --switch to stop what it needs, or stop one first",
			p.Name, gigabytes(p.MemoryBytes), names, gigabytes(used), gigabytes(budget)))
		return false
	}
	sort.Slice(running, func(i, j int) bool { return running[i].started < running[j].started })
	for _, o := range running {
		if used+p.MemoryBytes <= budget {
			break
		}
		if _, err := d.models.Stop(o.name); err != nil {
			writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
			return false
		}
		d.log.Info("model server stopped to make room", "provider", o.name, "for", p.Name)
		used -= o.bytes
	}
	return true
}
