package recipe

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/outback-yak/groundstop/internal/hf"
)

// A runtime is a program that serves models. Only a runtime names a
// program to run: a recipe gives it values (numbers, choices and flags from
// the runtime's allow-list), so a recipe can come from anywhere without
// being code (docs/research/models-design.md, section 6).
//
// The built-in runtimes are llama.cpp and Splash's M1/M2 fork, each with
// the versions this binary knows by checksum, and "external", a server the
// user runs. A user runtime (<state>/runtimes/<name>.toml) is a program and
// an argument template; it is code, so it runs only once the user has
// trusted it as it is (TrustRuntime).

// Version is one release of a built-in runtime.
type Version struct {
	Version string
	// URL is the release archive (a .tar.gz) and SHA256 its checksum.
	URL, SHA256 string
	// Engine is the program inside the install, relative to its root, and
	// EngineSHA256 its checksum, by which an existing install is recognised
	// (InstallFrom).
	Engine, EngineSHA256 string
	// Strip removes leading folders of the archive's paths; Locate, when
	// set, makes the folder holding that file the install's root.
	Strip  int
	Locate string
	// Note is said when the version is installed or updated to.
	Note string
	// MinMacOS is the oldest macOS it runs on, such as "26.4".
	MinMacOS string
}

// Runtime is a built-in or user runtime.
type Runtime struct {
	Name  string
	About string
	// Versions are newest first. A user runtime has none.
	Versions []Version
	// KV are the KV cache types the runtime takes; the first is the default.
	KV []string
	// Drafts are the speculative decoding kinds it takes.
	Drafts []string
	// Extra is the allow-list of flags a recipe may add, with the number of
	// values each takes.
	Extra map[string]int
	// Arches are the model architectures it is known to serve; nil means
	// it is asked (llama.cpp's own list is inside its library).
	Arches []string
	// External is a server the user runs: no program, no files.
	External bool
	// User runtimes: the program and its argument template, or Like, the
	// built-in runtime whose arguments the program takes (another build of
	// llama.cpp, say).
	Program string
	Args    []string
	Like    string
	File    string // where it was read from
	build   func(in BuildInput) ([]string, error)
}

// BuildInput is what a runtime turns into a command line.
type BuildInput struct {
	Root    string // the runtime's install
	Recipe  *Recipe
	Port    int
	Weights func(f FileRef) string // where a file of the recipe is on disk
}

// IsUser reports whether the runtime comes from a file of the user's.
func (rt *Runtime) IsUser() bool { return rt.File != "" }

// Builtins are the runtimes this binary knows.
func Builtins() []*Runtime { return []*Runtime{llamaCPP(), splashM1(), external()} }

func llamaCPP() *Runtime {
	return &Runtime{
		Name:  "llama.cpp",
		About: "ggml-org's llama-server, the prebuilt macOS arm64 release.",
		Versions: []Version{{
			Version: "b13026",
			URL:     "https://github.com/ggml-org/llama.cpp/releases/download/b13026/llama-b13026-bin-macos-arm64.tar.gz",
			SHA256:  "e7bb0d234c079100e505f66b9cbad1673eff3d353019f1088246131bbc9fc8e4",
			Engine:  "llama-server", EngineSHA256: "4f93ed7028b726f0df2db407d81621d939c7afff92625abd48ae1bba8f74bed6",
			Locate: "llama-server",
			Note:   "Qwen4 MTP fixes #33702 and #33778.",
		}},
		KV:     []string{"f16", "bf16", "q8_0", "q5_1", "q5_0", "q4_1", "q4_0"},
		Drafts: []string{"none", "mtp", "dflash", "dflash2", "ngram"},
		Extra: map[string]int{
			"--lazy-mode": 1, "-ot": 1, "--override-tensor": 1, "--reasoning-format": 1, "-ngld": 1,
			"--spec-draft-sampling": 1, "-ub": 1, "-b": 1, "--cache-ram": 1, "--no-reasoning-preserve": 0,
			"--no-mmap": 0, "--mlock": 0, "-mmdev": 1, "--threads": 1, "-t": 1,
		},
		build: buildLlama,
	}
}

