package api

// HostSettings are the settings of config.toml that the web app offers
// (GET and PUT /v1/host/settings). In a PUT, a field left empty is not
// changed.
type HostSettings struct {
	// Naming is the [naming] mode (SPEC 8.1): "model", "task" or "folder".
	Naming string `json:"naming"`
	// HostAgents is the [host_agents] setting (SPEC 14.1): whether a
	// sandbox may run its agent on this computer itself. In a PUT, nil
	// leaves it as it is. A GET always fills it in, with HostAgentsStatus.
	HostAgents       *bool       `json:"host_agents,omitempty"`
	HostAgentsStatus *HostAgents `json:"host_agents_status,omitempty"`
}
