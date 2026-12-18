package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/modelrunner"
	"github.com/outback-yak/groundstop/internal/provider"
)

// Model providers (SPEC section 8). The list is package provider's and the
// model servers are package modelrunner's; this file only puts the two
// behind the API. Like sandboxes, neither is kept in memory: every request
// reads the configuration and asks about the servers again.

func (d *Daemon) routeProviders(w http.ResponseWriter, r *http.Request, rest []string) {
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			d.handleProviderList(w, r)
		case http.MethodPost:
			d.handleProviderAdd(w, r)
		default:
			method(w, r, http.MethodGet, http.MethodPost)
		}
		return
	}
	// The name becomes part of a path on disk, so it is used only if it has
	// the shape of a provider name.
	name := rest[0]
	if !provider.ValidName(name) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such provider")
		return
	}
	switch {
	case len(rest) == 1 && r.Method == http.MethodDelete:
		d.handleProviderRemove(w, r, name)
	case len(rest) == 1:
		if method(w, r, http.MethodGet, http.MethodDelete) {
			d.withProvider(w, r, name, func(p provider.Provider, list []provider.Provider) {
				writeJSON(w, http.StatusOK, d.describe(r.Context(), p, list, true))
			})
		}
	case len(rest) == 2 && rest[1] == "start":
		if method(w, r, http.MethodPost) {
			d.withProvider(w, r, name, func(p provider.Provider, list []provider.Provider) { d.handleProviderStart(w, r, p, list) })
		}
	case len(rest) == 2 && rest[1] == "stop":
		if method(w, r, http.MethodPost) {
			d.withProvider(w, r, name, func(p provider.Provider, list []provider.Provider) { d.handleProviderStop(w, r, p, list) })
		}
	case len(rest) == 2 && rest[1] == "log":
		if method(w, r, http.MethodGet) {
			d.withProvider(w, r, name, func(p provider.Provider, _ []provider.Provider) { d.handleProviderLog(w, r, p) })
		}
	case len(rest) == 2 && rest[1] == "download":
		if method(w, r, http.MethodPost) {
			d.withProvider(w, r, name, func(p provider.Provider, list []provider.Provider) { d.handleDownload(w, r, p, list) })
		}
	case len(rest) == 3 && rest[1] == "download" && rest[2] == "cancel":
		if method(w, r, http.MethodPost) {
			d.withProvider(w, r, name, func(p provider.Provider, list []provider.Provider) { d.handleDownloadCancel(w, r, p, list) })
		}
	default:
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route")
	}
}

// providers reads the host's providers as they are now.
func (d *Daemon) providers(w http.ResponseWriter) ([]provider.Provider, bool) {
	list, err := provider.All(d.layout.ConfigFile())
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInvalidConfig, err.Error())
		return nil, false
	}
	return list, true
}

// withProvider finds a provider by name and hands it to fn, with the list
// it is part of.
func (d *Daemon) withProvider(w http.ResponseWriter, _ *http.Request, name string, fn func(provider.Provider, []provider.Provider)) {
	list, ok := d.providers(w)
	if !ok {
		return
	}
	p, found := provider.Find(list, name)
	if !found {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such provider")
		return
	}
	fn(p, list)
}

// describe joins a provider with what is known about its model server. A
// remote provider is not asked anything: listing providers sends nothing
// off this computer. The list the provider is part of tells whether another
// provider's server holds its address.
func (d *Daemon) describe(ctx context.Context, p provider.Provider, list []provider.Provider, detail bool) api.Provider {
	out := api.Provider{Provider: p, State: api.ProviderRemote}
	if p.Remote {
		return out
	}
	st := d.models.Status(ctx, server(p))
	out.State, out.PID, out.Started = st.State, st.PID, st.Started
	if fi, err := os.Stat(d.models.LogPath(p.Name)); err == nil && fi.Mode().IsRegular() {
		out.Log = d.models.LogPath(p.Name)
	}
	// Several providers may share one address, such as one model in
	// several quantizations, or on several runtimes. What answers there
	// then is one of them, not a stranger.
	if st.State == modelrunner.External {
		if owner := d.owner(p, list); owner != "" {
			out.State, out.ServedBy = modelrunner.Stopped, owner
		}
	}
	// Why a server that was started is not running is in its last lines.
	if detail && out.State == modelrunner.Stopped && out.ServedBy == "" {
		out.LogTail = d.models.Tail(p.Name, 5)
	}
	out.Downloadable = p.Downloadable()
	if len(p.Files) > 0 {
		out.Download = d.downloadState(p)
		out.Installed = out.Download.State == api.DownloadDone
	}
	// Only a server that answers can be asked for its counters, and only
	// one on this computer is ever asked.
	if out.State == modelrunner.Ready || out.State == modelrunner.External {
		out.Metrics = modelrunner.FetchMetrics(ctx, p.BaseURL)
	}
	return out
}