func splashM1() *Runtime {
	return &Runtime{
		Name:  "splash-m1",
		About: "paperniuk's M1/M2 fork of Inco AI's Splash engine (unofficial). Official Splash needs an M3 or newer.",
		Versions: []Version{
			{
				Version: "1.9.1-m1",
				URL:     "https://github.com/paperniuk/splash/releases/download/1.9.1-m1/splash-1.9.1-m1-arm64-macos26.tar.gz",
				SHA256:  "9d12028bcb455cd5c3fda364be2c904c10576499db23e9bd368026b5da3b1289",
				Engine:  "engine/splash", EngineSHA256: "5f41bbd124438809b6a3cae374abbd9e5e94f21630fc5716e1c3219a6358bd24",
				Strip: 1, MinMacOS: "26.4",
				Note: "Upstream 1.9.0/1.9.1: on an M2 Max, 10% faster Qwen4 decode than 1.8.1-m1 and 27% less wait on a cold 39K-token prompt.",
			},
			{
				Version: "1.8.1-m1",
				URL:     "https://github.com/paperniuk/splash/releases/download/1.8.1-m1/splash-1.8.1-m1-arm64-macos26.tar.gz",
				SHA256:  "02c24b1e423ddecc2d8efffab2fe6424ed37bef848a5a317b27709911d153db6",
				Engine:  "engine/splash", EngineSHA256: "cc03c353b4c93d9f82f704c73f1340a8d3a7f8a761baa4669d997a1a06c3795d",
				Strip: 1, MinMacOS: "26.4",
				Note: "Upstream 1.8.0/1.8.1: faster Qwen4 decode, Inco's DFlash2 draft, nvfp4 KV, better cache reuse, --strict-thinking.",
			},
			{
				Version: "1.7.7-m1",
				URL:     "https://github.com/paperniuk/splash/releases/download/1.7.7-m1/splash-1.7.7-m1-arm64-macos26.tar.gz",
				SHA256:  "81d82add18263a8cbe487519361edafbec955fb1344f58cb7a0fcbe5152704f2",
				Engine:  "engine/splash", EngineSHA256: "2828572a72224143b3b9e64023895649a23b54fdcb1b0d5877547baea7d8358f",
				Strip: 1, MinMacOS: "26.4",
			},
		},
		KV:     []string{"int8", "bf16", "nvfp4"},
		Drafts: []string{"none", "dflash2"},
		Extra: map[string]int{
			"--ple-memory": 1, "--prefill-bound-scope": 1, "--strict-thinking": 1, "--gpu-share": 1, "--verify-rows": 1,
			"--expert-memory": 1, "--idle-release": 1, "--weights": 1, "--activations": 1, "--max-cache-disk": 1,
		},
		Arches: []string{"qwen4exp", "qwen35", "qwen35moe", "qwen3next", "qwen38", "inkling2", "bonsai"},
		build:  buildSplash,
	}
}

func external() *Runtime {
	return &Runtime{
		Name:     "external",
		About:    "A model server you run yourself, such as Ollama or LM Studio. Groundstop talks to it and never starts or stops it.",
		External: true,
	}
}

// safeValue is what a value of an allowed flag may look like: no path, no
// shell, no option of its own.
var safeValue = regexp.MustCompile(`^[A-Za-z0-9_.=:,|*+%-]{1,200}$`)

