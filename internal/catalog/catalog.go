// Package catalog builds the model catalog: the recipes the Groundstop team
// has tried on real Macs, with what a person needs to choose one, published
// as catalog.json on the repository's "catalog" release
// (.github/workflows/catalog.yml) for the Mac app's Discover screen.
//
// The catalog's source is catalog/models.toml. Each entry says who made the
// model, what it is good for, how it was checked and with what result, and
// names its recipe: a built-in one (internal/recipe/builtin) or a file in
// the repository (docs/recipes). What follows from the recipe (download,
// memory, context, runtime, images) is read from it, never written twice.
// The recipe's own text goes into the catalog with its SHA-256, so what a
// Mac installs is byte for byte the file this repository holds.
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/outback-yak/groundstop/internal/modelcatalog"
	"github.com/outback-yak/groundstop/internal/recipe"
)

// Schema is the version of catalog.json. A reader refuses a larger one.
const Schema = 1

// Statuses an entry may have.
const (
	// Verified: the team ran it with Groundstop on a Mac, and it passed
	// "groundstop model check". It can be installed.
	Verified = "verified"
	// Testing: the team is trying it. It is listed to say so, with a recipe
	// made but not yet run, which the app offers to try with a warning, or
	// with none.
	Testing = "testing"
)

// Check is how the team checked a model.
type Check struct {
	// Date is when, as YYYY-MM-DD.
	Date string `toml:"date" json:"date"`
	// On is the Mac, such as "M2 Max, 96 GB".
	On string `toml:"on" json:"on"`
	// Runtime is the runtime and its version that served it.
	Runtime string `toml:"runtime" json:"runtime,omitempty"`
	// DecodeTokS and PrefillTokS are tokens a second writing and reading.
	DecodeTokS  float64 `toml:"decode_tok_s" json:"decode_tok_s,omitempty"`
	PrefillTokS float64 `toml:"prefill_tok_s" json:"prefill_tok_s,omitempty"`
	// Result is what came of it, in a sentence.
	Result string `toml:"result" json:"result,omitempty"`
}

// Source is one entry of catalog/models.toml.
type Source struct {
	ID      string `toml:"id"`
	Status  string `toml:"status"`
	Name    string `toml:"name"`
	Variant string `toml:"variant"`
	Maker   string `toml:"maker"`
	Summary string `toml:"summary"`
	About   string `toml:"about"`
	// Parameters says how big it is, such as "35B, 3B active".
	Parameters string   `toml:"parameters"`
	Tags       []string `toml:"tags"`
	License    string   `toml:"license"`
	LicenseURL string   `toml:"license_url"`
	Homepage   string   `toml:"homepage"`
	// MacMemoryGB is the smallest Mac it is for, in the GB a Mac is sold with.
	MacMemoryGB int `toml:"mac_memory_gb"`
	// Requires is what the Mac needs besides Groundstop, in a sentence;
	// RequiresURL says how.
	Requires    string `toml:"requires"`
	RequiresURL string `toml:"requires_url"`
	Added       string `toml:"added"`
	Featured    bool   `toml:"featured"`
	Check       *Check `toml:"check"`
	// Builtin names a built-in recipe; Recipe a recipe file, from the
	// repository's root. At most one.
	Builtin string `toml:"builtin"`
	Recipe  string `toml:"recipe"`
}

