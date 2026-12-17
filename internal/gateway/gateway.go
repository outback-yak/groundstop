// Package gateway decides what a guest may reach (SPEC sections 7 and 8).
//
// Every HTTP request a guest makes is put to a Policy before it leaves the
// host. The policy knows one special name, the model's: a request to it is
// a model call, is checked as one, and is sent to the provider on the host.
// The guest never learns the provider's address. Everything else is decided
// by the sandbox's network mode: sealed (nothing), gated (the hosts the
// sandbox file lists, and the package registries when that option is on) or
// open (any public host). In every mode the host's own services and private
// networks stay out of reach.
//
// The package only decides. Carrying the request is the driver's job.
package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/outback-yak/groundstop/internal/sandboxfile"
)

// Rule is one rule of a gated sandbox (SPEC 7.1), as a sandbox file gives it.
type Rule = sandboxfile.Rule

// Network modes (SPEC 7).
const (
	Sealed = "sealed"
	Gated  = "gated"
	Open   = "open"
)

// Policy is one sandbox's network policy.
type Policy struct {
	// Mode is "sealed", "gated" or "open".
	Mode string
	// Allow lists the hosts a gated sandbox may reach: "example.com", or
	// "*.example.com" for every name under it.
	Allow []string
	// Rules narrow hosts of Allow to ports, methods and paths, and say
	// whether a WebSocket may be opened (SPEC 7.1). A rule applies to the
	// entry of Allow that is spelled as its Host; a host of Allow with no
	// rule gets the defaults: ports 80 and 443, any method, any path, no
	// WebSocket.
	Rules []Rule
	// Registries lets a gated sandbox download from the package registries
	// in RegistryHosts (SPEC 7.2).
	Registries bool
	// ModelHost is the name the guest calls the model by.
	ModelHost string
	// Upstream is the provider's address on the host, such as
	// "http://127.0.0.1:8080". Empty means the sandbox has no model.
	Upstream string
}

// Verdict is the policy's answer to one request.
type Verdict struct {
	Allow bool
	// Model says that the request is a model call. URL is then where it
	// goes instead, and its body must pass CheckModelBody.
	Model bool
	URL   string
	// Reason says why a request was refused, in words made here. It never
	// holds the guest's words, so it can be recorded as the host's.
	Reason string
}

// modelCalls are the only requests the model's name answers: the chat call
// and the model list (SPEC 8).
var modelCalls = map[string]bool{"POST /v1/chat/completions": true, "GET /v1/models": true}

// Decide puts one request to the policy. websocket says that the request
// asks to become a WebSocket.
func (p Policy) Decide(method, rawURL string, websocket bool) Verdict {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return Verdict{Reason: "the request's address cannot be read"}
	}
	host := normalName(u.Hostname())

	if host == normalName(p.ModelHost) {
		switch {
		case p.Upstream == "":
			return Verdict{Model: true, Reason: "this sandbox has no model provider"}
		case websocket, !modelCalls[strings.ToUpper(method)+" "+u.Path]:
			return Verdict{Model: true, Reason: "the model answers only POST /v1/chat/completions and GET /v1/models"}
		}
		target := strings.TrimRight(p.Upstream, "/") + u.Path
		if u.RawQuery != "" {
			target += "?" + u.RawQuery
		}
		return Verdict{Allow: true, Model: true, URL: target}
	}
	// The host itself and private networks are never reachable by address,
	// whatever the mode, and neither is the model provider under any name:
	// a model call that skipped the model's name would skip the check of
	// its body. Names that lead to private addresses are stopped by the
	// driver, which resolves them (InternalIP).
	if up, err := url.Parse(p.Upstream); err == nil && up.Hostname() != "" && host == normalName(up.Hostname()) {
		return Verdict{Reason: "the model provider is reached only under the model's name"}
	}
	if internal(host) {
		return Verdict{Reason: "the host computer and private networks are out of reach in every mode"}
	}
	if !publicName(host) {
		return Verdict{Reason: "the request's host is neither a plain ASCII host name nor a public address (names in other scripts are written in punycode)"}
	}
	switch p.Mode {
	case Open:
		return Verdict{Allow: true}
	case Gated:
		registry := IsRegistry(host)
		rules := p.rulesFor(host)
		listed := len(rules) > 0
		// A registry answers downloads only outside open mode, however it
		// was reached: by the option or by a rule (SPEC 7.2). Nothing can be
		// published or uploaded through one.
		if registry && (listed || p.Registries) && method != "GET" && method != "HEAD" {
			return Verdict{Reason: "this host is a package registry, and a gated sandbox may only download from it (GET and HEAD)"}
		}
		// The registries option is a rule with the defaults for each
		// registry: the usual ports, any path, no WebSocket.
		if p.Registries && registry {
			rules = append(rules, Rule{Host: host})
		}
		switch {
		case len(rules) > 0:
			if missing := uncovered(rules, method, u, websocket); missing != "" {
				return Verdict{Reason: "the sandbox is gated, and its rules for this host do not cover " + missing}
			}
			return Verdict{Allow: true}
		case registry:
			return Verdict{Reason: "the sandbox is gated, and this package registry is not open to it: the registries option is off"}
		}
		return Verdict{Reason: "the sandbox is gated, and this host is not on its list"}
	default:
		return Verdict{Reason: "the sandbox is sealed: it reaches the model and nothing else"}
	}
}