// checkExtra validates flags a recipe adds against the runtime's list.
func (rt *Runtime) checkExtra(extra []string) error {
	for i := 0; i < len(extra); i++ {
		n, ok := rt.Extra[extra[i]]
		if !ok {
			allowed := make([]string, 0, len(rt.Extra))
			for k := range rt.Extra {
				allowed = append(allowed, k)
			}
			sort.Strings(allowed)
			return fmt.Errorf("serve.extra: %q is not a flag a recipe may give %s (allowed: %s)", extra[i], rt.Name, strings.Join(allowed, " "))
		}
		for k := 0; k < n; k++ {
			i++
			if i >= len(extra) {
				return fmt.Errorf("serve.extra: %s needs a value", extra[i-1-k])
			}
			if !safeValue.MatchString(extra[i]) || strings.HasPrefix(extra[i], "-") && extra[i] != "-1" {
				return fmt.Errorf("serve.extra: %q is not a value Groundstop passes on (letters, digits and _.=:,|*+%%- only)", extra[i])
			}
		}
	}
	return nil
}

func buildLlama(in BuildInput) ([]string, error) {
	r := in.Recipe
	s := r.Serve
	model := in.Weights(r.Role("model")[0])
	argv := []string{filepath.Join(in.Root, "llama-server"),
		"-m", model, "--alias", r.Model, "--host", "127.0.0.1", "--port", strconv.Itoa(in.Port),
		"-ngl", "99", "-fa", "on", "-ctk", s.KV, "-ctv", s.KV, "--jinja", "--metrics"}
	if s.Lanes > 1 {
		argv = append(argv, "-c", strconv.Itoa(s.Pool), "-np", strconv.Itoa(s.Lanes), "--kv-unified", "--kv-unified-per-slot", strconv.Itoa(s.Context))
	} else {
		argv = append(argv, "-c", strconv.Itoa(s.Context))
	}
	// llama-server's host prompt cache is off unless the recipe asks for
	// one. It defaults to 8 GiB of memory that no figure of the recipe
	// counts, and it hands one conversation's cached prompt to another
	// (docs/THREAT-MODEL.md, I7), with one lane as with several.
	if !contains(s.Extra, "--cache-ram") {
		argv = append(argv, "--cache-ram", "0")
	}
	var types []string
	switch s.Draft {
	case "mtp":
		types = append(types, "draft-mtp")
	case "dflash", "dflash2":
		drafts := r.Role("draft")
		if len(drafts) == 0 {
			return nil, fmt.Errorf("serve.draft is %q but the recipe has no file with role \"draft\"", s.Draft)
		}
		types = append(types, "draft-"+s.Draft)
		argv = append(argv, "-md", in.Weights(drafts[0]))
	}
	if s.Ngram || s.Draft == "ngram" {
		types = append(types, "ngram-mod")
	}
	if len(types) > 0 {
		argv = append(argv, "--spec-type", strings.Join(types, ","), "--spec-draft-n-max", strconv.Itoa(s.DraftMax))
		if s.Draft != "ngram" && s.Draft != "none" {
			argv = append(argv, "--spec-draft-sampling", "probabilistic")
		}
	}
	if s.Images {
		mm := r.Role("mmproj")
		if len(mm) == 0 {
			return nil, errors.New("serve.images is on but the recipe has no file with role \"mmproj\"")
		}
		// A whole image must fit one micro-batch (non-causal attention).
		argv = append(argv, "--mmproj", in.Weights(mm[0]), "-ub", "2048", "-b", "4096")
	}
	argv = append(argv, samplerFlags(s)...)
	return append(argv, s.Extra...), nil
}

func samplerFlags(s Serve) []string {
	var out []string
	add := func(flag string, v *float64) {
		if v != nil {
			out = append(out, flag, strconv.FormatFloat(*v, 'f', -1, 64))
		}
	}
	add("--temp", s.Temperature)
	add("--top-p", s.TopP)
	if s.TopK != nil {
		out = append(out, "--top-k", strconv.Itoa(*s.TopK))
	}
	add("--min-p", s.MinP)
	return out
}

