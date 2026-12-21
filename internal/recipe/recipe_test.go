package recipe

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/hf"
	"github.com/outback-yak/groundstop/internal/provider"
)

func tempStore(t *testing.T) Store {
	t.Helper()
	root := t.TempDir()
	return Store{State: filepath.Join(root, "state"), Data: filepath.Join(root, "data")}
}

func TestBuiltinsValidate(t *testing.T) {
	s := tempStore(t)
	list, bad, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 0 {
		t.Fatal(bad)
	}
	ids := map[string]bool{}
	for _, r := range list {
		ids[r.ID] = true
		if r.Source != "builtin" {
			t.Errorf("%s: source %q", r.ID, r.Source)
		}
		if _, err := r.AgentEntry(); err != nil {
			t.Errorf("%s: %v", r.ID, err)
		}
	}
	for _, id := range []string{"qwen4", "qwen4s"} {
		if !ids[id] {
			t.Errorf("no built-in %s", id)
		}
	}
}

func argv(t *testing.T, s Store, id string) []string {
	t.Helper()
	r, err := s.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	p, why := s.Provider(r, 8181)
	if why != "" && !strings.Contains(why, "not installed") {
		t.Fatalf("%s: %s", id, why)
	}
	return p.Command
}

func has(argv []string, seq ...string) bool {
	return strings.Contains(" "+strings.Join(argv, " ")+" ", " "+strings.Join(seq, " ")+" ")
}

// The commands match what scripts/serve.sh runs for the same targets.
func TestBuiltinCommands(t *testing.T) {
	s := tempStore(t)
	q := argv(t, s, "qwen4")
	for _, seq := range [][]string{
		{"--alias", "qwen4-35b-a3b"}, {"--port", "8181"}, {"-ctk", "f16", "-ctv", "f16"},
		{"-c", "131072", "-np", "3", "--kv-unified", "--kv-unified-per-slot", "131072", "--cache-ram", "0"},
		{"--spec-type", "draft-mtp,ngram-mod", "--spec-draft-n-max", "2", "--spec-draft-sampling", "probabilistic"},
		{"-ub", "2048", "-b", "4096"}, {"--lazy-mode", "on", "-ot", "per_layer_token_embd=CPU"},
		{"--temp", "1", "--top-p", "0.95", "--top-k", "20", "--min-p", "0"},
	} {
		if !has(q, seq...) {
			t.Errorf("qwen4 lacks %v:\n%v", seq, q)
		}
	}
	if !strings.HasSuffix(q[0], "runtimes/llama.cpp-b13026/llama-server") {
		t.Errorf("program %s", q[0])
	}
	if !strings.HasSuffix(q[2], "weights/unsloth/Qwen4-35B-A3B-GGUF/UD-Q4_K_XL/Qwen4-35B-A3B-UD-Q4_K_XL-00001-of-00002.gguf") {
		t.Errorf("model %s", q[2])
	}

	// The 2-bit model for small Macs: two lanes sharing one conversation's
	// worth of context, and no vision tower.
	small := argv(t, s, "qwen4-iq2xs")
	for _, seq := range [][]string{
		{"--alias", "qwen4-35b-a3b"}, {"-c", "65536", "-np", "2", "--kv-unified", "--kv-unified-per-slot", "65536", "--cache-ram", "0"},
		{"--spec-type", "draft-mtp,ngram-mod"}, {"--lazy-mode", "on", "-ot", "per_layer_token_embd=CPU"},
	} {
		if !has(small, seq...) {
			t.Errorf("qwen4-iq2xs lacks %v:\n%v", seq, small)
		}
	}
	if has(small, "--mmproj") || has(small, "-ub", "2048") {
		t.Errorf("qwen4-iq2xs is served with a vision tower:\n%v", small)
	}
	if !strings.HasSuffix(small[2], "UD-IQ2_XS/Qwen4-35B-A3B-UD-IQ2_XS-00001-of-00002.gguf") {
		t.Errorf("model %s", small[2])
	}

	sp := argv(t, s, "qwen4s")
	for _, seq := range [][]string{
		{"--model", "unsloth/Qwen4-35B-A3B-GGUF"}, {"--max-context", "400000"}, {"--max-concurrent-requests", "8"},
		{"--kv-format", "int8"}, {"--ple-memory", "off"}, {"--strict-thinking", "auto"}, {"--offline"},
	} {
		if !has(sp, seq...) {
			t.Errorf("qwen4s lacks %v:\n%v", seq, sp)
		}
	}
	if !has(sp, "--draft-model", filepath.Join(s.WeightsDir(), "incoai/Qwen4-35B-A3B-DFlash2")) {
		t.Errorf("qwen4s draft folder:\n%v", sp)
	}
	if !strings.Contains(strings.Join(sp, " "), "runtimes/splash-m1-1.8.1-m1/python/bin/python3") {
		t.Errorf("qwen4s program:\n%v", sp)
	}
}