// Refusal is the text a refused request gets as its answer. It names the
// mode, so the agent can tell the user what it needs instead of blaming the
// site (SPEC 7).
func Refusal(mode, reason string) string {
	if mode == "" {
		mode = Sealed
	}
	return "Blocked by the sandbox's network policy (mode: " + mode + "): " + reason +
		". This is the sandbox, not the website. Only the user can change the policy; tell them which site you need and why.\n"
}

// rulesFor returns the rules that speak for a host: for each entry of Allow
// that matches it, the rules spelled as that entry, or the default rule.
func (p Policy) rulesFor(host string) []Rule {
	var out []Rule
	for _, entry := range p.Allow {
		if !matches(host, []string{entry}) {
			continue
		}
		found := false
		for _, r := range p.Rules {
			if normalName(r.Host) == normalName(entry) {
				out, found = append(out, r), true
			}
		}
		if !found {
			out = append(out, Rule{Host: entry})
		}
	}
	return out
}

// AllowsWebSockets reports whether any request of the policy may become a
// WebSocket: any in open mode, a rule's in gated mode.
func (p Policy) AllowsWebSockets() bool {
	switch p.Mode {
	case Open:
		return true
	case Gated:
		for _, entry := range p.Allow {
			for _, r := range p.Rules {
				if r.WebSocket && normalName(r.Host) == normalName(entry) {
					return true
				}
			}
		}
	}
	return false
}

// uncovered says what about a request none of the rules covers, in words
// made here, or "" when one rule covers all of it. The rules are those of
// the request's host. A rule must cover the whole request by itself: the
// port of one rule and the path of another do not add up.
func uncovered(rules []Rule, method string, u *url.URL, websocket bool) string {
	port := portOf(u)
	checks := []struct {
		what string
		ok   func(Rule) bool
	}{
		{"this port", func(r Rule) bool { return coversPort(r, port) }},
		{"this method", func(r Rule) bool { return coversMethod(r, method) }},
		{"this path", func(r Rule) bool { return coversPath(r, u) }},
		{"WebSocket connections", func(r Rule) bool { return !websocket || r.WebSocket }},
	}
	for _, check := range checks {
		var left []Rule
		for _, r := range rules {
			if check.ok(r) {
				left = append(left, r)
			}
		}
		if len(left) == 0 {
			return check.what
		}
		rules = left
	}
	return ""
}

// portOf is the port a request goes to: the one it names, or its scheme's.
// 0 means neither is known.
func portOf(u *url.URL) int {
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0
		}
		return n
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
		return 80
	case "https", "wss":
		return 443
	}
	return 0
}

func coversPort(r Rule, port int) bool {
	if len(r.Ports) == 0 {
		return port == 80 || port == 443
	}
	for _, p := range r.Ports {
		if p == port {
			return true
		}
	}
	return false
}

// coversMethod compares a method as written: methods are case-sensitive,
// and a rule holds them in upper case.
func coversMethod(r Rule, method string) bool {
	if len(r.Methods) == 0 {
		return true
	}
	for _, m := range r.Methods {
		if m == method {
			return true
		}
	}
	return false
}