func buildSplash(in BuildInput) ([]string, error) {
	r := in.Recipe
	s := r.Serve
	models := r.Role("model")
	argv := []string{"/usr/bin/env", "PYTHONDONTWRITEBYTECODE=1",
		filepath.Join(in.Root, "python", "bin", "python3"), "-u", filepath.Join(in.Root, "install", "launcher.py"), "serve",
		"--model", models[0].Repo, "--model-dir", filepath.Dir(in.Weights(models[0])),
		"--offline", "--host", "127.0.0.1", "--port", strconv.Itoa(in.Port),
		"--max-context", strconv.Itoa(s.Context),
		"--served-model-name", r.Model, "--announce-served-name",
		"--max-concurrent-requests", strconv.Itoa(s.Lanes),
		"--kv-format", s.KV}
	if s.Draft == "dflash2" {
		drafts := r.Role("draft")
		if len(drafts) == 0 {
			return nil, errors.New("serve.draft is \"dflash2\" but the recipe has no file with role \"draft\"")
		}
		argv = append(argv, "--draft-model", filepath.Dir(in.Weights(drafts[0])))
	}
	if s.Images {
		mm := r.Role("mmproj")
		if len(mm) == 0 {
			return nil, errors.New("serve.images is on but the recipe has no file with role \"mmproj\"")
		}
		argv = append(argv, "--mmproj", in.Weights(mm[0]))
	} else {
		argv = append(argv, "--language-only")
	}
	return append(argv, s.Extra...), nil
}

// placeholder matches {name} in a user runtime's template.
var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)

func (rt *Runtime) buildUser(in BuildInput) ([]string, error) {
	r := in.Recipe
	values := map[string]string{
		"port": strconv.Itoa(in.Port), "context": strconv.Itoa(r.Serve.Context), "lanes": strconv.Itoa(r.Serve.Lanes),
		"pool": strconv.Itoa(r.Serve.Pool), "kv": r.Serve.KV, "served_name": r.Model, "draft_max": strconv.Itoa(r.Serve.DraftMax),
	}
	for _, role := range []string{"model", "draft", "mmproj"} {
		if files := r.Role(role); len(files) > 0 {
			values[role] = in.Weights(files[0])
			values[role+"_dir"] = filepath.Dir(in.Weights(files[0]))
		}
	}
	argv := []string{rt.Program}
	for _, a := range rt.Args {
		if a == "{extra}" {
			argv = append(argv, r.Serve.Extra...)
			continue
		}
		var missing string
		out := placeholder.ReplaceAllStringFunc(a, func(m string) string {
			k := m[1 : len(m)-1]
			v, ok := values[k]
			if !ok {
				missing = k
			}
			return v
		})
		if missing != "" {
			return nil, fmt.Errorf("the runtime %s's argument %q needs {%s}, which this recipe does not give", rt.Name, a, missing)
		}
		argv = append(argv, out)
	}
	return argv, nil
}

// Build returns the command line that serves a recipe.
func (rt *Runtime) Build(in BuildInput) ([]string, error) {
	if rt.External {
		return nil, nil
	}
	if rt.IsUser() && rt.Like == "" {
		return rt.buildUser(in)
	}
	argv, err := rt.build(in)
	if err == nil && rt.IsUser() {
		// The built-in arguments, given to the user's program.
		argv[0] = rt.Program
	}
	return argv, err
}

// ---- Runtimes on disk ----

// Runtimes knows where runtimes are installed, which version of each is
// in use, and the user's own runtimes.
type Runtimes struct {
	// Data is Groundstop's data directory; installs are in Data/runtimes.
	Data string
	// State is Groundstop's state directory; pins, trust and user runtimes
	// are in State/runtimes.
	State string
}

func (rs Runtimes) installDir(name, version string) string {
	return filepath.Join(rs.Data, "runtimes", name+"-"+version)
}

func (rs Runtimes) pinFile() string   { return filepath.Join(rs.State, "runtimes", "pins.json") }
func (rs Runtimes) trustFile() string { return filepath.Join(rs.State, "runtimes", "trusted.json") }

