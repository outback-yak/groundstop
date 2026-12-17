package api

import "github.com/outback-yak/groundstop/internal/sandboxfile"

// The network of a sandbox: its policy, its counts and its record of
// requests (docs/API.md, "The network").

// NetworkRequest changes a sandbox's network policy: POST network. A field
// left out keeps its value. Allow replaces the whole list.
type NetworkRequest struct {
	Mode       *string   `json:"mode,omitempty"`
	Allow      *[]string `json:"allow,omitempty"`
	Registries *bool     `json:"registries,omitempty"`
}

// Network is a sandbox's policy and counts: GET network.
type Network struct {
	Mode  string   `json:"mode"`
	Allow []string `json:"allow"`
	// Rules are the sandbox file's rules for hosts of Allow: the ports,
	// methods and paths a host is narrowed to. A host without one has the
	// defaults (ports 80 and 443, any method, any path, no WebSocket).
	Rules      []sandboxfile.Rule `json:"rules"`
	Registries bool               `json:"registries"`
	Reached    int64              `json:"reached"`
	Blocked    int64              `json:"blocked"`
	ModelCalls int64              `json:"model_calls"`
	// Hosts counts requests per host, busiest first, at most 100. A host
	// is the guest's word.
	Hosts []HostCount `json:"hosts"`
	// RegistryHosts is the fixed list the registries option opens.
	RegistryHosts []string `json:"registry_hosts"`
}

// HostCount is what one host was asked for.
type HostCount struct {
	Host    string `json:"host"`
	Reached int64  `json:"reached"`
	Blocked int64  `json:"blocked"`
}

// NetRequest is one entry of the network record. Method, URL and Host are
// the guest's words; the rest is the host's.
type NetRequest struct {
	Seq      uint64 `json:"seq"`
	T        string `json:"t"`
	Decision string `json:"decision"`
	Model    bool   `json:"model"`
	Reason   string `json:"reason,omitempty"`
	Method   string `json:"method"`
	URL      string `json:"url"`
	Host     string `json:"host"`
}

// NetRequests is one page of the network record, newest first: GET
// requests. NextBefore is the cursor of the next page, nil on the last.
// Complete is false once the event log has rotated away the oldest records.
type NetRequests struct {
	Requests   []NetRequest `json:"requests"`
	NextBefore *uint64      `json:"next_before"`
	Complete   bool         `json:"complete"`
}
