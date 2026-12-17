// Package sandboxfile parses and checks the sandbox file (SPEC section 4).
//
// A sandbox file is untrusted input (threat model boundary B7): it usually
// sits in a project that may come from someone else. This package therefore
// refuses anything it does not understand, and package-level function
// Widening lists the fields that take effect only after the user accepts
// them (SPEC 4.1).
package sandboxfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/outback-yak/groundstop/internal/version"
)

// DefaultName is the conventional name of a sandbox file in a project folder.
const DefaultName = "groundstop.toml"

// MaxBytes is the largest sandbox file that is read.
const MaxBytes = 1 << 20

// Values of the enumerated fields.
const (
	ModeSnapshot = "snapshot"
	ModeMount    = "mount"

	ApplyManual = "manual"
	ApplyAuto   = "auto"

	NetSealed = "sealed"
	NetGated  = "gated"
	NetOpen   = "open"
)

// File is a sandbox file. After Resolve every field holds a value: either
// the one written in the file or its default. The same structure, as JSON,
// is what the API accepts and what spec.json stores.
type File struct {
	Spec      int       `json:"spec"`
	Name      string    `json:"name"`
	Image     Image     `json:"image"`
	Resources Resources `json:"resources"`
	Workspace Workspace `json:"workspace"`
	Network   Network   `json:"network"`
	Model     Model     `json:"model"`
	Agent     Agent     `json:"agent"`
}

// Image names what the sandbox boots from. An empty Ref means the daemon's
// default image.
type Image struct {
	Ref string `json:"ref"`
}

// Resources are the ceilings of the machine.
type Resources struct {
	CPUs   int    `json:"cpus"`
	Memory string `json:"memory"`
	Disk   string `json:"disk"`
}

// Workspace says which host folder the agent gets and how.
type Workspace struct {
	Source  string   `json:"source"`
	Mode    string   `json:"mode"`
	Exclude []string `json:"exclude"`
	Apply   string   `json:"apply"`
}

// Network is the network policy (SPEC section 7). Allow and Registries take
// effect in gated mode only.
type Network struct {
	Mode  string `json:"mode"`
	Allow []Rule `json:"allow"`
	// Registries lets downloads from the common package registries in
	// Registries through (SPEC 7.2).
	Registries bool `json:"registries"`
}

// Rule allows one kind of request in gated mode (SPEC section 7).
type Rule struct {
	Host      string   `json:"host"`
	Ports     []int    `json:"ports"`
	Methods   []string `json:"methods"`
	Paths     []string `json:"paths"`
	WebSocket bool     `json:"websocket"`
}

// Model names the provider. Empty means the host's default provider.
type Model struct {
	Provider string `json:"provider"`
}

// Agent says which agent to start and with what.
type Agent struct {
	Adapter string            `json:"adapter"`
	Task    string            `json:"task"`
	Env     map[string]string `json:"env"`
	// Until is when the agent should work until: a duration such as "8h",
	// a clock time such as "07:30" (the next one, in the host's time zone),
	// or a time in RFC 3339. Resolve turns it into a time in RFC 3339, in
	// UTC, so the stored file holds one fixed moment. Empty: no deadline.
	Until string `json:"until,omitempty"`
}

// Defaults returns the sandbox file that an empty file means. Name and
// Workspace.Source are filled in by Resolve, because they depend on where the
// file is.
func Defaults() File {
	return File{
		Spec:      version.SandboxFile,
		Resources: Resources{CPUs: 4, Memory: "2G", Disk: "8G"},
		Workspace: Workspace{Source: ".", Mode: ModeSnapshot, Exclude: []string{}, Apply: ApplyManual},
		Network:   Network{Mode: NetSealed, Allow: []Rule{}},
		Agent:     Agent{Adapter: "pi", Env: map[string]string{}},
	}
}

// Loaded is a parsed sandbox file together with where it came from.
type Loaded struct {
	File File
	// Path is the real path of the file, or empty when there is no file.
	Path string
	// Dir is the folder that relative paths in the file are resolved against.
	Dir string
	// Warnings are things the user should know that did not stop the parse,
	// such as experimental fields that were ignored.
	Warnings []string
}