// coversPath reports whether a request's path is one of a rule's prefixes
// or under one, after normalising: "/api" covers /api and /api/users, not
// /apiary, and /api/../admin is /admin. A rule that narrows paths does not
// cover a path with an encoded slash or a backslash in it, which the gateway
// and the server it goes to may read as two different paths.
func coversPath(r Rule, u *url.URL) bool {
	narrowed := false
	for _, prefix := range r.Paths {
		if path.Clean(prefix) != "/" {
			narrowed = true
		}
	}
	if !narrowed {
		return true // no paths, or "/": every path
	}
	raw := strings.ToLower(u.EscapedPath())
	if strings.Contains(raw, "%2f") || strings.Contains(raw, "%5c") || strings.Contains(u.Path, "\\") {
		return false
	}
	got := path.Clean("/" + u.Path)
	for _, prefix := range r.Paths {
		want := path.Clean(prefix)
		if want == "/" || got == want || strings.HasPrefix(got, want+"/") {
			return true
		}
	}
	return false
}

// matches reports whether a host is one of the patterns: the same name, or
// a name under "*.name". "*.example.com" does not match example.com itself.
func matches(host string, patterns []string) bool {
	for _, raw := range patterns {
		pattern := normalName(raw)
		switch {
		case pattern == "" || pattern == "*" || pattern == "*.":
		case strings.HasPrefix(pattern, "*."):
			if strings.HasSuffix(host, pattern[1:]) && len(host) > len(pattern)-1 {
				return true
			}
		case host == pattern:
			return true
		}
	}
	return false
}

// mediaKeys are the fields of a message part that name where media is.
var mediaKeys = map[string]bool{
	"url": true, "image_url": true, "video_url": true, "audio_url": true, "input_image": true,
	"file": true, "file_url": true, "path": true, "uri": true, "src": true, "source": true,
}

// MaxModelBody is the largest model request that is read and checked.
const MaxModelBody = 96 << 20

// CheckModelBody checks the body of a chat call and returns it written out
// again. A model server that can read images will fetch any address a
// request names, from the host, where no sandbox rule applies. So media in
// a message must be inline (a data: URL), which is how agents send images
// anyway; a link is refused.
//
// What is returned is this package's own serialisation of what it checked,
// never the guest's bytes: the model server then reads exactly what was
// checked, and a body that means two things to two parsers means one.
func CheckModelBody(body []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, fmt.Errorf("the request body is not one JSON value")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the request body is not a JSON object")
	}
	if messages, present := obj["messages"]; present {
		list, ok := messages.([]any)
		if !ok {
			return nil, fmt.Errorf("messages is not a list")
		}
		for _, m := range list {
			message, ok := m.(map[string]any)
			if !ok {
				continue
			}
			// A plain string is text. Anything structured is a list of
			// parts, which is where media lives.
			if _, isText := message["content"].(string); isText {
				continue
			}
			if found := remoteReference(message["content"], ""); found != "" {
				if len(found) > 60 {
					found = found[:60]
				}
				return nil, fmt.Errorf("images and other media must be sent inline as data: URLs, not as a link (%s)", found)
			}
		}
	}
	// Which slot of a shared model server a request uses is the host's
	// choice. A guest that picked another sandbox's slot could read or
	// evict what that sandbox left there.
	delete(obj, "id_slot")
	delete(obj, "slot_id")
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return nil, err
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

// remoteReference finds a value that names something other than inline
// data, and returns it, or "".
func remoteReference(v any, key string) string {
	switch v := v.(type) {
	case string:
		if key == "text" {
			return "" // prose may mention any address; nothing is fetched from text
		}
		s := scheme(v)
		if mediaKeys[key] {
			if s == "data" {
				return ""
			}
			return v
		}
		if s != "" && s != "data" {
			return v
		}
	case []any:
		for _, item := range v {
			if found := remoteReference(item, key); found != "" {
				return found
			}
		}
	case map[string]any:
		for k, child := range v {
			if found := remoteReference(child, k); found != "" {
				return found
			}
		}
	}
	return ""
}

// scheme returns the scheme a value starts with, in lower case, or "".
// Leading spaces and control characters are skipped, as a lenient URL
// parser would.
func scheme(s string) string {
	s = strings.TrimLeftFunc(s, func(r rune) bool { return r <= ' ' })
	for i, r := range s {
		switch {
		case r == ':' && i > 0:
			return strings.ToLower(s[:i])
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case i > 0 && (r >= '0' && r <= '9' || r == '+' || r == '.' || r == '-'):
		default:
			return ""
		}
	}
	return ""
}
