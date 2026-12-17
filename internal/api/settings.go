package api

// HostSettings are the settings of config.toml that the web app offers
// (GET and PUT /v1/host/settings). In a PUT, a field left empty is not
// changed.
type HostSettings struct {
	// Naming is the [naming] mode (SPEC 8.1): "model", "task" or "folder".
	Naming string `json:"naming"`
}