// Load reads a sandbox file from path. path may be the file itself or a
// folder; a folder is searched for groundstop.toml, and a folder without one
// means the defaults.
func Load(path string) (*Loaded, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("the path of a sandbox file or folder must be absolute")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		candidate := filepath.Join(real, DefaultName)
		cfi, err := os.Stat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			return &Loaded{File: Defaults(), Dir: real}, nil
		}
		if err != nil {
			return nil, err
		}
		if cfi.IsDir() {
			return nil, fmt.Errorf("%s is a folder, not a sandbox file", candidate)
		}
		if real, err = filepath.EvalSymlinks(candidate); err != nil {
			return nil, err
		}
		fi = cfi
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", real)
	}
	if fi.Size() > MaxBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", real, MaxBytes)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", real, err)
	}
	file, warnings, err := fromMap(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", real, err)
	}
	return &Loaded{File: file, Path: real, Dir: filepath.Dir(real), Warnings: warnings}, nil
}

// Find returns what "groundstop" run in dir works on (SPEC 12.1): the
// nearest sandbox file from dir upwards, looking no higher than the root of
// the git repository dir is in, and dir itself when there is none. Outside a
// repository only dir is looked at. The search stops at the repository root
// so that a file in a folder above the project never decides what a sandbox
// copies in.
func Find(dir string) string {
	exists := func(path string) bool {
		_, err := os.Lstat(path)
		return err == nil
	}
	isFile := func(path string) bool {
		fi, err := os.Stat(path)
		return err == nil && fi.Mode().IsRegular()
	}
	// The repository root is the nearest folder upwards that holds .git.
	root := ""
	for at := dir; ; at = filepath.Dir(at) {
		if exists(filepath.Join(at, ".git")) {
			root = at
			break
		}
		if filepath.Dir(at) == at {
			break
		}
	}
	for at := dir; ; at = filepath.Dir(at) {
		if candidate := filepath.Join(at, DefaultName); isFile(candidate) {
			return candidate
		}
		if root == "" || at == root || filepath.Dir(at) == at {
			return dir
		}
	}
}

// FromJSON parses a sandbox file sent through the API as JSON. dir is the
// folder that relative paths are resolved against.
func FromJSON(data []byte, dir string) (*Loaded, error) {
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("sandbox file is larger than %d bytes", MaxBytes)
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("the base folder of a sandbox file must be absolute")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("sandbox file: %w", err)
	}
	if raw == nil || dec.More() {
		return nil, errors.New("sandbox file: must be one JSON object")
	}
	file, warnings, err := fromMap(raw)
	if err != nil {
		return nil, err
	}
	return &Loaded{File: file, Dir: real, Warnings: warnings}, nil
}

// Resolve fills in the defaults that depend on location, makes the source
// path absolute and real, and checks that it is a folder. It changes l.File.
func (l *Loaded) Resolve() error {
	f := &l.File
	src := f.Workspace.Source
	if !filepath.IsAbs(src) {
		src = filepath.Join(l.Dir, src)
	}
	// Resolve links, so that a link inside the project that points at the
	// home folder counts as what it is: a source outside the project.
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return fmt.Errorf("workspace.source: %w", err)
	}
	fi, err := os.Stat(real)
	if err != nil {
		return fmt.Errorf("workspace.source: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("workspace.source: %s is not a folder", real)
	}
	f.Workspace.Source = real
	if f.Name == "" {
		f.Name = safeLabel(filepath.Base(l.Dir))
	}
	if f.Agent.Until != "" {
		at, err := ParseUntil(f.Agent.Until, time.Now())
		if err != nil {
			return err
		}
		f.Agent.Until = at.UTC().Format(time.RFC3339)
	}
	return nil
}

// MaxUntil is how far ahead agent.until may lie.
const MaxUntil = 7 * 24 * time.Hour

