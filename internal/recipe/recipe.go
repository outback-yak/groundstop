// Package recipe is how users manage models themselves
// (docs/MODELS.md): a recipe is a small TOML file that says which
// files a model is, where they come from with their checksums, which
// runtime serves it and with what values, and what an agent needs to know
// about it. Groundstop turns a recipe into a provider (package provider),
// so starting, stopping, downloading and choosing a model work as they do
// for providers written by hand.
//
// Recipes come from two places: the ones built into the binary (models
// this project has tuned and measured) and the user's, in
// <state>/recipes/<id>.toml. A user recipe with the id of a built-in one
// replaces it. Measurements that "groundstop model check" makes are kept
// beside a recipe, in <id>.measured.json, never written into it.
package recipe

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/outback-yak/groundstop/internal/hf"
	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/provider"
)

//go:embed builtin/*.toml
var builtinFS embed.FS

// FileRef is one file of a model.
type FileRef struct {
	// Role is "model" (one or more shards, in order), "draft" (a draft
	// model for speculative decoding; a folder's files for Splash),
	// "mmproj" (a vision tower) or "extra" (anything else the runtime reads
	// from the model's folder).
	Role     string `toml:"role" json:"role"`
	Repo     string `toml:"repo" json:"repo"`
	Revision string `toml:"revision,omitempty" json:"revision,omitempty"`
	Path     string `toml:"path" json:"path"`
	Size     int64  `toml:"size" json:"size"`
	SHA256   string `toml:"sha256,omitempty" json:"sha256,omitempty"`
	GitOID   string `toml:"git_oid,omitempty" json:"git_oid,omitempty"`
}

// Serve is how the runtime serves the model.
type Serve struct {
	Context  int    `toml:"context" json:"context"` // per lane
	Lanes    int    `toml:"lanes" json:"lanes"`
	Pool     int    `toml:"pool" json:"pool"` // KV pool shared by the lanes; Context x Lanes when 0
	KV       string `toml:"kv" json:"kv"`
	Draft    string `toml:"draft" json:"draft"`
	DraftMax int    `toml:"draft_max" json:"draft_max"`
	Ngram    bool   `toml:"ngram" json:"ngram"`
	Images   bool   `toml:"images" json:"images"`
	// Sampler defaults of the server; an agent's request may still set its own.
	Temperature *float64 `toml:"temperature" json:"temperature,omitempty"`
	TopP        *float64 `toml:"top_p" json:"top_p,omitempty"`
	TopK        *int     `toml:"top_k" json:"top_k,omitempty"`
	MinP        *float64 `toml:"min_p" json:"min_p,omitempty"`
	Extra       []string `toml:"extra" json:"extra,omitempty"`
}

// Shape is what memory estimates need from the model's header.
type Shape struct {
	Arch string `toml:"arch" json:"arch,omitempty"`
	// KVBytesPerTokenF16 is one token of context at f16: the keys and
	// values the header describes (package gguf), or what a runtime was
	// measured to hold when that is more.
	KVBytesPerTokenF16 int64 `toml:"kv_bytes_per_token_f16" json:"kv_bytes_per_token_f16,omitempty"`
	Loops              int64 `toml:"loops" json:"loops,omitempty"`
	// OnDiskBytes is how much of the model files the runtime reads from
	// disk as it needs it and never holds in memory, served as the recipe
	// says: Qwen4's engram table under llama.cpp's lazy mode. It is part of
	// the download and left out of the memory estimate.
	OnDiskBytes int64 `toml:"on_disk_bytes" json:"on_disk_bytes,omitempty"`
}

// Recipe is one model variant.
type Recipe struct {
	ID    string `toml:"id" json:"id"`
	Label string `toml:"label" json:"label,omitempty"`
	Note  string `toml:"note" json:"note,omitempty"`
	// Model is the name the server answers to and the catalog knows it by.
	Model   string `toml:"model" json:"model"`
	Runtime string `toml:"runtime" json:"runtime"`
	// Port is where it is served on this computer; 0 assigns one.
	Port int `toml:"port" json:"port,omitempty"`
	// URL is an external runtime's address.
	URL string `toml:"url" json:"url,omitempty"`
	// Memory is what serving the model takes, in bytes, when it was
	// measured; else it is estimated (MemoryBytes).
	Memory int64 `toml:"memory" json:"memory,omitempty"`
	// Prefer orders the models "groundstop setup" chooses from: of those
	// that leave a computer room for sandboxes, the highest is suggested.
	// The built-in recipes use it to say which is the better model; without
	// it the one that takes more memory is taken to be.
	Prefer int       `toml:"prefer" json:"prefer,omitempty"`
	Files  []FileRef `toml:"file" json:"files"`
	Serve  Serve     `toml:"serve" json:"serve"`
	Shape  Shape     `toml:"shape" json:"shape"`
	// Agent replaces the catalog's entry for Model, as a table in the
	// catalog's own keys (context_window, thinking_budgets, pi, ...).
	Agent map[string]any `toml:"agent" json:"agent,omitempty"`

	// Where the recipe came from: "builtin", or the user's file.
	Source string `toml:"-" json:"source"`
	// Measured is what "groundstop model check" found, if it ran.
	Measured *Measured `toml:"-" json:"measured,omitempty"`
}