func TestValidateRefuses(t *testing.T) {
	llama := llamaCPP()
	base := func() *Recipe {
		return &Recipe{ID: "x", Model: "x", Runtime: "llama.cpp", Files: []FileRef{{Role: "model", Repo: "a/b", Path: "m.gguf", Size: 1, SHA256: strings.Repeat("a", 64)}}}
	}
	for name, change := range map[string]func(r *Recipe){
		"shell in extra":      func(r *Recipe) { r.Serve.Extra = []string{"--threads", "$(rm -rf /)"} },
		"flag not allowed":    func(r *Recipe) { r.Serve.Extra = []string{"--model-url", "http://x"} },
		"path as value":       func(r *Recipe) { r.Serve.Extra = []string{"-ot", "/etc/passwd"} },
		"no checksum":         func(r *Recipe) { r.Files[0].SHA256 = "" },
		"path escapes":        func(r *Recipe) { r.Files[0].Path = "../x" },
		"unknown kv":          func(r *Recipe) { r.Serve.KV = "q2" },
		"pool below context":  func(r *Recipe) { r.Serve.Context, r.Serve.Pool = 8192, 4096 },
		"bad id":              func(r *Recipe) { r.ID = "Has Space" },
		"draft without file":  func(r *Recipe) { r.Serve.Draft = "dflash3" },
		"agent key not known": func(r *Recipe) { r.Agent = map[string]any{"contex_window": 5} },
	} {
		r := base()
		change(r)
		if err := r.Validate(llama); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := base().Validate(llama); err != nil {
		t.Fatalf("the base recipe: %v", err)
	}
}

// A recipe for a server the user runs names its address. Whether that
// address is on this computer decides whether a sandbox may use it without
// being asked, so an address that cannot be read is refused, and is never
// taken for a local one.
func TestExternalAddressIsNeverTakenForLocal(t *testing.T) {
	ext := external()
	base := func(url string) *Recipe {
		return &Recipe{ID: "mine", Model: "m", Runtime: "external", URL: url}
	}
	for _, url := range []string{
		"http://example.com:11434/?a=1",
		"http://user@example.com:11434",
		"http://127.0.0.1@example.com:11434",
		"http://example.com:11434/#x",
		"ftp://127.0.0.1/",
		"example.com:11434",
		"http://",
	} {
		if err := base(url).Validate(ext); err == nil {
			t.Errorf("%q was accepted as an address", url)
		}
		// A recipe that reached the store some other way is still not local.
		if p, why := tempStore(t).Provider(base(url), 0); !p.Remote || why == "" {
			t.Errorf("%q: remote %v, why %q; want a remote provider that cannot be used", url, p.Remote, why)
		}
	}
	for url, remote := range map[string]bool{
		"http://127.0.0.1:11434": false,
		"http://localhost:1234":  false,
		"http://[::1]:8080":      false,
		"http://example.com:80":  true,
		"https://10.0.0.5:8080":  true,
	} {
		if err := base(url).Validate(ext); err != nil {
			t.Errorf("%q was refused: %v", url, err)
		}
		if p, why := tempStore(t).Provider(base(url), 0); p.Remote != remote || why != "" {
			t.Errorf("%q: remote %v, why %q; want remote %v", url, p.Remote, why, remote)
		}
	}
}

func TestParseRefusesUnknown(t *testing.T) {
	if _, err := Parse([]byte("id = \"x\"\nmodle = \"y\"\n")); err == nil {
		t.Fatal("a misspelled setting was accepted")
	}
}

func TestPortsAreStable(t *testing.T) {
	s := tempStore(t)
	list, _, _ := s.Load()
	a := s.Ports(list)
	b := s.Ports(list)
	seen := map[int]string{}
	for id, p := range a {
		if b[id] != p {
			t.Errorf("%s moved from %d to %d", id, p, b[id])
		}
		if p < PortFirst || p > PortLast {
			t.Errorf("%s at %d", id, p)
		}
		if other, dup := seen[p]; dup {
			t.Errorf("%s and %s share %d", id, other, p)
		}
		seen[p] = id
	}
}

func TestProvidersMerge(t *testing.T) {
	s := tempStore(t)
	config := filepath.Join(s.State, "config.toml")
	os.MkdirAll(s.State, 0o700)
	// A provider of the configuration with a recipe's name replaces it;
	// one that names a recipe takes its command from it.
	os.WriteFile(config, []byte(`
[providers.qwen4]
kind = "openai-chat"
base_url = "http://127.0.0.1:8080"
remote = false
model = "mine"

[providers.small]
recipe = "qwen4s"
label = "My small one"
`), 0o600)
	list, err := Providers(config, s)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := provider.Find(list, "qwen4")
	if q.Model != "mine" {
		t.Errorf("the configuration's qwen4 was replaced: %+v", q)
	}
	small, ok := provider.Find(list, "small")
	if !ok || small.Label != "My small one" || small.Model != "qwen4-35b-a3b" || len(small.Files) == 0 {
		t.Errorf("small: %+v", small)
	}
	// Built-ins not downloaded are not listed.
	if _, ok := provider.Find(list, "qwen4s"); ok {
		t.Error("qwen4s is listed with no files")
	}
	// One being downloaded is.
	r, _ := s.Find("qwen4s")
	part := s.FilePath(r.Files[0]) + ".part"
	os.MkdirAll(filepath.Dir(part), 0o755)
	os.WriteFile(part, []byte("x"), 0o644)
	list, _ = Providers(config, s)
	p, ok := provider.Find(list, "qwen4s")
	if !ok || p.Problem == "" || !strings.Contains(p.Problem, "splash-m1") {
		t.Errorf("qwen4s: %+v (want a problem naming its missing runtime)", p)
	}
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestPullLinksAndIndexes(t *testing.T) {
	s := tempStore(t)
	data := []byte("model weights")
	other := t.TempDir()
	os.MkdirAll(filepath.Join(other, "deep"), 0o755)
	src := filepath.Join(other, "deep", "m.gguf")
	os.WriteFile(src, data, 0o644)
	os.WriteFile(filepath.Join(other, "decoy.gguf"), []byte("model weightz"), 0o644)
	os.MkdirAll(s.RecipeDir(), 0o700)
	// A user runtime keeps the test from installing one.
	rtDir := filepath.Join(s.State, "runtimes")
	os.MkdirAll(rtDir, 0o700)
	prog := filepath.Join(t.TempDir(), "serve")
	os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(rtDir, "mine.toml"), []byte(fmt.Sprintf("program = %q\nargs = [\"-m\", \"{model}\", \"--port\", \"{port}\", \"{extra}\"]\n", prog)), 0o600)
	recipeText := fmt.Sprintf(`id = "tiny"
model = "tiny"
runtime = "mine"
[[file]]
role = "model"
repo = "org/tiny"
path = "m.gguf"
size = %d
sha256 = %q
`, len(data), sha(data))
	os.WriteFile(filepath.Join(s.RecipeDir(), "tiny.toml"), []byte(recipeText), 0o600)
	r, err := s.Find("tiny")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Pull(context.Background(), r, PullOptions{From: []string{other}, NoDownload: true}); err != nil {
		t.Fatal(err)
	}
	if !s.Verified(r) {
		t.Fatal("not verified after a pull")
	}
	a, _ := os.Stat(src)
	b, _ := os.Stat(s.FilePath(r.Files[0]))
	if !os.SameFile(a, b) {
		t.Error("the file was copied, not linked")
	}
	// Its provider: not trusted yet, so no command.
	p, why := s.Provider(r, 8200)
	if len(p.Command) != 0 || !strings.Contains(why, "trust") {
		t.Fatalf("an untrusted runtime: %v %q", p.Command, why)
	}
	rt, _ := s.Runtimes().Find("mine")
	if err := s.Runtimes().TrustRuntime(rt); err != nil {
		t.Fatal(err)
	}
	p, why = s.Provider(r, 8200)
	if why != "" || !has(p.Command, "-m", s.FilePath(r.Files[0]), "--port", "8200") {
		t.Fatalf("trusted: %v %q", p.Command, why)
	}
	// A changed program is not trusted any more.
	os.WriteFile(prog, []byte("#!/bin/sh\necho changed\n"), 0o755)
	if _, why := s.Provider(r, 8200); why == "" {
		t.Fatal("a changed program kept its trust")
	}
	// Removing the files frees them.
	if _, err := s.RemoveFiles(r, []*Recipe{r}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.FilePath(r.Files[0])); err == nil {
		t.Fatal("the file stayed")
	}
}

func targz(t *testing.T, entries map[string]string, links map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	for name, target := range links {
		tw.WriteHeader(&tar.Header{Name: name, Linkname: target, Typeflag: tar.TypeSymlink})
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestUntarRefusesEscapes(t *testing.T) {
	for name, archive := range map[string][]byte{
		"dotdot":   targz(t, map[string]string{"top/../../evil": "x"}, nil),
		"abs link": targz(t, map[string]string{"top/ok": "x"}, map[string]string{"top/l": "/etc/passwd"}),
		"up link":  targz(t, map[string]string{"top/ok": "x"}, map[string]string{"top/l": "../../x"}),
	} {
		p := filepath.Join(t.TempDir(), "a.tar.gz")
		os.WriteFile(p, archive, 0o644)
		if err := untar(p, t.TempDir(), 1); err == nil {
			t.Errorf("%s: unpacked", name)
		}
	}
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	os.WriteFile(p, targz(t, map[string]string{"top/engine/splash": "bin"}, map[string]string{"top/engine/s": "splash"}), 0o644)
	dest := t.TempDir()
	if err := untar(p, dest, 1); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "engine", "s")); string(b) != "bin" {
		t.Fatal("the link inside was not kept")
	}
}

func TestInstallFrom(t *testing.T) {
	s := tempStore(t)
	rt := &Runtime{Name: "fake", Versions: []Version{{Version: "1", Engine: "bin/srv", EngineSHA256: sha([]byte("server"))}}}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	os.WriteFile(filepath.Join(dir, "bin", "srv"), []byte("server"), 0o755)
	rts := s.Runtimes()
	v, err := rts.InstallFrom(rt, dir, &bytes.Buffer{})
	if err != nil || v != "1" || !rts.Installed(rt, "1") {
		t.Fatalf("%q %v", v, err)
	}
	os.WriteFile(filepath.Join(dir, "bin", "srv"), []byte("other"), 0o755)
	rt.Versions[0].Version = "2"
	if _, err := rts.InstallFrom(rt, dir, &bytes.Buffer{}); err == nil {
		t.Fatal("a program with another checksum was installed")
	}
}

// ---- model add against a fake Hub ----

func ggufHeader(arch string, layers, heads, headsKV, dim uint32, ctx uint32, template string) []byte {
	return ggufTensors(arch, layers, heads, headsKV, dim, ctx, template)
}

// tensorAt is a tensor whose data begins this many bytes into a file's data.
type tensorAt struct {
	name   string
	offset uint64
}

// ggufTensors is a header followed by a list of these tensors.
func ggufTensors(arch string, layers, heads, headsKV, dim uint32, ctx uint32, template string, tensors ...tensorAt) []byte {
	var body bytes.Buffer
	n := 0
	s := func(v string) { binary.Write(&body, binary.LittleEndian, uint64(len(v))); body.WriteString(v) }
	kvStr := func(k, v string) { s(k); binary.Write(&body, binary.LittleEndian, uint32(8)); s(v); n++ }
	kvU32 := func(k string, v uint32) {
		s(k)
		binary.Write(&body, binary.LittleEndian, uint32(4))
		binary.Write(&body, binary.LittleEndian, v)
		n++
	}
	kvStr("general.architecture", arch)
	kvStr("general.name", "Tiny")
	kvU32(arch+".block_count", layers)
	kvU32(arch+".attention.head_count", heads)
	kvU32(arch+".attention.head_count_kv", headsKV)
	kvU32(arch+".embedding_length", dim)
	kvU32(arch+".attention.key_length", 128)
	kvU32(arch+".attention.value_length", 128)
	kvU32(arch+".context_length", ctx)
	kvStr("tokenizer.chat_template", template)
	for _, tensor := range tensors {
		s(tensor.name)
		binary.Write(&body, binary.LittleEndian, uint32(1))
		binary.Write(&body, binary.LittleEndian, uint64(1024))
		binary.Write(&body, binary.LittleEndian, uint32(0))
		binary.Write(&body, binary.LittleEndian, tensor.offset)
	}
	var out bytes.Buffer
	out.WriteString("GGUF")
	binary.Write(&out, binary.LittleEndian, uint32(3))
	binary.Write(&out, binary.LittleEndian, uint64(len(tensors)))
	binary.Write(&out, binary.LittleEndian, uint64(n))
	out.Write(body.Bytes())
	out.Write(make([]byte, 4096))
	return out.Bytes()
}

func TestAddFromHub(t *testing.T) {
	head := ggufHeader("llama", 32, 32, 8, 4096, 131072, "{% if enable_thinking %}<think>{% endif %}{{ tools }}")
	small := append(append([]byte{}, head...), make([]byte, 1000)...)
	big := append(append([]byte{}, head...), make([]byte, 5000)...)
	// A draft model and an importance matrix beside the quants, smaller
	// than all of them: neither is a quant, nor is its header read.
	draft := append(ggufHeader("eagle3", 1, 32, 8, 4096, 131072, ""), make([]byte, 10)...)
	files := map[string][]byte{"Tiny-Q4_K_M.gguf": small, "Tiny-Q8_0.gguf": big, "mmproj-F16.gguf": []byte("tower"),
		"eagle3-Tiny-BF16.gguf": draft, "Tiny-imatrix.gguf": []byte("not a model")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/models/org/Tiny-GGUF/revision/main":
			fmt.Fprint(w, `{"sha":"0123456789abcdef0123456789abcdef01234567"}`)
		case strings.HasPrefix(r.URL.Path, "/api/models/org/Tiny-GGUF/tree/"):
			var parts []string
			for p, b := range files {
				parts = append(parts, fmt.Sprintf(`{"type":"file","path":%q,"size":%d,"oid":"x","lfs":{"oid":%q,"size":%d}}`, p, len(b), sha(b), len(b)))
			}
			fmt.Fprint(w, "["+strings.Join(parts, ",")+"]")
		case strings.HasPrefix(r.URL.Path, "/org/Tiny-GGUF/resolve/"):
			b := files[filepath.Base(r.URL.Path)]
			http.ServeContent(w, r, "f", timeZero, bytes.NewReader(b))
		case r.URL.Path == "/api/models":
			fmt.Fprint(w, `[{"id":"org/Tiny-DFlash2-GGUF"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := tempStore(t)
	c := &hf.Client{Endpoint: srv.URL}
	res, err := s.Add(context.Background(), c, AddOptions{Repo: "org/Tiny-GGUF", MemoryBytes: 64 << 30, Lanes: 2, Context: 8192})
	if err != nil {
		t.Fatal(err)
	}
	r := res.Recipe
	if r.ID != "tiny-q8_0" || r.Model != "tiny" {
		t.Errorf("id %q model %q", r.ID, r.Model)
	}
	if !strings.HasSuffix(r.Role("model")[0].Path, "Q8_0.gguf") {
		t.Errorf("picked %s; the larger quant fits", r.Role("model")[0].Path)
	}
	if !r.Serve.Images || len(r.Role("mmproj")) != 1 {
		t.Error("the vision tower was not taken")
	}
	if r.Shape.Arch != "llama" || len(res.Quants) != 2 {
		t.Errorf("arch %q, %d quants: the draft model was taken for a quant", r.Shape.Arch, len(res.Quants))
	}
	// 8 KV heads x (128+128) x 2 bytes x 32 layers
	if r.Shape.KVBytesPerTokenF16 != 8*256*2*32 {
		t.Errorf("kv %d", r.Shape.KVBytesPerTokenF16)
	}
	pi, _ := r.Agent["pi"].(map[string]any)
	if pi["reasoning"] != true {
		t.Errorf("thinking switch not found: %v", r.Agent)
	}
	found := false
	for _, n := range res.Notes {
		found = found || strings.Contains(n, "--draft org/Tiny-DFlash2-GGUF")
	}
	if !found {
		t.Errorf("no draft suggested: %v", res.Notes)
	}
	// Little memory picks the smaller quant.
	res, err = s.Add(context.Background(), c, AddOptions{Repo: "org/Tiny-GGUF", MemoryBytes: ((1 << 30) + 8*256*2*32*16384 + int64(len(small)) + 2000) * 100 / 85, Lanes: 2, Context: 8192})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(res.Recipe.Role("model")[0].Path, "Q4_K_M.gguf") {
		t.Errorf("with little memory picked %s", res.Recipe.Role("model")[0].Path)
	}
	path, err := s.Write(res.Recipe, false)
	if err != nil {
		t.Fatal(err)
	}
	back, err := s.Find(res.Recipe.ID)
	if err != nil {
		t.Fatalf("the written recipe does not read back: %v", err)
	}
	if back.Source != path || back.Serve.Context != 8192 || len(back.Files) != len(res.Recipe.Files) {
		t.Errorf("read back %+v", back)
	}
	if e, err := back.AgentEntry(); err != nil || e.ContextWindow != 8192 {
		t.Errorf("agent entry %+v %v", e, err)
	}
}

var timeZero = time.Time{}

// hubFile is a file of a stand-in Hub: what is served of it (its header),
// and the size the Hub says it has.
type hubFile struct {
	data []byte
	size int64
}

// hubWith serves repositories of such files, and counts how often each
// file was read.
func hubWith(t *testing.T, repos map[string]map[string]hubFile) (*hf.Client, func(file string) int) {
	t.Helper()
	reads := map[string]int{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for repo, files := range repos {
			switch {
			case r.URL.Path == "/api/models/"+repo+"/revision/main":
				fmt.Fprint(w, `{"sha":"0123456789abcdef0123456789abcdef01234567"}`)
				return
			case strings.HasPrefix(r.URL.Path, "/api/models/"+repo+"/tree/"):
				var parts []string
				for p, f := range files {
					parts = append(parts, fmt.Sprintf(`{"type":"file","path":%q,"size":%d,"oid":"x","lfs":{"oid":%q,"size":%d}}`, p, f.size, sha(f.data), f.size))
				}
				fmt.Fprint(w, "["+strings.Join(parts, ",")+"]")
				return
			case strings.HasPrefix(r.URL.Path, "/"+repo+"/resolve/"):
				_, p, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"+repo+"/resolve/"), "/")
				mu.Lock()
				reads[p]++
				mu.Unlock()
				http.ServeContent(w, r, "f", timeZero, bytes.NewReader(files[p].data))
				return
			}
		}
		if r.URL.Path == "/api/models" {
			fmt.Fprint(w, `[]`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return &hf.Client{Endpoint: srv.URL}, func(file string) int {
		mu.Lock()
		defer mu.Unlock()
		return reads[file]
	}
}

// Qwen4's engram table is 11.5 GB of every quant and stays on disk under
// llama.cpp's lazy mode. Counted as memory, it made every quant too large
// for a Mac with 24 GB. model add reads which tensors a file holds, leaves
// the table out of the memory, and gives the flags that keep it on disk.
func TestAddLeavesTheEngramTableOnDisk(t *testing.T) {
	const tmpl = "{% if enable_thinking %}<think>{% endif %}{{ tools }}"
	qwen4 := func(n byte, tensors ...tensorAt) []byte {
		return append(ggufTensors("qwen4exp", 4, 16, 2, 2048, 1048576, tmpl, tensors...), n)
	}
	weights := []tensorAt{{"token_embd.weight", 0}, {"blk.0.attn_q.weight", 4096}}
	table := qwen4(0, tensorAt{"per_layer_token_embd.weight", 0})
	bigTable := qwen4(1, tensorAt{"per_layer_token_embd.weight", 0})
	c, reads := hubWith(t, map[string]map[string]hubFile{
		// Unsloth's layout: each quant in a folder, the table in a shard of
		// its own that the smaller quants share and the larger ones widen.
		"org/Q-GGUF": {
			"UD-IQ2_XS/Q-UD-IQ2_XS-00001-of-00002.gguf":   {qwen4(2, weights...), 12_954_108_000},
			"UD-IQ2_XS/Q-UD-IQ2_XS-00002-of-00002.gguf":   {table, 11_520_258_240},
			"UD-Q4_K_XL/Q-UD-Q4_K_XL-00001-of-00002.gguf": {qwen4(4, weights...), 24_719_106_144},
			"UD-Q4_K_XL/Q-UD-Q4_K_XL-00002-of-00002.gguf": {table, 11_520_258_240},
			"UD-Q8_K_XL/Q-UD-Q8_K_XL-00001-of-00002.gguf": {qwen4(8, weights...), 40_530_000_000},
			"UD-Q8_K_XL/Q-UD-Q8_K_XL-00002-of-00002.gguf": {bigTable, 21_760_000_000},
			// The weights as trained, with a table wider still: they fit
			// 96 GB once the table is left out, and are not a quantisation.
			"BF16/Q-BF16-00001-of-00002.gguf": {qwen4(9, weights...), 71_850_000_000},
			"BF16/Q-BF16-00002-of-00002.gguf": {qwen4(10, tensorAt{"per_layer_token_embd.weight", 0}), 40_960_000_000},
			// Another model file that names the same quantisation as a
			// folder does: a quant of its own, all of it held in memory.
			"Q-GSQ-UD-IQ2_XS.gguf": {qwen4(3, weights...), 13_390_000_000},
			"mmproj-F16.gguf":      {[]byte("tower"), 899_283_200},
		},
		// Quants in one file each, the table inside.
		"org/Merged-GGUF": {
			"M-Q2_K.gguf":   {qwen4(5, tensorAt{"token_embd.weight", 0}, tensorAt{"per_layer_token_embd.weight", 12_954_000_000}), 24_474_000_000},
			"M-Q4_K_M.gguf": {qwen4(6, tensorAt{"token_embd.weight", 0}, tensorAt{"per_layer_token_embd.weight", 24_719_000_000}), 36_239_000_000},
		},
	})
	s := tempStore(t)
	add := func(repo string, memory int64, opt AddOptions) *AddResult {
		t.Helper()
		opt.Repo, opt.MemoryBytes = repo, memory
		res, err := s.Add(context.Background(), c, opt)
		if err != nil {
			t.Fatalf("add %s with %d GiB: %v", repo, memory>>30, err)
		}
		return res
	}
	picked := func(res *AddResult) string { return path.Base(res.Recipe.Role("model")[0].Path) }
	notes := func(res *AddResult) string { return strings.Join(res.Notes, "\n") }

	// A Mac sold with 24 GB: models may use 21.9 GB. The 2-bit quant is
	// 13 GB of weights and 11.5 GB of table: 24.5 GB of files.
	res := add("org/Q-GGUF", 24<<30, AddOptions{Lanes: 2, Context: 32768})
	r := res.Recipe
	if picked(res) != "Q-UD-IQ2_XS-00001-of-00002.gguf" || len(r.Role("model")) != 2 {
		t.Fatalf("with 24 GB picked %v", r.Role("model"))
	}
	if got := r.Shape.OnDiskBytes; got < 11_520_000_000 || got > 11_520_258_240 {
		t.Errorf("on disk: %d bytes, want the table's 11.52 GB less its header", got)
	}
	if strings.Join(r.Serve.Extra, " ") != "--lazy-mode on -ot per_layer_token_embd=CPU" {
		t.Errorf("flags that keep the table on disk: %v", r.Serve.Extra)
	}
	// 13.0 GB of weights, 0.9 GB of vision tower, 65,536 tokens at the
	// measured 56 kB, and 1 GiB.
	want := int64(12_954_108_000 + 899_283_200 + 56000*65536 + 1<<30)
	if got := r.MemoryBytes(); got < want || got > want+1<<20 {
		t.Errorf("memory %d, want about %d", got, want)
	}
	if r.MemoryBytes() > (24<<30)*85/100 {
		t.Errorf("memory %d is more than models may use", r.MemoryBytes())
	}
	if r.Bytes() < 24_000_000_000 {
		t.Errorf("the download is %d bytes: the table is still downloaded", r.Bytes())
	}
	if r.Shape.KVBytesPerTokenF16 != 56000 {
		t.Errorf("context at %d bytes a token, want the measured 56000", r.Shape.KVBytesPerTokenF16)
	}
	for _, w := range []string{"engram table", "stays on disk", "56 kB a token"} {
		if !strings.Contains(notes(res), w) {
			t.Errorf("no note says %q:\n%s", w, notes(res))
		}
	}
	if !strings.Contains(r.Note, "stays on disk") {
		t.Errorf("the recipe's note: %q", r.Note)
	}
	// The table two quants share was read once, and the first shards of the
	// quants that were not picked not at all.
	if n := reads("UD-IQ2_XS/Q-UD-IQ2_XS-00002-of-00002.gguf") + reads("UD-Q4_K_XL/Q-UD-Q4_K_XL-00002-of-00002.gguf"); n != 1 {
		t.Errorf("the shared table was read %d times", n)
	}
	if n := reads("UD-Q4_K_XL/Q-UD-Q4_K_XL-00001-of-00002.gguf") + reads("UD-Q8_K_XL/Q-UD-Q8_K_XL-00001-of-00002.gguf"); n != 0 {
		t.Errorf("first shards of quants that were not picked were read %d times", n)
	}
	// The model file beside the folders is a quant of its own, under its
	// own name: it is not served with the folder's files, nor sized as
	// their sum.
	var names []string
	for _, q := range res.Quants {
		names = append(names, q.Name)
	}
	if strings.Join(names, " ") != "Q-GSQ-UD-IQ2_XS UD-IQ2_XS UD-Q4_K_XL UD-Q8_K_XL BF16" {
		t.Errorf("quants: %v", names)
	}
	// It is written and read back with what stays on disk.
	if _, err := s.Write(r, false); err != nil {
		t.Fatal(err)
	}
	back, err := s.Find(r.ID)
	if err != nil || back.Shape.OnDiskBytes != r.Shape.OnDiskBytes || back.MemoryBytes() != r.MemoryBytes() {
		t.Fatalf("read back: %+v, %v", back, err)
	}
	rt, _ := s.Runtimes().Find("llama.cpp")
	argv, err := rt.Build(BuildInput{Root: "/rt", Recipe: back, Port: 8300, Weights: func(f FileRef) string { return "/w/" + f.Path }})
	if err != nil || !strings.Contains(strings.Join(argv, " "), "--lazy-mode on -ot per_layer_token_embd=CPU") {
		t.Errorf("the server's command: %v, %v", argv, err)
	}

	// With the default layout, 4 lanes sharing 131,072 tokens, the model
	// fills what models may use: it is added, and the notes say that no
	// sandbox fits beside it and what leaves more.
	res = add("org/Q-GGUF", 24<<30, AddOptions{NoImages: true})
	if picked(res) != "Q-UD-IQ2_XS-00001-of-00002.gguf" || !strings.Contains(notes(res), "leaves no room for a sandbox") {
		t.Errorf("the default layout on 24 GB: %s, notes %v", picked(res), res.Notes)
	}
	// With room, nothing is said of it.
	res = add("org/Q-GGUF", 24<<30, AddOptions{Lanes: 1, Context: 32768, NoImages: true})
	if strings.Contains(notes(res), "room for a sandbox") {
		t.Errorf("notes with room for a sandbox: %v", res.Notes)
	}

	// 48 GB takes the 4-bit quant, and 96 GB the 8-bit one, whose wider
	// table stays on disk too: each quant is sized by its own files.
	res = add("org/Q-GGUF", 48<<30, AddOptions{Lanes: 2, Context: 32768})
	if picked(res) != "Q-UD-Q4_K_XL-00001-of-00002.gguf" || res.Recipe.Shape.OnDiskBytes < 11_520_000_000 {
		t.Errorf("with 48 GB picked %s, %d bytes on disk", picked(res), res.Recipe.Shape.OnDiskBytes)
	}
	res = add("org/Q-GGUF", 96<<30, AddOptions{Lanes: 2, Context: 32768})
	if picked(res) != "Q-UD-Q8_K_XL-00001-of-00002.gguf" || res.Recipe.Shape.OnDiskBytes < 21_759_000_000 {
		t.Errorf("with 96 GB picked %s, %d bytes on disk", picked(res), res.Recipe.Shape.OnDiskBytes)
	}
	// The weights as trained are there for the asking.
	res = add("org/Q-GGUF", 96<<30, AddOptions{Quant: "bf16", Lanes: 2, Context: 32768})
	if picked(res) != "Q-BF16-00001-of-00002.gguf" || res.Recipe.Shape.OnDiskBytes < 40_959_000_000 {
		t.Errorf("--quant bf16: %s, %d bytes on disk", picked(res), res.Recipe.Shape.OnDiskBytes)
	}
	// The file beside the folders, asked for by its name, has no table:
	// nothing stays on disk, and no flags are added.
	res = add("org/Q-GGUF", 64<<30, AddOptions{Quant: "Q-GSQ-UD-IQ2_XS", Lanes: 2, Context: 32768})
	if len(res.Recipe.Role("model")) != 1 || res.Recipe.Shape.OnDiskBytes != 0 || len(res.Recipe.Serve.Extra) != 0 {
		t.Errorf("a quant without the table: %v, %d bytes on disk, flags %v", res.Recipe.Role("model"), res.Recipe.Shape.OnDiskBytes, res.Recipe.Serve.Extra)
	}

	// Quants in one file each hold the table inside. Taken as held in
	// memory whole, none fits 24 GB; read, the 2-bit one does.
	res = add("org/Merged-GGUF", 24<<30, AddOptions{Lanes: 2, Context: 32768})
	if picked(res) != "M-Q2_K.gguf" || res.Recipe.Shape.OnDiskBytes < 11_500_000_000 || res.Recipe.Shape.OnDiskBytes > 11_520_000_000 {
		t.Errorf("merged files on 24 GB: %s, %d bytes on disk", picked(res), res.Recipe.Shape.OnDiskBytes)
	}

	// Only llama.cpp was measured: on another runtime the table counts.
	splash, _ := s.Runtimes().Find("splash-m1")
	if _, ok := factFor(splash, "qwen4exp"); ok {
		t.Error("the table is taken to stay on disk on Splash, which holds it in memory")
	}
	// What stays on disk cannot be more than the files.
	bad := *back
	bad.Shape.OnDiskBytes = back.Bytes() + 1
	if err := bad.Validate(rt); err == nil || !strings.Contains(err.Error(), "on_disk_bytes") {
		t.Errorf("on_disk_bytes beyond the files: %v", err)
	}
}

// One runtime file that cannot be read is that runtime's problem, and that
// of the recipes that name it. Every other model is there as before.
func TestBrokenRuntimeFileHidesNothingElse(t *testing.T) {
	s := tempStore(t)
	os.MkdirAll(s.RecipeDir(), 0o700)
	rtDir := filepath.Join(s.State, "runtimes")
	os.MkdirAll(rtDir, 0o700)
	prog := filepath.Join(t.TempDir(), "serve")
	os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(rtDir, "mine.toml"), []byte(fmt.Sprintf("program = %q\nargs = [\"-m\", \"{model}\", \"--port\", \"{port}\", \"{extra}\"]\n", prog)), 0o600)
	os.WriteFile(filepath.Join(rtDir, "broken.toml"), []byte("program = \"/bin/sh\nargs = [\n"), 0o600)
	os.WriteFile(filepath.Join(rtDir, "llama.cpp.toml"), []byte(fmt.Sprintf("name = \"llama.cpp\"\nprogram = %q\nargs = [\"{model}\"]\n", prog)), 0o600)
	recipeFor := func(id, runtime string) {
		text := fmt.Sprintf("id = %q\nmodel = %q\nruntime = %q\n[[file]]\nrole = \"model\"\nrepo = \"org/tiny\"\npath = \"m.gguf\"\nsize = 5\nsha256 = %q\n", id, id, runtime, sha([]byte("12345")))
		os.WriteFile(filepath.Join(s.RecipeDir(), id+".toml"), []byte(text), 0o600)
	}
	recipeFor("tiny", "mine")
	recipeFor("other", "broken")

	builtin, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	list, bad, err := s.Load()
	if err != nil {
		t.Fatalf("a broken runtime file made every model unreadable: %v", err)
	}
	if len(list) != len(builtin)+1 {
		t.Errorf("%d recipes, want the %d built in and tiny", len(list), len(builtin))
	}
	if _, err := s.Find("tiny"); err != nil {
		t.Errorf("a recipe of a good runtime: %v", err)
	}
	if why := bad["other"]; len(bad) != 1 || why == nil || !strings.Contains(why.Error(), `runtime "broken" cannot be used`) || !strings.Contains(why.Error(), "broken.toml") {
		t.Errorf("the recipes not used: %v", bad)
	}
	runtimes, unusable, err := s.Runtimes().Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(runtimes) != len(Builtins())+1 || len(unusable) != 2 || unusable["broken"] == nil ||
		unusable["llama.cpp"] == nil || !strings.Contains(unusable["llama.cpp"].Error(), "built-in runtime") {
		t.Errorf("%d runtimes; not used: %v", len(runtimes), unusable)
	}
	if _, err := s.Runtimes().Find("broken"); err == nil || !strings.Contains(err.Error(), "cannot be used") {
		t.Errorf("finding the broken runtime: %v", err)
	}
	if _, err := s.Runtimes().Find("mine"); err != nil {
		t.Errorf("finding the good runtime: %v", err)
	}
}

// llama-server's host prompt cache is off with one lane as with several,
// unless the recipe sets one: it is 8 GiB that no figure counts, and it
// hands one conversation's prompt to another.
func TestLlamaPromptCacheIsOff(t *testing.T) {
	rt := llamaCPP()
	build := func(extra ...string) []string {
		r := &Recipe{ID: "one", Model: "m", Runtime: "llama.cpp",
			Files: []FileRef{{Role: "model", Repo: "o/r", Path: "m.gguf", Size: 1, SHA256: strings.Repeat("a", 64)}},
			Serve: Serve{Extra: extra}}
		if err := r.Validate(rt); err != nil {
			t.Fatal(err)
		}
		argv, err := rt.Build(BuildInput{Root: "/rt", Recipe: r, Port: 8181, Weights: func(f FileRef) string { return "/w/" + f.Path }})
		if err != nil {
			t.Fatal(err)
		}
		return argv
	}
	if one := build(); !has(one, "-c", "32768", "--cache-ram", "0") {
		t.Errorf("one lane keeps a host prompt cache:\n%v", one)
	}
	own := build("--cache-ram", "1024")
	if !has(own, "--cache-ram", "1024") || has(own, "--cache-ram", "0") {
		t.Errorf("the recipe's own prompt cache was not kept:\n%v", own)
	}
}

// A measured footprint leaves out weights the runtime maps, so it raises
// a recipe's memory and never lowers it.
func TestMeasurementNeverLowersMemory(t *testing.T) {
	r := &Recipe{Files: []FileRef{{Size: 12_000_000_000}}, Serve: Serve{Pool: 65536, KV: "f16"}, Shape: Shape{KVBytesPerTokenF16: 20480}}
	estimate := r.MemoryBytes()
	if estimate < 12_000_000_000+65536*20480 {
		t.Fatalf("estimate %d leaves out the files or the KV pool", estimate)
	}
	r.Measured = &Measured{FootprintBytes: 2_500_000_000}
	if got := r.MemoryBytes(); got != estimate {
		t.Errorf("a footprint of 2.5 GB lowered the estimate from %d to %d", estimate, got)
	}
	r.Measured.FootprintBytes = estimate + 1
	if got := r.MemoryBytes(); got != estimate+1 {
		t.Errorf("a larger footprint did not raise the estimate: %d", got)
	}
	r.Memory, r.Measured.FootprintBytes = 16_920_000_000, 2_500_000_000
	if got := r.MemoryBytes(); got != 16_920_000_000 {
		t.Errorf("the recipe's own figure became %d", got)
	}
}

// A runtime file with like = "llama.cpp" is another build of llama-server:
// the built-in arguments and allowed flags, with the user's program, and
// trusted like any program of the user's.
func TestRuntimeLikeLlamaCPP(t *testing.T) {
	s := tempStore(t)
	os.MkdirAll(s.RecipeDir(), 0o700)
	rtDir := filepath.Join(s.State, "runtimes")
	os.MkdirAll(rtDir, 0o700)
	prog := filepath.Join(t.TempDir(), "my-llama-server")
	os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(rtDir, "llama-next.toml"), []byte(fmt.Sprintf("like = \"llama.cpp\"\nprogram = %q\n", prog)), 0o600)
	text := fmt.Sprintf("id = \"big\"\nmodel = \"big\"\nruntime = \"llama-next\"\n[[file]]\nrole = \"model\"\nrepo = \"org/big\"\npath = \"m.gguf\"\nsize = 5\nsha256 = %q\n"+
		"[serve]\ncontext = 4096\nlanes = 2\npool = 4096\ndraft = \"mtp\"\nngram = true\nextra = [\"--no-mmap\"]\n", sha([]byte("12345")))
	os.WriteFile(filepath.Join(s.RecipeDir(), "big.toml"), []byte(text), 0o600)

	r, err := s.Find("big")
	if err != nil {
		t.Fatal(err)
	}
	p, why := s.Provider(r, 8181)
	if !strings.Contains(why, "not trusted") || len(p.Command) != 0 {
		t.Fatalf("a program of the user's ran before it was trusted: %q %v", why, p.Command)
	}
	rt, err := s.Runtimes().Find("llama-next")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Runtimes().TrustRuntime(rt); err != nil {
		t.Fatal(err)
	}
	p, why = s.Provider(r, 8181)
	if why != "" {
		t.Fatal(why)
	}
	if p.Command[0] != prog {
		t.Errorf("program %s, want %s", p.Command[0], prog)
	}
	for _, seq := range [][]string{
		{"--alias", "big"}, {"-c", "4096", "-np", "2", "--kv-unified", "--kv-unified-per-slot", "4096", "--cache-ram", "0"},
		{"--spec-type", "draft-mtp,ngram-mod"}, {"--no-mmap"},
	} {
		if !has(p.Command, seq...) {
			t.Errorf("lacks %v:\n%v", seq, p.Command)
		}
	}

	// It takes llama.cpp's arguments as they are, and names nothing else.
	for name, body := range map[string]string{
		"args.toml":   fmt.Sprintf("like = \"llama.cpp\"\nprogram = %q\nargs = [\"{model}\"]\n", prog),
		"splash.toml": fmt.Sprintf("like = \"splash-m1\"\nprogram = %q\n", prog),
	} {
		os.WriteFile(filepath.Join(rtDir, name), []byte(body), 0o600)
	}
	_, unusable, err := s.Runtimes().Load()
	if err != nil {
		t.Fatal(err)
	}
	if unusable["args"] == nil || unusable["splash"] == nil {
		t.Errorf("runtime files that should be refused: %v", unusable)
	}
}

// The recipes the documentation hands out (docs/recipes) are valid for the
// runtime they name: "llama-next" is a build of llama.cpp of the user's.
func TestDocumentedRecipes(t *testing.T) {
	files, err := filepath.Glob("../../docs/recipes/*.toml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no documented recipes: %v", err)
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Parse(b)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if r.ID+".toml" != filepath.Base(path) {
			t.Errorf("%s: its id is %q", path, r.ID)
		}
		rt := llamaCPP()
		rt.Name = r.Runtime
		if err := r.Validate(rt); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		if r.Memory <= 0 || len(r.Agent) == 0 {
			t.Errorf("%s: a documented recipe says what it takes and what the agent is told", path)
		}
	}
}

// A recipe file (one from the model catalog) is kept as it is, comments and
// all, and replaces one of the same id only when asked to.
func TestWriteTextKeepsTheFile(t *testing.T) {
	s := tempStore(t)
	text, err := builtinFS.ReadFile("builtin/qwen4.toml")
	if err != nil {
		t.Fatal(err)
	}
	text = bytes.Replace(text, []byte(`id = "qwen4"`), []byte(`id = "qwen4-mine"`), 1)
	r, path, err := s.WriteText(text, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, text) || r.ID != "qwen4-mine" {
		t.Errorf("written %s as %q, not as it was", path, r.ID)
	}
	if _, _, err := s.WriteText(text, false); err == nil {
		t.Error("replaced a recipe without being asked")
	}
	if _, _, err := s.WriteText(text, true); err != nil {
		t.Errorf("replace: %v", err)
	}
	if _, _, err := s.WriteText([]byte("id = \"x\"\nruntime = \"nope\"\nmodel = \"x\"\n"), false); err == nil {
		t.Error("wrote a recipe for a runtime that does not exist")
	}
}