// Load returns the built-in runtimes and the user's own, and for each of
// the user's files that cannot be used, why, by the file's name without
// ".toml". A file that cannot be used takes nothing else with it: the
// other runtimes, and the models served by them, are there as before.
func (rs Runtimes) Load() (out []*Runtime, bad map[string]error, err error) {
	out = Builtins()
	bad = map[string]error{}
	dir := filepath.Join(rs.State, "runtimes")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	taken := map[string]string{}
	for _, b := range out {
		taken[b.Name] = "a built-in runtime"
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".toml") || e.IsDir() {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".toml")
		path := filepath.Join(dir, e.Name())
		rt, err := readUserRuntime(path)
		if err == nil {
			if by, ok := taken[rt.Name]; ok {
				err = fmt.Errorf("%q is the name of %s", rt.Name, by)
			}
		}
		if err != nil {
			if !strings.Contains(err.Error(), path) {
				err = fmt.Errorf("%s: %w", path, err)
			}
			bad[stem] = err
			continue
		}
		taken[rt.Name] = "the runtime of " + path
		out = append(out, rt)
	}
	return out, bad, nil
}

// All returns the built-in runtimes and those of the user's that can be
// used, by name. Load says which of the user's cannot.
func (rs Runtimes) All() ([]*Runtime, error) {
	out, _, err := rs.Load()
	return out, err
}

// Find returns a runtime by name.
func (rs Runtimes) Find(name string) (*Runtime, error) {
	all, bad, err := rs.Load()
	if err != nil {
		return nil, err
	}
	for _, rt := range all {
		if rt.Name == name {
			return rt, nil
		}
	}
	if why, ok := bad[name]; ok {
		return nil, fmt.Errorf("the runtime %q cannot be used: %w", name, why)
	}
	return nil, fmt.Errorf("there is no runtime named %q; see: groundstop runtime ls", name)
}