// Measured is a recipe's last check (package modelcheck).
type Measured struct {
	When           string             `json:"when"`
	Runtime        string             `json:"runtime"` // name and version
	Passed         bool               `json:"passed"`
	Checks         []CheckResult      `json:"checks"`
	FootprintBytes int64              `json:"footprint_bytes,omitempty"`
	ReadySeconds   float64            `json:"ready_seconds,omitempty"`
	Speeds         map[string]float64 `json:"speeds,omitempty"` // decode_tok_s, prefill_tok_s
}

// CheckResult is one check of a model.
type CheckResult struct {
	Name   string  `json:"name"`
	Passed bool    `json:"passed"`
	Detail string  `json:"detail"`
	Decode float64 `json:"decode_tok_s,omitempty"`
}

// ValidID reports whether s can name a recipe; it is also its provider's
// name, so it has a provider name's shape.
func ValidID(s string) bool { return provider.ValidName(s) }

var roles = map[string]bool{"model": true, "draft": true, "mmproj": true, "extra": true}

// Role returns the files of a role, in order.
func (r *Recipe) Role(role string) []FileRef {
	var out []FileRef
	for _, f := range r.Files {
		if f.Role == role {
			out = append(out, f)
		}
	}
	return out
}

// Bytes is the size of the recipe's files.
func (r *Recipe) Bytes() int64 {
	var n int64
	for _, f := range r.Files {
		n += f.Size
	}
	return n
}

// Parse reads a recipe from TOML. Unknown settings are errors: a
// misspelled setting must not be silently off.
func Parse(data []byte) (*Recipe, error) {
	var r Recipe
	meta, err := toml.Decode(string(data), &r)
	if err != nil {
		return nil, err
	}
	for _, k := range meta.Undecoded() {
		if len(k) > 0 && k[0] == "agent" {
			continue // the catalog's keys, checked when they are used
		}
		return nil, fmt.Errorf("%s is not a setting this version knows", k)
	}
	return &r, nil
}

// normalise fills defaults that follow from other settings.
func (r *Recipe) normalise(rt *Runtime) {
	s := &r.Serve
	if s.Lanes == 0 {
		s.Lanes = 1
	}
	if s.Context == 0 {
		s.Context = 32768
	}
	if s.Pool == 0 {
		s.Pool = s.Context * s.Lanes
	}
	if s.KV == "" && rt != nil && len(rt.KV) > 0 {
		s.KV = rt.KV[0]
	}
	if s.Draft == "" {
		s.Draft = "none"
	}
	if s.DraftMax == 0 {
		switch s.Draft {
		case "mtp":
			s.DraftMax = 2
		case "dflash", "dflash2":
			s.DraftMax = 8
		default:
			s.DraftMax = 3
		}
	}
	if r.Label == "" {
		r.Label = r.ID
	}
}