// Entry is one model of catalog.json.
type Entry struct {
	ID          string   `json:"id"`
	Status      string   `json:"status"`
	Name        string   `json:"name"`
	Variant     string   `json:"variant,omitempty"`
	Maker       string   `json:"maker"`
	Summary     string   `json:"summary"`
	About       string   `json:"about,omitempty"`
	Parameters  string   `json:"parameters,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	License     string   `json:"license,omitempty"`
	LicenseURL  string   `json:"license_url,omitempty"`
	Homepage    string   `json:"homepage,omitempty"`
	MacMemoryGB int      `json:"mac_memory_gb,omitempty"`
	Requires    string   `json:"requires,omitempty"`
	RequiresURL string   `json:"requires_url,omitempty"`
	Added       string   `json:"added,omitempty"`
	Featured    bool     `json:"featured,omitempty"`
	Check       *Check   `json:"check,omitempty"`

	// From the recipe.
	Builtin       bool     `json:"builtin,omitempty"`
	Runtime       string   `json:"runtime,omitempty"`
	Model         string   `json:"model,omitempty"`
	DownloadBytes int64    `json:"download_bytes,omitempty"`
	MemoryBytes   int64    `json:"memory_bytes,omitempty"`
	Context       int      `json:"context,omitempty"`
	Lanes         int      `json:"lanes,omitempty"`
	Pool          int      `json:"pool,omitempty"`
	Images        bool     `json:"images,omitempty"`
	Thinking      bool     `json:"thinking,omitempty"`
	Files         int      `json:"files,omitempty"`
	Repos         []string `json:"repos,omitempty"`
	// Recipe is the recipe file's text, and RecipeSHA256 its checksum.
	Recipe       string `json:"recipe,omitempty"`
	RecipeSHA256 string `json:"recipe_sha256,omitempty"`
}

// Catalog is catalog.json.
type Catalog struct {
	Schema    int     `json:"schema"`
	Generated string  `json:"generated"`
	Source    string  `json:"source"`
	Models    []Entry `json:"models"`
}

var (
	dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	tagRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)
	// The tags the app has words and icons for. A new one is added here and
	// in the app together.
	knownTags = map[string]bool{
		"coding": true, "agents": true, "vision": true, "thinking": true, "long-context": true,
		"fast": true, "small": true, "big": true, "preview": true,
	}
)

// Build reads catalog/models.toml under root and the recipes it names.
func Build(root string, now time.Time) (*Catalog, error) {
	var file struct {
		Model []Source `toml:"model"`
	}
	meta, err := toml.DecodeFile(filepath.Join(root, "catalog", "models.toml"), &file)
	if err != nil {
		return nil, err
	}
	if und := meta.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("catalog/models.toml: %s is not a setting this version knows", und[0])
	}
	builtin := map[string][]byte{}
	if err := readBuiltin(root, builtin); err != nil {
		return nil, err
	}
	c := &Catalog{Schema: Schema, Generated: now.UTC().Format(time.RFC3339), Source: "https://github.com/outback-yak/groundstop"}
	seen := map[string]bool{}
	var errs []error
	for _, s := range file.Model {
		e, err := entry(root, s, builtin)
		if err == nil && seen[e.ID] {
			err = errors.New("listed twice")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("catalog entry %q: %w", s.ID, err))
			continue
		}
		seen[e.ID] = true
		c.Models = append(c.Models, *e)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	// Verified first, then by the smallest Mac each is for, then by name.
	sort.SliceStable(c.Models, func(i, j int) bool {
		a, b := c.Models[i], c.Models[j]
		if (a.Status == Verified) != (b.Status == Verified) {
			return a.Status == Verified
		}
		if a.MacMemoryGB != b.MacMemoryGB {
			return a.MacMemoryGB < b.MacMemoryGB
		}
		return a.ID < b.ID
	})
	return c, nil
}

func readBuiltin(root string, into map[string][]byte) error {
	paths, err := filepath.Glob(filepath.Join(root, "internal", "recipe", "builtin", "*.toml"))
	if err != nil {
		return err
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		into[strings.TrimSuffix(filepath.Base(p), ".toml")] = b
	}
	return nil
}

func entry(root string, s Source, builtin map[string][]byte) (*Entry, error) {
	if !recipe.ValidID(s.ID) {
		return nil, errors.New("not a recipe id")
	}
	if s.Name == "" || s.Maker == "" || s.Summary == "" {
		return nil, errors.New("name, maker and summary are needed")
	}
	if s.Added != "" && !dateRe.MatchString(s.Added) {
		return nil, fmt.Errorf("added %q is not YYYY-MM-DD", s.Added)
	}
	for _, t := range s.Tags {
		if !tagRe.MatchString(t) || !knownTags[t] {
			return nil, fmt.Errorf("tag %q is not one the app knows (internal/catalog knownTags)", t)
		}
	}
	for _, u := range []string{s.Homepage, s.LicenseURL, s.RequiresURL} {
		if u != "" && !strings.HasPrefix(u, "https://") {
			return nil, fmt.Errorf("%q: addresses are https", u)
		}
	}
	e := &Entry{
		ID: s.ID, Status: s.Status, Name: s.Name, Variant: s.Variant, Maker: s.Maker, Summary: s.Summary,
		About: reflow(s.About), Parameters: s.Parameters, Tags: s.Tags, License: s.License,
		LicenseURL: s.LicenseURL, Homepage: s.Homepage, MacMemoryGB: s.MacMemoryGB, Requires: s.Requires,
		RequiresURL: s.RequiresURL, Added: s.Added, Featured: s.Featured, Check: s.Check,
	}
	var text []byte
	switch {
	case s.Builtin != "" && s.Recipe != "":
		return nil, errors.New("builtin and recipe: name one")
	case s.Builtin != "":
		b, ok := builtin[s.Builtin]
		if !ok {
			return nil, fmt.Errorf("there is no built-in recipe %q", s.Builtin)
		}
		text, e.Builtin = b, true
	case s.Recipe != "":
		clean := filepath.Clean(filepath.FromSlash(s.Recipe))
		if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
			return nil, fmt.Errorf("recipe %q is not a path in the repository", s.Recipe)
		}
		b, err := os.ReadFile(filepath.Join(root, clean))
		if err != nil {
			return nil, err
		}
		text = b
	}
	switch s.Status {
	case Verified:
		if text == nil {
			return nil, errors.New("a verified model has a recipe")
		}
		if s.Check == nil || !dateRe.MatchString(s.Check.Date) || s.Check.On == "" {
			return nil, errors.New("a verified model says when and on what Mac it was checked ([model.check] date and on)")
		}
		if s.MacMemoryGB <= 0 {
			return nil, errors.New("a verified model says the smallest Mac it is for (mac_memory_gb)")
		}
	case Testing:
		if s.Check != nil && s.Check.Date != "" && !dateRe.MatchString(s.Check.Date) {
			return nil, fmt.Errorf("check date %q is not YYYY-MM-DD", s.Check.Date)
		}
	default:
		return nil, fmt.Errorf("status %q is not %q or %q", s.Status, Verified, Testing)
	}
	if text == nil {
		return e, nil
	}
	r, err := recipe.Parse(text)
	if err != nil {
		return nil, fmt.Errorf("its recipe: %w", err)
	}
	if r.ID != s.ID {
		return nil, fmt.Errorf("its recipe's id is %q", r.ID)
	}
	if err := pinned(r); err != nil {
		return nil, fmt.Errorf("its recipe: %w", err)
	}
	if r.Memory <= 0 {
		return nil, errors.New("its recipe does not say what serving it takes (memory, measured)")
	}
	sum := sha256.Sum256(text)
	e.Recipe, e.RecipeSHA256 = string(text), hex.EncodeToString(sum[:])
	e.Runtime, e.Model, e.MemoryBytes, e.DownloadBytes = r.Runtime, r.Model, r.Memory, r.Bytes()
	e.Context, e.Lanes, e.Pool, e.Images, e.Files = r.Serve.Context, r.Serve.Lanes, r.Serve.Pool, r.Serve.Images, len(r.Files)
	if e.Lanes == 0 {
		e.Lanes = 1
	}
	if e.Pool == 0 {
		e.Pool = e.Context * e.Lanes
	}
	pi, _ := r.Agent["pi"].(map[string]any)
	if pi == nil {
		// A built-in recipe leaves the agent's entry to the catalog in the binary.
		if m, ok := modelcatalog.Builtin(r.Model); ok {
			pi = m.Pi
		}
	}
	e.Thinking = pi["reasoning"] == true
	repos := map[string]bool{}
	for _, f := range r.Files {
		if !repos[f.Repo] {
			repos[f.Repo] = true
			e.Repos = append(e.Repos, f.Repo)
		}
	}
	return e, nil
}

// reflow joins the lines of a paragraph that models.toml wraps at 100
// columns, keeping blank lines between paragraphs: the app wraps text to
// its own width.
func reflow(text string) string {
	paras := strings.Split(strings.TrimSpace(text), "\n\n")
	for i, p := range paras {
		paras[i] = strings.Join(strings.Fields(p), " ")
	}
	return strings.Join(paras, "\n\n")
}

// pinned checks that a recipe names exact files: every file at a commit,
// with its size and a checksum. A catalog recipe that followed a branch
// would install files nobody here tried.
func pinned(r *recipe.Recipe) error {
	if len(r.Files) == 0 {
		return errors.New("it names no files")
	}
	for _, f := range r.Files {
		if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(f.Revision) {
			return fmt.Errorf("%s: not pinned to a commit", f.Path)
		}
		if f.Size <= 0 || (f.SHA256 == "" && f.GitOID == "") {
			return fmt.Errorf("%s: no size or checksum", f.Path)
		}
	}
	return nil
}