var runtimeName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,40}$`)

func readUserRuntime(path string) (*Runtime, error) {
	var f struct {
		Name    string         `toml:"name"`
		About   string         `toml:"about"`
		Program string         `toml:"program"`
		Args    []string       `toml:"args"`
		KV      []string       `toml:"kv"`
		Drafts  []string       `toml:"drafts"`
		Extra   map[string]int `toml:"extra"`
		Arches  []string       `toml:"arches"`
		Like    string         `toml:"like"`
	}
	meta, err := toml.DecodeFile(path, &f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if u := meta.Undecoded(); len(u) > 0 {
		return nil, fmt.Errorf("%s: %s is not a setting this version knows", path, u[0])
	}
	if f.Name == "" {
		f.Name = strings.TrimSuffix(filepath.Base(path), ".toml")
	}
	if !runtimeName.MatchString(f.Name) {
		return nil, fmt.Errorf("%s: %q is not a runtime name", path, f.Name)
	}
	if !filepath.IsAbs(f.Program) {
		return nil, fmt.Errorf("%s: program must be an absolute path", path)
	}
	if f.Like != "" {
		// Another build of a built-in runtime: the same arguments, KV types,
		// drafts and allowed flags, with this program.
		if f.Like != "llama.cpp" {
			return nil, fmt.Errorf("%s: like = %q: only \"llama.cpp\" can be named, for another build of llama-server", path, f.Like)
		}
		base := llamaCPP()
		if len(f.Args) > 0 || len(f.KV) > 0 || len(f.Drafts) > 0 || len(f.Extra) > 0 {
			return nil, fmt.Errorf("%s: with like = %q the arguments are %s's: leave out args, kv, drafts and extra", path, f.Like, f.Like)
		}
		if f.About == "" {
			f.About = "Your own build of " + base.Name + "."
		}
		return &Runtime{Name: f.Name, About: f.About, Program: f.Program, Like: f.Like, KV: base.KV, Drafts: base.Drafts,
			Extra: base.Extra, Arches: f.Arches, File: path, build: base.build}, nil
	}
	if len(f.KV) == 0 {
		f.KV = []string{"f16"}
	}
	if len(f.Drafts) == 0 {
		f.Drafts = []string{"none"}
	}
	return &Runtime{Name: f.Name, About: f.About, Program: f.Program, Args: f.Args, KV: f.KV, Drafts: f.Drafts, Extra: f.Extra, Arches: f.Arches, File: path}, nil
}

// userDigest is what trusting a user runtime trusts: its file and its
// program, as they are now.
func userDigest(rt *Runtime) (string, error) {
	h := sha256.New()
	for _, p := range []string{rt.File, rt.Program} {
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00", p)
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (rs Runtimes) readJSON(p string, into any) {
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, into)
	}
}

func (rs Runtimes) writeJSON(p string, v any) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Trusted reports whether a user runtime runs: the user trusted its file
// and program as they are now.
func (rs Runtimes) Trusted(rt *Runtime) bool {
	if !rt.IsUser() {
		return true
	}
	d, err := userDigest(rt)
	if err != nil {
		return false
	}
	var trusted map[string]string
	rs.readJSON(rs.trustFile(), &trusted)
	return trusted[rt.Name] == d
}

// TrustRuntime records that the user lets a user runtime run, as its file
// and program are now. A change to either asks again.
func (rs Runtimes) TrustRuntime(rt *Runtime) error {
	if !rt.IsUser() {
		return nil
	}
	d, err := userDigest(rt)
	if err != nil {
		return err
	}
	trusted := map[string]string{}
	rs.readJSON(rs.trustFile(), &trusted)
	trusted[rt.Name] = d
	return rs.writeJSON(rs.trustFile(), trusted)
}

// Pinned returns the version of a built-in runtime in use: the one the
// user pinned, else the newest installed, else "".
func (rs Runtimes) Pinned(rt *Runtime) string {
	if rt.IsUser() || rt.External {
		return ""
	}
	pins := map[string]string{}
	rs.readJSON(rs.pinFile(), &pins)
	if v := pins[rt.Name]; v != "" && rt.version(v) != nil {
		return v
	}
	for _, v := range rt.Versions {
		if rs.Installed(rt, v.Version) {
			return v.Version
		}
	}
	return ""
}

// Pin sets the version of a runtime in use.
func (rs Runtimes) Pin(rt *Runtime, version string) error {
	if rt.version(version) == nil {
		return fmt.Errorf("%s has no version %q this binary knows", rt.Name, version)
	}
	pins := map[string]string{}
	rs.readJSON(rs.pinFile(), &pins)
	pins[rt.Name] = version
	return rs.writeJSON(rs.pinFile(), pins)
}

// Want returns the version a start or a pull needs: the pinned one, or the
// newest known.
func (rs Runtimes) Want(rt *Runtime) string {
	if v := rs.Pinned(rt); v != "" {
		return v
	}
	if len(rt.Versions) > 0 {
		return rt.Versions[0].Version
	}
	return ""
}

func (rt *Runtime) version(v string) *Version {
	for i := range rt.Versions {
		if rt.Versions[i].Version == v {
			return &rt.Versions[i]
		}
	}
	return nil
}

// Root returns where a version is installed.
func (rs Runtimes) Root(rt *Runtime, version string) string {
	if rt.IsUser() {
		return filepath.Dir(rt.Program)
	}
	return rs.installDir(rt.Name, version)
}

// EnginePath is the program of an installed version; it is among a
// provider's files, so a missing runtime shows as not installed.
func (rs Runtimes) EnginePath(rt *Runtime, version string) string {
	if rt.IsUser() {
		return rt.Program
	}
	v := rt.version(version)
	if v == nil {
		return ""
	}
	return filepath.Join(rs.installDir(rt.Name, version), filepath.FromSlash(v.Engine))
}

// Installed reports whether a version is installed.
func (rs Runtimes) Installed(rt *Runtime, version string) bool {
	p := rs.EnginePath(rt, version)
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// InstalledVersions lists the versions on disk, newest first.
func (rs Runtimes) InstalledVersions(rt *Runtime) []string {
	var out []string
	for _, v := range rt.Versions {
		if rs.Installed(rt, v.Version) {
			out = append(out, v.Version)
		}
	}
	return out
}

// Install downloads a version, checks the archive's checksum and unpacks
// it. It never runs anything from the archive.
func (rs Runtimes) Install(ctx context.Context, rt *Runtime, version string, log io.Writer) error {
	v := rt.version(version)
	if v == nil {
		return fmt.Errorf("%s has no version %q this binary knows", rt.Name, version)
	}
	if err := checkMacOS(v.MinMacOS); err != nil {
		return fmt.Errorf("%s %s: %w", rt.Name, version, err)
	}
	if rs.Installed(rt, version) {
		return nil
	}
	tmp, err := os.MkdirTemp(filepath.Join(rs.Data), ".runtime-*")
	if err != nil {
		if err := os.MkdirAll(rs.Data, 0o755); err != nil {
			return err
		}
		if tmp, err = os.MkdirTemp(rs.Data, ".runtime-*"); err != nil {
			return err
		}
	}
	defer os.RemoveAll(tmp)
	fmt.Fprintf(log, "downloading %s\n", v.URL)
	archive := filepath.Join(tmp, "archive.tar.gz")
	if err := fetch(ctx, v.URL, archive); err != nil {
		return err
	}
	if got, err := hf.SHA256File(archive); err != nil {
		return err
	} else if got != v.SHA256 {
		return fmt.Errorf("%s: sha256 %s, not %s; not installed", v.URL, got, v.SHA256)
	}
	unpacked := filepath.Join(tmp, "root")
	if err := untar(archive, unpacked, v.Strip); err != nil {
		return err
	}
	root := unpacked
	if v.Locate != "" {
		found := ""
		_ = filepath.WalkDir(unpacked, func(p string, d os.DirEntry, err error) error {
			if err == nil && found == "" && !d.IsDir() && d.Name() == v.Locate {
				found = filepath.Dir(p)
			}
			return nil
		})
		if found == "" {
			return fmt.Errorf("%s: no %s in the archive", v.URL, v.Locate)
		}
		root = found
	}
	return rs.place(rt, v, root, log)
}

// InstallFrom installs a version from a folder that holds it already, such
// as one a script unpacked, recognised by its program's checksum. Files
// are linked when they are on the same disk, else copied.
func (rs Runtimes) InstallFrom(rt *Runtime, dir string, log io.Writer) (string, error) {
	for _, v := range rt.Versions {
		p := filepath.Join(dir, filepath.FromSlash(v.Engine))
		got, err := hf.SHA256File(p)
		if err != nil {
			continue
		}
		if got != v.EngineSHA256 {
			continue
		}
		if rs.Installed(rt, v.Version) {
			return v.Version, nil
		}
		return v.Version, rs.place(rt, &v, dir, log)
	}
	return "", fmt.Errorf("%s holds no %s version this binary knows (by its program's checksum)", dir, rt.Name)
}

// place puts an unpacked runtime at its install folder and checks its
// program.
func (rs Runtimes) place(rt *Runtime, v *Version, root string, log io.Writer) error {
	dest := rs.installDir(rt.Name, v.Version)
	partial := dest + ".partial"
	os.RemoveAll(partial)
	if err := copyTree(root, partial); err != nil {
		os.RemoveAll(partial)
		return err
	}
	engine := filepath.Join(partial, filepath.FromSlash(v.Engine))
	got, err := hf.SHA256File(engine)
	if err != nil {
		os.RemoveAll(partial)
		return fmt.Errorf("%s %s: no %s in the release", rt.Name, v.Version, v.Engine)
	}
	if got != v.EngineSHA256 {
		os.RemoveAll(partial)
		return fmt.Errorf("%s %s: its program's sha256 is %s, not %s", rt.Name, v.Version, got, v.EngineSHA256)
	}
	os.RemoveAll(dest)
	if err := os.Rename(partial, dest); err != nil {
		return err
	}
	fmt.Fprintf(log, "installed %s %s in %s\n", rt.Name, v.Version, dest)
	return nil
}

// Remove deletes an installed version.
func (rs Runtimes) Remove(rt *Runtime, version string) error {
	if rt.version(version) == nil {
		return fmt.Errorf("%s has no version %q", rt.Name, version)
	}
	return os.RemoveAll(rs.installDir(rt.Name, version))
}

func fetch(ctx context.Context, u, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "groundstop")
	// Given up when the server goes quiet (hf.Do): an install would wait
	// for ever otherwise.
	resp, err := hf.Do(http.DefaultClient, req, 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 4<<30)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// untar unpacks a .tar.gz into dest, refusing paths and links that leave it.
func untar(archive, dest string, strip int) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		parts := strings.Split(strings.TrimPrefix(filepath.ToSlash(h.Name), "./"), "/")
		if len(parts) <= strip {
			continue
		}
		rel := filepath.Clean(filepath.Join(parts[strip:]...))
		if rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			if rel == "." {
				continue
			}
			return fmt.Errorf("the archive has a path outside it: %s", h.Name)
		}
		target := filepath.Join(dest, rel)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, io.LimitReader(tr, 4<<30)); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			link := h.Linkname
			resolved := filepath.Clean(filepath.Join(filepath.Dir(rel), link))
			if filepath.IsAbs(link) || strings.HasPrefix(resolved, "..") {
				return fmt.Errorf("the archive has a link outside it: %s -> %s", h.Name, link)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			os.Remove(target)
			if err := os.Symlink(link, target); err != nil {
				return err
			}
		}
	}
}

// copyTree copies a folder, linking regular files when it can and keeping
// symbolic links as links.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			if os.Link(p, target) == nil {
				return nil
			}
			return copyFile(p, target, info.Mode().Perm())
		}
		return nil
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// checkMacOS refuses a release that needs a newer macOS than this one.
var macOSVersion = func() string {
	b, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err != nil {
		return ""
	}
	m := regexp.MustCompile(`<key>ProductVersion</key>\s*<string>([0-9.]+)</string>`).FindSubmatch(b)
	if m == nil {
		return ""
	}
	return string(m[1])
}

func checkMacOS(min string) error {
	if min == "" || runtime.GOOS != "darwin" {
		return nil
	}
	have := macOSVersion()
	if have == "" || versionLess(have, min) {
		return fmt.Errorf("needs macOS %s or newer; this Mac runs %s", min, have)
	}
	return nil
}

func versionLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// Supports says whether a runtime serves an architecture: "yes", "no" or
// "unknown". llama.cpp keeps the names of its architectures as strings in
// its library, so an installed llama.cpp is asked by looking for the name.
func (rs Runtimes) Supports(rt *Runtime, arch string) string {
	if arch == "" || rt.External {
		return "unknown"
	}
	if rt.Arches != nil {
		for _, a := range rt.Arches {
			if a == arch {
				return "yes"
			}
		}
		return "unknown"
	}
	if rt.IsUser() {
		return "unknown"
	}
	v := rs.Pinned(rt)
	if v == "" {
		return "unknown"
	}
	needle := append(append([]byte{0}, arch...), 0)
	root := rs.installDir(rt.Name, v)
	found := false
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if found || !(strings.HasPrefix(e.Name(), "libllama") || e.Name() == "llama-server") {
			continue
		}
		p := filepath.Join(root, e.Name())
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		b, err := os.ReadFile(p)
		if err == nil && bytes.Contains(b, needle) {
			found = true
		}
	}
	if found {
		return "yes"
	}
	return "no"
}