// ParseUntil reads agent.until as of now: a duration from now ("8h",
// "90m"), the next time the host's clock shows "HH:MM", or a time in RFC
// 3339. It must lie at least a minute and at most MaxUntil ahead.
func ParseUntil(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	var at time.Time
	if d, err := time.ParseDuration(s); err == nil {
		at = now.Add(d)
	} else if c, err := time.ParseInLocation("15:04", s, now.Location()); err == nil {
		at = time.Date(now.Year(), now.Month(), now.Day(), c.Hour(), c.Minute(), 0, 0, now.Location())
		if !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
	} else if t, err := time.Parse(time.RFC3339, s); err == nil {
		at = t
	} else {
		return time.Time{}, fmt.Errorf(`agent.until must be a duration such as "8h", a clock time such as "07:30", or a time in RFC 3339; %q is none of them`, s)
	}
	if at.Sub(now) < time.Minute {
		return time.Time{}, fmt.Errorf("agent.until (%s) is not in the future", s)
	}
	if at.Sub(now) > MaxUntil {
		return time.Time{}, fmt.Errorf("agent.until (%s) is more than %d days ahead", s, int(MaxUntil.Hours()/24))
	}
	return at, nil
}

// SourceOutside reports whether the resolved source lies outside the folder
// of the sandbox file. Call it after Resolve.
func (l *Loaded) SourceOutside() bool {
	rel, err := filepath.Rel(l.Dir, l.File.Workspace.Source)
	if err != nil {
		return true
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ---- parsing ----

// reader walks the generic form of a sandbox file (from TOML or JSON) and
// refuses every key and type it does not know.
type reader struct {
	warnings []string
}

func fromMap(raw map[string]any) (File, []string, error) {
	r := &reader{}
	f := Defaults()

	// The version comes first: a file of another version may use other keys,
	// or the same keys with other meanings, so nothing else is read from it.
	if v, ok := raw["spec"]; ok {
		n, err := asInt(v, "spec")
		if err != nil {
			return f, nil, err
		}
		if n != version.SandboxFile {
			return f, nil, fmt.Errorf("spec = %d: this version of Groundstop only knows sandbox files with spec = %d", n, version.SandboxFile)
		}
	}
	top, err := r.table(raw, "", "spec", "name", "image", "resources", "workspace", "network", "model", "agent")
	if err != nil {
		return f, nil, err
	}
	if v, ok := top["name"]; ok {
		if f.Name, err = asLabel(v, "name"); err != nil {
			return f, nil, err
		}
	}
	if err := r.section(top, "image", func(t map[string]any) error {
		t, err := r.table(t, "image", "ref")
		if err != nil {
			return err
		}
		if v, ok := t["ref"]; ok {
			if f.Image.Ref, err = asText(v, "image.ref", 512); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return f, nil, err
	}
	if err := r.section(top, "resources", func(t map[string]any) error {
		t, err := r.table(t, "resources", "cpus", "memory", "disk")
		if err != nil {
			return err
		}
		if v, ok := t["cpus"]; ok {
			if f.Resources.CPUs, err = asInt(v, "resources.cpus"); err != nil {
				return err
			}
		}
		if v, ok := t["memory"]; ok {
			if f.Resources.Memory, err = asText(v, "resources.memory", 32); err != nil {
				return err
			}
		}
		if v, ok := t["disk"]; ok {
			if f.Resources.Disk, err = asText(v, "resources.disk", 32); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return f, nil, err
	}
	if err := r.section(top, "workspace", func(t map[string]any) error {
		t, err := r.table(t, "workspace", "source", "mode", "exclude", "apply")
		if err != nil {
			return err
		}
		if v, ok := t["source"]; ok {
			if f.Workspace.Source, err = asText(v, "workspace.source", 4096); err != nil {
				return err
			}
		}
		if v, ok := t["mode"]; ok {
			if f.Workspace.Mode, err = asText(v, "workspace.mode", 32); err != nil {
				return err
			}
		}
		if v, ok := t["exclude"]; ok {
			if f.Workspace.Exclude, err = asTextList(v, "workspace.exclude", 255); err != nil {
				return err
			}
		}
		if v, ok := t["apply"]; ok {
			if f.Workspace.Apply, err = asText(v, "workspace.apply", 32); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return f, nil, err
	}
	if err := r.section(top, "network", func(t map[string]any) error {
		t, err := r.table(t, "network", "mode", "allow", "registries")
		if err != nil {
			return err
		}
		if v, ok := t["mode"]; ok {
			if f.Network.Mode, err = asText(v, "network.mode", 32); err != nil {
				return err
			}
		}
		if v, ok := t["registries"]; ok {
			b, ok := v.(bool)
			if !ok {
				return errors.New("network.registries must be true or false")
			}
			f.Network.Registries = b
		}
		if v, ok := t["allow"]; ok {
			items, ok := asList(v)
			if !ok {
				return errors.New("network.allow must be a list of rules")
			}
			for i, item := range items {
				rule, err := r.rule(item, fmt.Sprintf("network.allow[%d]", i))
				if err != nil {
					return err
				}
				f.Network.Allow = append(f.Network.Allow, rule)
			}
		}
		return nil
	}); err != nil {
		return f, nil, err
	}
	if err := r.section(top, "model", func(t map[string]any) error {
		t, err := r.table(t, "model", "provider")
		if err != nil {
			return err
		}
		if v, ok := t["provider"]; ok {
			if f.Model.Provider, err = asLabel(v, "model.provider"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return f, nil, err
	}
	if err := r.section(top, "agent", func(t map[string]any) error {
		t, err := r.table(t, "agent", "adapter", "task", "env", "until")
		if err != nil {
			return err
		}
		if v, ok := t["adapter"]; ok {
			if f.Agent.Adapter, err = asText(v, "agent.adapter", 32); err != nil {
				return err
			}
		}
		if v, ok := t["task"]; ok {
			s, ok := v.(string)
			if !ok {
				return errors.New("agent.task must be a string")
			}
			if len(s) > 64<<10 || !utf8.ValidString(s) {
				return errors.New("agent.task must be valid text of at most 64 KiB")
			}
			f.Agent.Task = s
		}
		if v, ok := t["env"]; ok {
			env, ok := v.(map[string]any)
			if !ok {
				return errors.New("agent.env must be a table of strings")
			}
			for k, val := range env {
				s, ok := val.(string)
				if !ok || !validEnvName(k) || strings.ContainsRune(s, 0) {
					return fmt.Errorf("agent.env.%s must be a string with a plain variable name", safeLabel(k))
				}
				f.Agent.Env[k] = s
			}
		}
		if v, ok := t["until"]; ok {
			if f.Agent.Until, err = asText(v, "agent.until", 64); err != nil {
				return err
			}
			if _, err := ParseUntil(f.Agent.Until, time.Now()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return f, nil, err
	}

	if err := validate(&f); err != nil {
		return f, nil, err
	}
	return f, r.warnings, nil
}

// table checks that raw has only known keys. Keys that start with "x-" are
// experimental (SPEC 15): they are left out and reported as a warning.
func (r *reader) table(raw map[string]any, where string, known ...string) (map[string]any, error) {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		full := k
		if where != "" {
			full = where + "." + k
		}
		if strings.HasPrefix(k, "x-") {
			r.warnings = append(r.warnings, "ignored experimental field "+safeLabel(full))
			continue
		}
		found := false
		for _, name := range known {
			if k == name {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown field %s", safeLabel(full))
		}
		out[k] = v
	}
	sort.Strings(r.warnings)
	return out, nil
}

func (r *reader) section(top map[string]any, name string, fn func(map[string]any) error) error {
	v, ok := top[name]
	if !ok {
		return nil
	}
	t, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must be a table", name)
	}
	return fn(t)
}

func (r *reader) rule(v any, where string) (Rule, error) {
	rule := Rule{Ports: []int{80, 443}, Methods: []string{}, Paths: []string{"/"}}
	raw, ok := v.(map[string]any)
	if !ok {
		return rule, fmt.Errorf("%s must be a table", where)
	}
	t, err := r.table(raw, where, "host", "ports", "methods", "paths", "websocket")
	if err != nil {
		return rule, err
	}
	hv, ok := t["host"]
	if !ok {
		return rule, fmt.Errorf("%s.host is required", where)
	}
	host, err := asText(hv, where+".host", 253)
	if err != nil {
		return rule, err
	}
	if rule.Host, err = normalizeHost(host); err != nil {
		return rule, fmt.Errorf("%s.host: %w", where, err)
	}
	if v, ok := t["ports"]; ok {
		items, ok := asList(v)
		if !ok || len(items) == 0 {
			return rule, fmt.Errorf("%s.ports must be a list of port numbers", where)
		}
		rule.Ports = nil
		for _, item := range items {
			p, err := asInt(item, where+".ports")
			if err != nil {
				return rule, err
			}
			if p < 1 || p > 65535 {
				return rule, fmt.Errorf("%s.ports: %d is not a port number", where, p)
			}
			rule.Ports = append(rule.Ports, p)
		}
		sort.Ints(rule.Ports)
	}
	if v, ok := t["methods"]; ok {
		methods, err := asTextList(v, where+".methods", 32)
		if err != nil {
			return rule, err
		}
		for i, m := range methods {
			m = strings.ToUpper(m)
			for _, c := range m {
				if c < 'A' || c > 'Z' {
					return rule, fmt.Errorf("%s.methods: %q is not an HTTP method", where, m)
				}
			}
			methods[i] = m
		}
		sort.Strings(methods)
		rule.Methods = methods
	}
	if v, ok := t["paths"]; ok {
		paths, err := asTextList(v, where+".paths", 2048)
		if err != nil {
			return rule, err
		}
		if len(paths) == 0 {
			return rule, fmt.Errorf("%s.paths must not be empty", where)
		}
		for _, p := range paths {
			if !strings.HasPrefix(p, "/") {
				return rule, fmt.Errorf("%s.paths: %q must start with /", where, p)
			}
		}
		sort.Strings(paths)
		rule.Paths = paths
	}
	if v, ok := t["websocket"]; ok {
		b, ok := v.(bool)
		if !ok {
			return rule, fmt.Errorf("%s.websocket must be true or false", where)
		}
		rule.WebSocket = b
	}
	return rule, nil
}

// normalizeHost lower-cases a rule's host and checks its shape: an exact
// name, or "*." followed by a name. Only ASCII is accepted, because the
// standard library has no IDNA conversion; a name in another script has to
// be written in its punycode form.
func normalizeHost(host string) (string, error) {
	host = strings.ToLower(host)
	name := strings.TrimPrefix(host, "*.")
	if name == "" || len(host) > 253 {
		return "", errors.New("not a host name")
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("%q is not a host name", host)
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", fmt.Errorf("%q is not a host name (write names in other scripts in their punycode form)", host)
			}
		}
	}
	return host, nil
}

func validate(f *File) error {
	if f.Resources.CPUs < 1 || f.Resources.CPUs > 1024 {
		return fmt.Errorf("resources.cpus = %d: must be between 1 and 1024", f.Resources.CPUs)
	}
	if _, err := ParseSize(f.Resources.Memory); err != nil {
		return fmt.Errorf("resources.memory: %w", err)
	}
	if _, err := ParseSize(f.Resources.Disk); err != nil {
		return fmt.Errorf("resources.disk: %w", err)
	}
	if f.Workspace.Source == "" {
		return errors.New("workspace.source must not be empty")
	}
	if err := oneOf("workspace.mode", f.Workspace.Mode, ModeSnapshot, ModeMount); err != nil {
		return err
	}
	if err := oneOf("workspace.apply", f.Workspace.Apply, ApplyManual, ApplyAuto); err != nil {
		return err
	}
	for _, name := range f.Workspace.Exclude {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
			return fmt.Errorf("workspace.exclude: %q is not a plain file or folder name", name)
		}
	}
	if err := oneOf("network.mode", f.Network.Mode, NetSealed, NetGated, NetOpen); err != nil {
		return err
	}
	if len(f.Network.Allow) > 1024 {
		return errors.New("network.allow has more than 1024 rules")
	}
	if err := oneOf("agent.adapter", f.Agent.Adapter, "pi", "acp", "command"); err != nil {
		return err
	}
	return nil
}

// CheckImage applies the rule that an image reference names a digest unless
// the user allowed tags for this run (SPEC 4, field image.ref).
func (f *File) CheckImage(allowTags bool) error {
	if f.Image.Ref == "" || allowTags {
		return nil
	}
	if i := strings.LastIndex(f.Image.Ref, "@sha256:"); i < 0 || len(f.Image.Ref)-i-len("@sha256:") != 64 {
		return fmt.Errorf("image.ref %q does not name a digest (name@sha256:...); pass --allow-tags to use a tag", f.Image.Ref)
	}
	return nil
}

func oneOf(field, value string, allowed ...string) error {
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}
	return fmt.Errorf("%s = %q: must be one of %s", field, value, strings.Join(allowed, ", "))
}

// ParseSize reads a size such as "2G" or "512M". Units are binary: K, M, G
// and T mean 2^10, 2^20, 2^30 and 2^40 bytes. A plain number is bytes.
func ParseSize(s string) (int64, error) {
	if s == "" {
		return 0, errors.New("size is empty")
	}
	mult := int64(1)
	digits := s
	switch s[len(s)-1] {
	case 'K', 'k':
		mult, digits = 1<<10, s[:len(s)-1]
	case 'M', 'm':
		mult, digits = 1<<20, s[:len(s)-1]
	case 'G', 'g':
		mult, digits = 1<<30, s[:len(s)-1]
	case 'T', 't':
		mult, digits = 1<<40, s[:len(s)-1]
	}
	if digits == "" || len(digits) > 12 {
		return 0, fmt.Errorf("%q is not a size like 2G or 512M", s)
	}
	var n int64
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("%q is not a size like 2G or 512M", s)
		}
		n = n*10 + int64(c-'0')
	}
	if n == 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf("%q is out of range", s)
	}
	return n * mult, nil
}

// ---- value helpers ----

func asInt(v any, field string) (int, error) {
	switch n := v.(type) {
	case int64:
		if n >= -1<<31 && n < 1<<31 {
			return int(n), nil
		}
	case json.Number:
		if i, err := n.Int64(); err == nil && i >= -1<<31 && i < 1<<31 {
			return int(i), nil
		}
	}
	return 0, fmt.Errorf("%s must be a whole number", field)
}

func asList(v any) ([]any, bool) {
	switch l := v.(type) {
	case []any:
		return l, true
	case []map[string]any: // how the TOML parser returns an array of tables
		out := make([]any, len(l))
		for i := range l {
			out[i] = l[i]
		}
		return out, true
	}
	return nil, false
}

// asText returns a string of at most max bytes that is valid text and has no
// control characters.
func asText(v any, field string, max int) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", field)
	}
	if len(s) > max {
		return "", fmt.Errorf("%s is longer than %d bytes", field, max)
	}
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%s is not valid text", field)
	}
	for _, c := range s {
		if unicode.IsControl(c) {
			return "", fmt.Errorf("%s contains a control character", field)
		}
	}
	return s, nil
}

// asLabel returns a short string that is safe to print: no control or
// invisible characters, so a file cannot rewrite the user's terminal through
// a name.
func asLabel(v any, field string) (string, error) {
	s, err := asText(v, field, 128)
	if err != nil {
		return "", err
	}
	if s != safeLabel(s) {
		return "", fmt.Errorf("%s contains characters that cannot be shown safely", field)
	}
	return s, nil
}

// CheckName checks a sandbox name that does not come from a sandbox file,
// such as one the user renames a sandbox to, with the rule a sandbox file's
// name is held to (SPEC 4.2).
func CheckName(name string) error {
	_, err := asLabel(name, "the name")
	return err
}

// Label makes text safe to show as a name: characters that are not
// printable become "?", and it is cut to 128 bytes.
func Label(s string) string { return safeLabel(s) }

func asTextList(v any, field string, max int) ([]string, error) {
	items, ok := asList(v)
	if !ok {
		return nil, fmt.Errorf("%s must be a list of strings", field)
	}
	if len(items) > 4096 {
		return nil, fmt.Errorf("%s has more than 4096 entries", field)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, err := asText(item, field, max)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// safeLabel replaces every character that is not printable with "?", and
// cuts the result to 128 bytes.
func safeLabel(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c == utf8.RuneError || !unicode.IsPrint(c) {
			c = '?'
		}
		if b.Len()+utf8.RuneLen(c) > 128 {
			break
		}
		b.WriteRune(c)
	}
	return b.String()
}

func validEnvName(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}