// owner returns the provider whose model server Groundstop runs at p's
// address, when that is another provider, or "".
func (d *Daemon) owner(p provider.Provider, list []provider.Provider) string {
	here := address(p.BaseURL)
	for _, other := range list {
		if other.Name != p.Name && !other.Remote && address(other.BaseURL) == here && d.models.Running(other.Name) {
			return other.Name
		}
	}
	return ""
}

// address is where a base URL is served from: its host and port, with the
// names of this computer made one.
func address(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "::1" {
		host = "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443"}[u.Scheme]
		if port == "" {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

// describeAll describes providers side by side, so one slow model server
// does not hold up the answer by more than its own probe.
func (d *Daemon) describeAll(ctx context.Context, list []provider.Provider) []api.Provider {
	out := make([]api.Provider, len(list))
	var wg sync.WaitGroup
	for i, p := range list {
		wg.Add(1)
		go func(i int, p provider.Provider) {
			defer wg.Done()
			out[i] = d.describe(ctx, p, list, false)
		}(i, p)
	}
	wg.Wait()
	return out
}

func server(p provider.Provider) modelrunner.Server {
	return modelrunner.Server{Name: p.Name, Command: p.Command, URL: p.BaseURL}
}

func (d *Daemon) handleProviderList(w http.ResponseWriter, r *http.Request) {
	list, ok := d.providers(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, api.ProviderList{Providers: d.describeAll(r.Context(), list)})
}

func (d *Daemon) handleProviderAdd(w http.ResponseWriter, r *http.Request) {
	// A provider can name a command the daemon runs on this computer, and
	// where conversations are sent. A session of the web app is a cookie in
	// a browser, which is less than a terminal of the user: a provider is
	// added there and nowhere else.
	if r.Header.Get(api.HeaderVia) != "" {
		writeError(w, http.StatusForbidden, api.CodeCommandLineOnly, "a provider is added on the command line, not through the web app: groundstop provider add")
		return
	}
	var p provider.Provider
	if !decodeBody(w, r, &p, false) {
		return
	}
	if p.Kind == "" {
		p.Kind = provider.KindOpenAIChat
	}
	switch err := provider.Add(d.layout.ConfigFile(), p); {
	case errors.Is(err, provider.ErrExists):
		writeError(w, http.StatusConflict, api.CodeProviderExists, "a provider named "+p.Name+" exists already")
	case err != nil:
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
	default:
		d.log.Info("provider added", "provider", p.Name, "remote", p.Remote)
		list, _ := provider.All(d.layout.ConfigFile())
		writeJSON(w, http.StatusCreated, d.describe(r.Context(), p, list, false))
	}
}

func (d *Daemon) handleProviderRemove(w http.ResponseWriter, r *http.Request, name string) {
	d.withProvider(w, r, name, func(p provider.Provider, _ []provider.Provider) {
		// A model server Groundstop started is stopped first, by the user:
		// removing its provider would leave it running with nothing to stop it.
		if d.models.Running(p.Name) {
			writeError(w, http.StatusConflict, api.CodeProviderRunning, "the provider's model server is running; stop it first with: groundstop provider stop "+name)
			return
		}
		if d.models.DownloadStatus(name).Running {
			writeError(w, http.StatusConflict, api.CodeProviderRunning, "the provider's model is being downloaded; stop that first with: groundstop provider download "+name+" --cancel")
			return
		}
		if err := provider.Remove(d.layout.ConfigFile(), name); err != nil {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
			return
		}
		d.log.Info("provider removed", "provider", name)
		writeJSON(w, http.StatusOK, api.Removed{ID: name, Removed: true})
	})
}

// switchPatience is how long a switch waits for the address to be free
// after stopping the provider that held it.
const switchPatience = 15 * time.Second

func (d *Daemon) handleProviderStart(w http.ResponseWriter, r *http.Request, p provider.Provider, list []provider.Provider) {
	if p.Problem != "" {
		writeError(w, http.StatusConflict, api.CodeNotStartable, "the model "+p.Name+" cannot be started: "+p.Problem)
		return
	}
	if !p.Startable() {
		why := "it has no command, so Groundstop cannot start it"
		if p.Remote {
			why = "it is a remote provider; there is nothing to start on this computer"
		}
		writeError(w, http.StatusConflict, api.CodeNotStartable, "the provider "+p.Name+" cannot be started: "+why)
		return
	}
	// A server started without its model only fails, later and less
	// clearly than this.
	if len(p.Files) > 0 {
		if dl := d.downloadState(p); dl.State != api.DownloadDone {
			how := "put them in place and try again"
			if p.Recipe != "" {
				how = "download them with: groundstop model pull " + p.Recipe
			} else if p.Downloadable() {
				how = "download them with: groundstop provider download " + p.Name
			}
			writeError(w, http.StatusConflict, api.CodeNotStartable, "the model files of "+p.Name+" are not all there yet; "+how)
			return
		}
	}
	// Another provider's server at this address is stopped first, but
	// only when the caller asks for the switch: sandboxes may be using it.
	if owner := d.owner(p, list); owner != "" {
		if r.URL.Query().Get("switch") != "true" {
			writeError(w, http.StatusConflict, api.CodeAddressInUse, fmt.Sprintf(
				"the model server of %s runs at %s; switch to %s with: groundstop provider start %s --switch (that stops %s), or stop it first with: groundstop provider stop %s",
				owner, address(p.BaseURL), p.Name, p.Name, owner, owner))
			return
		}
		if _, err := d.models.Stop(owner); err != nil {
			writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
			return
		}
		d.log.Info("model server stopped for a switch", "provider", owner, "to", p.Name)
		// The server's own lock is gone, but what it started may hold the
		// port a moment longer; a start now would only find it there.
		deadline := time.Now().Add(switchPatience)
		for modelrunner.Answers(r.Context(), p.BaseURL) {
			if time.Now().After(deadline) {
				writeError(w, http.StatusConflict, api.CodeAddressInUse, fmt.Sprintf(
					"stopped the model server of %s, but something still answers at %s; see: groundstop provider ls", owner, address(p.BaseURL)))
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if !d.admit(w, r, p, list, r.URL.Query().Get("switch") == "true") {
		return
	}
	st, err := d.models.Start(r.Context(), server(p))
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	if st.State == modelrunner.Starting {
		d.log.Info("model server started", "provider", p.Name, "pid", st.PID)
	}
	// With the detail: a server that fails at once may have stopped by now,
	// and then this answer is the one that says why.
	writeJSON(w, http.StatusOK, d.describe(r.Context(), p, list, true))
}

// maxLogRead is the most of a server's output one answer carries.
const maxLogRead = 1 << 20

func (d *Daemon) handleProviderLog(w http.ResponseWriter, r *http.Request, p provider.Provider) {
	if p.Remote {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "a remote provider has no model server on this computer, and no log")
		return
	}
	q := r.URL.Query()
	after, max := int64(-1), int64(64<<10)
	for _, v := range []struct {
		key  string
		into *int64
	}{{"after", &after}, {"max", &max}} {
		if s := q.Get(v.key); s != "" {
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil || n < 0 {
				writeError(w, http.StatusBadRequest, api.CodeBadRequest, v.key+" must be a whole number of bytes")
				return
			}
			*v.into = n
		}
	}
	if max < 1 || max > maxLogRead {
		max = maxLogRead
	}
	chunk, err := d.models.ReadLog(p.Name, after, max)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "Groundstop has not started the model server of "+p.Name+", so it has no log; a server started another way writes its output wherever it was started")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, api.ProviderLog{
		Path: d.models.LogPath(p.Name), Text: chunk.Text, From: chunk.From, To: chunk.To, Size: chunk.Size,
		Running: d.models.Running(p.Name),
	})
}

func (d *Daemon) handleProviderStop(w http.ResponseWriter, r *http.Request, p provider.Provider, list []provider.Provider) {
	stopped, err := d.models.Stop(p.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	if stopped {
		d.log.Info("model server stopped", "provider", p.Name)
	}
	writeJSON(w, http.StatusOK, d.describe(r.Context(), p, list, false))
}
