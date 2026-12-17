package sandboxfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// WideningField is one field of a sandbox file that gives the agent more
// than the sealed default, and so needs the user's acceptance (SPEC 4.1).
type WideningField struct {
	Field string `json:"field"`
	Value string `json:"value"`
	// Why says in plain words what accepting the field allows.
	Why string `json:"why"`
}

// Providers answers the one question about a provider that a sandbox file
// depends on. Providers are host configuration; this is the seam where that
// configuration plugs in.
type Providers interface {
	// Remote reports whether the named provider sends the conversation off
	// this computer. known is false when the host has no such provider.
	Remote(name string) (remote, known bool)
}

// NoProviders is the provider configuration of a host that has none yet.
// Every named provider is unknown to it.
type NoProviders struct{}

// Remote implements Providers.
func (NoProviders) Remote(string) (bool, bool) { return false, false }

// Widening returns the fields of a resolved sandbox file that widen access,
// in a fixed order. An empty result means the file needs no acceptance.
func (l *Loaded) Widening(providers Providers) []WideningField {
	f := &l.File
	var out []WideningField
	if l.SourceOutside() {
		out = append(out, WideningField{
			Field: "workspace.source", Value: f.Workspace.Source,
			Why: "the agent gets a folder outside the one that holds the sandbox file",
		})
	}
	if f.Workspace.Mode == ModeMount {
		out = append(out, WideningField{
			Field: "workspace.mode", Value: f.Workspace.Mode,
			Why: "the folder is shared live: the agent's changes land without review",
		})
	}
	if f.Workspace.Apply == ApplyAuto {
		out = append(out, WideningField{
			Field: "workspace.apply", Value: f.Workspace.Apply,
			Why: "ordinary files the agent changes are written to the folder without asking",
		})
	}
	switch f.Network.Mode {
	case NetOpen:
		out = append(out, WideningField{
			Field: "network.mode", Value: f.Network.Mode,
			Why: "the agent can reach any public host, and send anything in the workspace there",
		})
	case NetGated:
		out = append(out, WideningField{
			Field: "network.mode", Value: f.Network.Mode,
			Why: "the agent can reach the hosts in the rules below",
		})
		if f.Network.Registries {
			out = append(out, WideningField{Field: "network.registries", Value: "true", Why: registriesWhy()})
		}
		for i, r := range f.Network.Allow {
			out = append(out, WideningField{
				Field: fmt.Sprintf("network.allow[%d]", i), Value: r.String(),
				Why: "requests that match this rule leave the sandbox",
			})
		}
	}
	if f.Model.Provider != "" {
		remote, known := providers.Remote(f.Model.Provider)
		switch {
		case !known:
			out = append(out, WideningField{
				Field: "model.provider", Value: f.Model.Provider,
				Why: "this host does not know the provider, so it is treated as remote: the conversation may leave this computer",
			})
		case remote:
			out = append(out, WideningField{
				Field: "model.provider", Value: f.Model.Provider,
				Why: "the provider is remote: the conversation leaves this computer",
			})
		}
	}
	return out
}

// String shows a rule on one line.
func (r Rule) String() string {
	methods := "any method"
	if len(r.Methods) > 0 {
		methods = strings.Join(r.Methods, ",")
	}
	ports := make([]string, len(r.Ports))
	for i, p := range r.Ports {
		ports[i] = fmt.Sprint(p)
	}
	s := fmt.Sprintf("%s ports %s, %s, paths %s", r.Host, strings.Join(ports, ","), methods, strings.Join(r.Paths, ","))
	if r.WebSocket {
		s += ", websocket"
	}
	return s
}

// hashFormat names the encoding below. v1 had no network_registries; a hash
// accepted under v1 never matches a v2 hash, so such a file is asked again.
const hashFormat = "groundstop-accept-v2"

// hashInput is everything the acceptance hash covers: the value of every
// field that can widen access, and the resolved source path. The field order
// is fixed by this struct, which makes the encoding canonical.
type hashInput struct {
	Format            string `json:"format"`
	Source            string `json:"source"`
	SourceOutside     bool   `json:"source_outside"`
	WorkspaceMode     string `json:"workspace_mode"`
	WorkspaceApply    string `json:"workspace_apply"`
	NetworkMode       string `json:"network_mode"`
	NetworkRegistries bool   `json:"network_registries"`
	NetworkAllow      []Rule `json:"network_allow"`
	ModelProvider     string `json:"model_provider"`
	ProviderRemote    bool   `json:"provider_remote"`
	ProviderKnown     bool   `json:"provider_known"`
}

// Hash returns the hash the user accepts: SHA-256, in hex, over the widening
// fields and the resolved source path. Any change to one of them changes the
// hash. Call it after Resolve.
func (l *Loaded) Hash(providers Providers) string {
	f := &l.File
	in := hashInput{
		Format:            hashFormat,
		Source:            f.Workspace.Source,
		SourceOutside:     l.SourceOutside(),
		WorkspaceMode:     f.Workspace.Mode,
		WorkspaceApply:    f.Workspace.Apply,
		NetworkMode:       f.Network.Mode,
		NetworkRegistries: f.Network.Registries,
		NetworkAllow:      f.Network.Allow,
		ModelProvider:     f.Model.Provider,
	}
	if in.NetworkAllow == nil {
		in.NetworkAllow = []Rule{}
	}
	if f.Model.Provider != "" {
		in.ProviderRemote, in.ProviderKnown = providers.Remote(f.Model.Provider)
	}
	b, err := json.Marshal(in)
	if err != nil {
		panic(err) // a struct of strings, numbers and booleans always encodes
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
