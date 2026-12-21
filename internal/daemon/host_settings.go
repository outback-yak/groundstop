package daemon

import (
	"net/http"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// handleHostSettings reads and changes the settings of config.toml that the
// web app offers: GET and PUT /v1/host/settings. A PUT changes only the
// settings it names, each in its own line of the file (hostconfig.SetNamingMode),
// and answers with all of them as they now are.
func (d *Daemon) handleHostSettings(w http.ResponseWriter, r *http.Request) {
	path := d.layout.ConfigFile()
	if r.Method == http.MethodPut {
		var req api.HostSettings
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if !decodeBody(w, r, &req, false) {
			return
		}
		if req.Naming != "" {
			if !hostconfig.ValidNamingMode(req.Naming) {
				writeError(w, http.StatusBadRequest, api.CodeInvalidConfig, `naming must be "model", "task" or "folder"`)
				return
			}
			if err := hostconfig.SetNamingMode(path, req.Naming); err != nil {
				writeError(w, http.StatusConflict, api.CodeInvalidConfig, err.Error())
				return
			}
			d.log.Info("naming mode set", "mode", req.Naming)
		}
		if req.HostAgents != nil {
			if err := hostconfig.SetHostAgents(path, *req.HostAgents); err != nil {
				writeError(w, http.StatusConflict, api.CodeInvalidConfig, err.Error())
				return
			}
			d.log.Warn("agents on this computer itself switched", "allowed", *req.HostAgents)
		}
	}
	cfg, err := hostconfig.Load(path)
	if err != nil {
		writeError(w, http.StatusConflict, api.CodeInvalidConfig, err.Error())
		return
	}
	ha := d.hostAgents(r.Context())
	allowed := cfg.HostAgents.Allowed
	writeJSON(w, http.StatusOK, api.HostSettings{Naming: cfg.Naming.Mode, HostAgents: &allowed, HostAgentsStatus: &ha})
}