// Validate checks a recipe against its runtime.
func (r *Recipe) Validate(rt *Runtime) error {
	if !ValidID(r.ID) {
		return fmt.Errorf("id %q: 1 to 32 lower-case letters, digits, '_' and '-'", r.ID)
	}
	if r.Model == "" {
		return errors.New("model: the name the server answers to is missing")
	}
	if strings.ContainsAny(r.Model, " \t\n\"'") || len(r.Model) > 128 {
		return fmt.Errorf("model %q is not a model name", r.Model)
	}
	if rt == nil {
		return fmt.Errorf("runtime %q is not one Groundstop knows", r.Runtime)
	}
	r.normalise(rt)
	if rt.External {
		if r.URL == "" {
			return errors.New("url: an external runtime needs the address it serves at, such as http://127.0.0.1:11434")
		}
		// The same check a provider of config.toml gets: an address that
		// cannot be read could not be told from a local one.
		if _, err := provider.OnThisComputer(r.URL); err != nil {
			return fmt.Errorf("url: %w", err)
		}
		return nil
	}
	if len(r.Role("model")) == 0 {
		return errors.New("a recipe needs at least one [[file]] with role = \"model\"")
	}
	seen := map[string]bool{}
	for i, f := range r.Files {
		where := fmt.Sprintf("file %d (%s)", i+1, f.Path)
		switch {
		case !roles[f.Role]:
			return fmt.Errorf("%s: role %q is not model, draft, mmproj or extra", where, f.Role)
		case !hf.ValidRepo(f.Repo):
			return fmt.Errorf("%s: repo %q is not owner/name", where, f.Repo)
		case !hf.ValidPath(f.Path):
			return fmt.Errorf("%s: path must be a relative path inside the repository", where)
		case f.Size <= 0:
			return fmt.Errorf("%s: size is missing", where)
		case f.SHA256 == "" && f.GitOID == "":
			return fmt.Errorf("%s: a file needs sha256 (or git_oid for a small file), so a download can be verified", where)
		case f.SHA256 != "" && !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(f.SHA256):
			return fmt.Errorf("%s: sha256 is not 64 hexadecimal digits", where)
		}
		key := f.Repo + "/" + f.Path
		if seen[key] {
			return fmt.Errorf("%s is listed twice", key)
		}
		seen[key] = true
	}
	s := r.Serve
	if s.Context < 512 || s.Context > 1<<21 {
		return fmt.Errorf("serve.context %d: between 512 and 2,097,152", s.Context)
	}
	if s.Lanes < 1 || s.Lanes > 64 {
		return fmt.Errorf("serve.lanes %d: between 1 and 64", s.Lanes)
	}
	if s.Pool < s.Context {
		return fmt.Errorf("serve.pool %d is smaller than serve.context %d", s.Pool, s.Context)
	}
	if !contains(rt.KV, s.KV) {
		return fmt.Errorf("serve.kv %q: %s takes %s", s.KV, rt.Name, strings.Join(rt.KV, ", "))
	}
	if !contains(rt.Drafts, s.Draft) {
		return fmt.Errorf("serve.draft %q: %s takes %s", s.Draft, rt.Name, strings.Join(rt.Drafts, ", "))
	}
	if s.DraftMax < 1 || s.DraftMax > 16 {
		return fmt.Errorf("serve.draft_max %d: between 1 and 16", s.DraftMax)
	}
	if r.Shape.OnDiskBytes < 0 || r.Shape.OnDiskBytes > r.Bytes() {
		return fmt.Errorf("shape.on_disk_bytes %d: between 0 and the size of the files, %d", r.Shape.OnDiskBytes, r.Bytes())
	}
	if r.Port != 0 && (r.Port < 1024 || r.Port > 65535) {
		return fmt.Errorf("port %d: between 1024 and 65535", r.Port)
	}
	if _, err := r.AgentEntry(); err != nil {
		return err
	}
	return rt.checkExtra(s.Extra)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// AgentEntry returns what an agent is told about the model: the recipe's
// [agent] table when it has one, else the catalog's entry, else the
// catalog's default.
func (r *Recipe) AgentEntry() (modelcatalog.Entry, error) {
	if len(r.Agent) == 0 {
		if e, ok := modelcatalog.Builtin(r.Model); ok {
			return e, nil
		}
		return modelcatalog.Default(), nil
	}
	b, err := json.Marshal(r.Agent)
	if err != nil {
		return modelcatalog.Entry{}, fmt.Errorf("agent: %w", err)
	}
	var e modelcatalog.Entry
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return modelcatalog.Entry{}, fmt.Errorf("agent: %w", err)
	}
	if e.ContextWindow <= 0 {
		e.ContextWindow = r.Serve.Context
	}
	if e.MaxOutputTokens <= 0 {
		e.MaxOutputTokens = 32768
	}
	return e, nil
}

// MemoryBytes is what serving the recipe takes: the recipe's own figure
// when it has one, else an estimate from the files (less what of them
// stays on disk), the KV pool and a margin for compute buffers. A
// measurement only ever raises it.
func (r *Recipe) MemoryBytes() int64 {
	// macOS's footprint leaves out model files that are mapped and handed
	// to the GPU as they are, which is how llama.cpp holds its weights
	// (2.5 GB of footprint where the server held 16.9 GB, for Qwen4 at
	// 2 bits). So a measurement never replaces the figure or the
	// estimate; it raises them when a runtime holds more than they say.
	measured := int64(0)
	if r.Measured != nil {
		measured = r.Measured.FootprintBytes
	}
	if r.Memory > 0 {
		return max(r.Memory, measured)
	}
	var n int64
	for _, f := range r.Files {
		n += f.Size
	}
	// What the runtime leaves on disk is in the files and not in memory.
	n -= min(max(r.Shape.OnDiskBytes, 0), n)
	if r.Shape.KVBytesPerTokenF16 > 0 {
		perToken := float64(r.Shape.KVBytesPerTokenF16) * kvRatio(r.Serve.KV)
		n += int64(perToken * float64(r.Serve.Pool))
	}
	return max(n+1<<30, measured)
}

func kvRatio(kv string) float64 {
	switch kv {
	case "q8_0":
		return 34.0 / 64
	case "int8":
		return 0.5
	case "q5_1":
		return 24.0 / 64
	case "q5_0":
		return 22.0 / 64
	case "q4_0", "nvfp4":
		return 18.0 / 64
	case "q4_1":
		return 20.0 / 64
	case "f32":
		return 2
	}
	return 1
}

// ---- Loading ----

// Store is where recipes, weights and runtimes are.
type Store struct {
	State string // <state>: recipes/, runtimes/
	Data  string // <data>: weights/, runtimes/
}

// RecipeDir holds the user's recipes.
func (s Store) RecipeDir() string { return filepath.Join(s.State, "recipes") }

// Runtimes returns the runtimes of this store.
func (s Store) Runtimes() Runtimes { return Runtimes{Data: s.Data, State: s.State} }

// WeightsDir holds model files, by repository and path.
func (s Store) WeightsDir() string { return filepath.Join(s.Data, "weights") }

// FilePath is where a file of a recipe is kept.
func (s Store) FilePath(f FileRef) string {
	return filepath.Join(s.WeightsDir(), filepath.FromSlash(f.Repo), filepath.FromSlash(f.Path))
}

// Builtin returns the recipes built into the binary.
func Builtin() ([]*Recipe, error) {
	var out []*Recipe
	err := fs.WalkDir(builtinFS, "builtin", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".toml") {
			return err
		}
		b, err := builtinFS.ReadFile(p)
		if err != nil {
			return err
		}
		r, err := Parse(b)
		if err != nil {
			return fmt.Errorf("built-in %s: %w", p, err)
		}
		r.Source = "builtin"
		out = append(out, r)
		return nil
	})
	return out, err
}

// Load returns every recipe: the built-in ones and the user's, a user's
// replacing a built-in one of the same id, each validated against its
// runtime and joined with its last measurements. A user recipe that is not
// valid is returned in bad, with why, and left out.
func (s Store) Load() (list []*Recipe, bad map[string]error, err error) {
	runtimes, badRuntimes, err := s.Runtimes().Load()
	if err != nil {
		return nil, nil, err
	}
	byName := map[string]*Runtime{}
	for _, rt := range runtimes {
		byName[rt.Name] = rt
	}
	builtin, err := Builtin()
	if err != nil {
		return nil, nil, err
	}
	all := map[string]*Recipe{}
	for _, r := range builtin {
		if err := r.Validate(byName[r.Runtime]); err != nil {
			return nil, nil, fmt.Errorf("built-in recipe %s: %w", r.ID, err)
		}
		all[r.ID] = r
	}
	bad = map[string]error{}
	entries, err := os.ReadDir(s.RecipeDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".toml") || e.IsDir() {
			continue
		}
		path := filepath.Join(s.RecipeDir(), name)
		r, err := s.ReadUser(path)
		if err == nil {
			if why, ok := badRuntimes[r.Runtime]; ok && byName[r.Runtime] == nil {
				// The recipe is not at fault: its runtime's file is.
				err = fmt.Errorf("its runtime %q cannot be used: %w", r.Runtime, why)
			} else {
				err = r.Validate(byName[r.Runtime])
			}
		}
		if err == nil && r.ID+".toml" != name {
			err = fmt.Errorf("its id %q does not match its file name", r.ID)
		}
		if err != nil {
			bad[strings.TrimSuffix(name, ".toml")] = fmt.Errorf("%s: %w", path, err)
			continue
		}
		all[r.ID] = r
	}
	for _, r := range all {
		r.Measured = s.readMeasured(r.ID)
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, bad, nil
}

// ReadUser reads one recipe file.
func (s Store) ReadUser(path string) (*Recipe, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) > 1<<20 {
		return nil, errors.New("larger than 1 MiB")
	}
	r, err := Parse(b)
	if err != nil {
		return nil, err
	}
	r.Source = path
	return r, nil
}

// Find returns one recipe by id.
func (s Store) Find(id string) (*Recipe, error) {
	list, bad, err := s.Load()
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.ID == id {
			return r, nil
		}
	}
	if why, ok := bad[id]; ok {
		return nil, why
	}
	return nil, fmt.Errorf("there is no model %q; see: groundstop model ls", id)
}

func (s Store) measuredPath(id string) string {
	return filepath.Join(s.RecipeDir(), id+".measured.json")
}

func (s Store) readMeasured(id string) *Measured {
	b, err := os.ReadFile(s.measuredPath(id))
	if err != nil {
		return nil
	}
	var m Measured
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

// SaveMeasured records a recipe's check.
func (s Store) SaveMeasured(id string, m *Measured) error {
	if err := os.MkdirAll(s.RecipeDir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.measuredPath(id) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.measuredPath(id))
}

// Write saves a user recipe as TOML, refusing to replace one unless
// replace is set.
func (s Store) Write(r *Recipe, replace bool) (string, error) {
	if !ValidID(r.ID) {
		return "", fmt.Errorf("id %q is not a recipe id", r.ID)
	}
	rt, err := s.Runtimes().Find(r.Runtime)
	if err != nil {
		return "", err
	}
	if err := r.Validate(rt); err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.RecipeDir(), 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(s.RecipeDir(), r.ID+".toml")
	if _, err := os.Stat(path); err == nil && !replace {
		return "", fmt.Errorf("%s exists already; edit it, or remove it first with: groundstop model rm %s", path, r.ID)
	}
	b, err := Encode(r)
	if err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// WriteText saves a recipe file as it is, comments and all, once it has been
// read and validated against its runtime as Write would: a recipe from the
// model catalog is kept byte for byte as published. replace allows a
// recipe of the user's with the same id to be replaced.
func (s Store) WriteText(text []byte, replace bool) (*Recipe, string, error) {
	if len(text) > 1<<20 {
		return nil, "", errors.New("the recipe is larger than 1 MiB")
	}
	r, err := Parse(text)
	if err != nil {
		return nil, "", err
	}
	if !ValidID(r.ID) {
		return nil, "", fmt.Errorf("id %q is not a recipe id", r.ID)
	}
	rt, err := s.Runtimes().Find(r.Runtime)
	if err != nil {
		return nil, "", err
	}
	if err := r.Validate(rt); err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(s.RecipeDir(), 0o700); err != nil {
		return nil, "", err
	}
	path := filepath.Join(s.RecipeDir(), r.ID+".toml")
	if _, err := os.Stat(path); err == nil && !replace {
		return nil, "", fmt.Errorf("%s exists already; add --replace to replace it, or remove it first with: groundstop model rm %s", path, r.ID)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, text, 0o600); err != nil {
		return nil, "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, "", err
	}
	r.Source = path
	return r, path, nil
}

// Encode writes a recipe as the TOML a user edits.
func Encode(r *Recipe) ([]byte, error) {
	var sb strings.Builder
	sb.WriteString("# A Groundstop model recipe. See docs/MODELS.md; check it with: groundstop model check " + r.ID + "\n")
	enc := toml.NewEncoder(&sb)
	enc.Indent = ""
	head := struct {
		ID      string `toml:"id"`
		Label   string `toml:"label,omitempty"`
		Note    string `toml:"note,omitempty"`
		Model   string `toml:"model"`
		Runtime string `toml:"runtime"`
		Port    int    `toml:"port,omitzero"`
		URL     string `toml:"url,omitempty"`
		Memory  int64  `toml:"memory,omitzero"`
		Prefer  int    `toml:"prefer,omitzero"`
	}{r.ID, r.Label, r.Note, r.Model, r.Runtime, r.Port, r.URL, r.Memory, r.Prefer}
	if err := enc.Encode(head); err != nil {
		return nil, err
	}
	body := struct {
		Files []FileRef      `toml:"file,omitempty"`
		Serve Serve          `toml:"serve"`
		Shape Shape          `toml:"shape"`
		Agent map[string]any `toml:"agent,omitempty"`
	}{r.Files, r.Serve, r.Shape, r.Agent}
	sb.WriteString("\n")
	if err := enc.Encode(body); err != nil {
		return nil, err
	}
	return []byte(sb.String()), nil
}

// Remove deletes a user recipe and its measurements. A built-in recipe has
// no file to remove.
func (s Store) Remove(id string) error {
	if !ValidID(id) {
		return fmt.Errorf("%q is not a recipe id", id)
	}
	path := filepath.Join(s.RecipeDir(), id+".toml")
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s is a built-in model and has no file of yours to remove", id)
		}
		return err
	}
	os.Remove(s.measuredPath(id))
	return nil
}
