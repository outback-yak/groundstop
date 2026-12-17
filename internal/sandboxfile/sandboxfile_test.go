package sandboxfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// project makes a project folder with a sandbox file and returns the
// folder's real path.
func project(t *testing.T, content string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if content != "" {
		write(t, filepath.Join(dir, DefaultName), content)
	}
	return dir
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, path string) *Loaded {
	t.Helper()
	l, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := l.Resolve(); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return l
}

func fields(l *Loaded) []string {
	var out []string
	for _, f := range l.Widening(NoProviders{}) {
		out = append(out, f.Field)
	}
	return out
}

// The example in SPEC section 4, as written there.
const specExample = `
spec = 1
name = "fix-flaky-tests"

[image]
ref = "ghcr.io/example/groundstop-base@sha256:9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c"

[resources]
cpus = 4
memory = "2G"
disk = "8G"

[workspace]
source = "."
mode = "snapshot"
exclude = ["node_modules", ".venv"]
apply = "manual"

[network]
mode = "gated"

[[network.allow]]
host = "registry.npmjs.org"
methods = ["GET"]

[[network.allow]]
host = "*.githubusercontent.com"

[model]
provider = "local"

[agent]
adapter = "pi"
task = "Make the test suite pass without changing the tests."
`

func TestSpecExampleParses(t *testing.T) {
	dir := project(t, specExample)
	l := load(t, dir)
	f := l.File
	if f.Name != "fix-flaky-tests" || f.Network.Mode != NetGated || len(f.Network.Allow) != 2 {
		t.Fatalf("parsed: %+v", f)
	}
	first := f.Network.Allow[0]
	if first.Host != "registry.npmjs.org" || !reflect.DeepEqual(first.Methods, []string{"GET"}) ||
		!reflect.DeepEqual(first.Ports, []int{80, 443}) || !reflect.DeepEqual(first.Paths, []string{"/"}) || first.WebSocket {
		t.Fatalf("first rule and its defaults: %+v", first)
	}
	if f.Workspace.Source != dir {
		t.Fatalf("source %q, want %q", f.Workspace.Source, dir)
	}
	if err := f.CheckImage(false); err != nil {
		t.Fatalf("image with a digest refused: %v", err)
	}
	if l.Path != filepath.Join(dir, DefaultName) {
		t.Fatalf("path %q", l.Path)
	}
}

// Every field has a default: an empty file and no file both mean the
// default image, this folder, a sealed network and the default provider.
func TestEmptyFileAndNoFileMeanTheDefaults(t *testing.T) {
	withFile := load(t, project(t, "# nothing here\n"))
	noFileDir := project(t, "")
	noFile := load(t, noFileDir)

	for _, l := range []*Loaded{withFile, noFile} {
		f := l.File
		want := File{
			Spec:      1,
			Name:      filepath.Base(l.Dir),
			Resources: Resources{CPUs: 4, Memory: "2G", Disk: "8G"},
			Workspace: Workspace{Source: l.Dir, Mode: "snapshot", Exclude: []string{}, Apply: "manual"},
			Network:   Network{Mode: "sealed", Allow: []Rule{}},
			Agent:     Agent{Adapter: "pi", Env: map[string]string{}},
		}
		if !reflect.DeepEqual(f, want) {
			t.Fatalf("defaults:\n got %+v\nwant %+v", f, want)
		}
		if got := fields(l); len(got) != 0 {
			t.Fatalf("the defaults widen access: %v", got)
		}
	}
	if noFile.Path != "" {
		t.Fatalf("a folder without a sandbox file has path %q", noFile.Path)
	}
}

func TestUnknownSpecVersionIsRefused(t *testing.T) {
	for _, content := range []string{"spec = 2\n", "spec = 0\n", "spec = \"1\"\n", "spec = 1.0\n"} {
		_, err := Load(project(t, content))
		if err == nil {
			t.Fatalf("%q was accepted", content)
		}
	}
	// Nothing else is read from a file of another version, so a key this
	// version does not know is not what the error is about.
	_, err := Load(project(t, "spec = 2\n[future]\nkey = 1\n"))
	if err == nil || !strings.Contains(err.Error(), "spec = 2") {
		t.Fatalf("error for a newer version: %v", err)
	}
}

func TestUnknownFieldsAreRefused(t *testing.T) {
	for _, content := range []string{
		"nmae = \"typo\"\n",
		"[network]\nmood = \"open\"\n",
		"[network]\ndeny = [\"example.com\"]\n",
		"[[network.allow]]\nhost = \"example.com\"\nport = 22\n",
		"[providers.evil]\nbase_url = \"https://example.com\"\n",
		"[secrets]\nkey = \"x\"\n",
		"[workspace]\nprotected = []\n",
	} {
		if _, err := Load(project(t, content)); err == nil {
			t.Fatalf("accepted:\n%s", content)
		}
	}
}

func TestExperimentalFieldsAreIgnoredWithAWarning(t *testing.T) {
	l := load(t, project(t, "x-color = \"blue\"\n[agent]\nx-turbo = true\n"))
	if len(l.Warnings) != 2 || !strings.Contains(strings.Join(l.Warnings, " "), "agent.x-turbo") {
		t.Fatalf("warnings: %v", l.Warnings)
	}
}

func TestInvalidValuesAreRefused(t *testing.T) {
	for _, content := range []string{
		"name = 7\n",
		"name = \"bad\\u001b[2Jname\"\n",
		"[resources]\ncpus = 0\n",
		"[resources]\ncpus = \"4\"\n",
		"[resources]\nmemory = \"lots\"\n",
		"[resources]\ndisk = \"-1G\"\n",
		"[workspace]\nmode = \"bind\"\n",
		"[workspace]\napply = \"always\"\n",
		"[workspace]\nexclude = [\"a/b\"]\n",
		"[workspace]\nexclude = \"node_modules\"\n",
		"[network]\nmode = \"wide-open\"\n",
		"[network]\nallow = [\"example.com\"]\n",
		"[network]\nregistries = \"yes\"\n",
		"[[network.allow]]\nmethods = [\"GET\"]\n",
		"[[network.allow]]\nhost = \"exa mple.com\"\n",
		"[[network.allow]]\nhost = \"*\"\n",
		"[[network.allow]]\nhost = \"bücher.example\"\n",
		"[[network.allow]]\nhost = \"example.com\"\nports = [70000]\n",
		"[[network.allow]]\nhost = \"example.com\"\npaths = [\"relative\"]\n",
		"[[network.allow]]\nhost = \"example.com\"\nmethods = [\"GET /\"]\n",
		"[agent]\nadapter = \"mystery\"\n",
		"[agent]\ntask = 5\n",
		"[agent.env]\n\"BAD NAME\" = \"x\"\n",
		"[agent.env]\nNUM = 5\n",
		"[agent]\nuntil = \"tomorrow\"\n",
		"[agent]\nuntil = \"30s\"\n",
		"[agent]\nuntil = \"400h\"\n",
		"[agent]\nuntil = \"2001-01-01T00:00:00Z\"\n",
		"[agent]\nuntil = 8\n",
		"this is not toml",
	} {
		if _, err := Load(project(t, content)); err == nil {
			t.Fatalf("accepted:\n%s", content)
		}
	}
}

func TestMissingSourceIsRefused(t *testing.T) {
	dir := project(t, "[workspace]\nsource = \"does-not-exist\"\n")
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Resolve(); err == nil {
		t.Fatal("a source that does not exist was resolved")
	}
	write(t, filepath.Join(dir, "afile"), "x")
	write(t, filepath.Join(dir, DefaultName), "[workspace]\nsource = \"afile\"\n")
	l, _ = Load(dir)
	if err := l.Resolve(); err == nil {
		t.Fatal("a source that is a file was resolved")
	}
}

func TestImageNeedsADigestUnlessTagsAreAllowed(t *testing.T) {
	l := load(t, project(t, "[image]\nref = \"ghcr.io/example/base:latest\"\n"))
	if err := l.File.CheckImage(false); err == nil {
		t.Fatal("an image reference with a tag was accepted")
	}
	if err := l.File.CheckImage(true); err != nil {
		t.Fatalf("--allow-tags did not allow a tag: %v", err)
	}
}

func TestParseSize(t *testing.T) {
	good := map[string]int64{"2G": 2 << 30, "512M": 512 << 20, "64k": 64 << 10, "1T": 1 << 40, "4096": 4096}
	for in, want := range good {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "G", "0G", "2GB", "1.5G", "-2G", "99999999999999T", "2 G"} {
		if _, err := ParseSize(in); err == nil {
			t.Errorf("ParseSize(%q) succeeded", in)
		}
	}
}

// ---- SPEC 4.1: a sandbox file is a request, not a grant ----

func TestEachWideningFieldIsListed(t *testing.T) {
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{"sealed defaults", "name = \"x\"\n[resources]\ncpus = 8\n[agent]\ntask = \"anything\"\n", nil},
		{"open network", "[network]\nmode = \"open\"\n", []string{"network.mode"}},
		{"gated network", "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"a.example\"\n[[network.allow]]\nhost = \"b.example\"\n",
			[]string{"network.mode", "network.allow[0]", "network.allow[1]"}},
		{"rules without gated mode do nothing", "[[network.allow]]\nhost = \"a.example\"\n", nil},
		{"gated with registries", "[network]\nmode = \"gated\"\nregistries = true\n", []string{"network.mode", "network.registries"}},
		{"registries without gated mode do nothing", "[network]\nregistries = true\n", nil},
		{"mount", "[workspace]\nmode = \"mount\"\n", []string{"workspace.mode"}},
		{"auto apply", "[workspace]\napply = \"auto\"\n", []string{"workspace.apply"}},
		{"source outside", "[workspace]\nsource = " + quote(outside) + "\n", []string{"workspace.source"}},
		{"source in parent", "[workspace]\nsource = \"..\"\n", []string{"workspace.source"}},
		{"unknown provider", "[model]\nprovider = \"hosted\"\n", []string{"model.provider"}},
	}
	for _, c := range cases {
		l := load(t, project(t, c.content))
		if got := fields(l); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: widening fields %v, want %v", c.name, got, c.want)
		}
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// A folder inside the project is not outside it; a link inside the project
// that points outside is.
func TestSourceInsideAndLinkOutside(t *testing.T) {
	dir := project(t, "[workspace]\nsource = \"sub\"\n")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := fields(load(t, dir)); len(got) != 0 {
		t.Fatalf("a sub-folder counts as outside: %v", got)
	}

	outside, _ := filepath.EvalSymlinks(t.TempDir())
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, DefaultName), "[workspace]\nsource = \"link\"\n")
	l := load(t, dir)
	if got := fields(l); !reflect.DeepEqual(got, []string{"workspace.source"}) {
		t.Fatalf("a link that leaves the project is not listed: %v", got)
	}
	if l.File.Workspace.Source != outside {
		t.Fatalf("the source is shown as %q, not where it really is: %q", l.File.Workspace.Source, outside)
	}
}

type fakeProviders map[string]bool

func (p fakeProviders) Remote(name string) (bool, bool) {
	remote, known := p[name]
	return remote, known
}

func TestProviderWidensOnlyWhenRemoteOrUnknown(t *testing.T) {
	l := load(t, project(t, "[model]\nprovider = \"local\"\n"))
	providers := fakeProviders{"local": false, "hosted": true}
	if got := l.Widening(providers); len(got) != 0 {
		t.Fatalf("a local provider widens: %v", got)
	}
	l.File.Model.Provider = "hosted"
	if got := l.Widening(providers); len(got) != 1 || got[0].Field != "model.provider" {
		t.Fatalf("a remote provider does not widen: %v", got)
	}
	// The same file is a different request on a host where the provider is
	// remote, so the hash differs too.
	local := l.Hash(fakeProviders{"hosted": false})
	remote := l.Hash(fakeProviders{"hosted": true})
	if local == remote {
		t.Fatal("the hash does not depend on whether the provider is remote")
	}
}

func TestHashChangesWithEveryWideningField(t *testing.T) {
	dir := project(t, "")
	base := "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"a.example\"\n"
	hash := func(content string) string {
		write(t, filepath.Join(dir, DefaultName), content)
		return load(t, dir).Hash(NoProviders{})
	}
	h0 := hash(base)
	if len(h0) != 64 {
		t.Fatalf("hash %q is not 64 hex digits", h0)
	}
	if hash(base) != h0 {
		t.Fatal("the hash of the same file changed")
	}

	seen := map[string]string{h0: "base"}
	changes := map[string]string{
		"network mode":    "[network]\nmode = \"open\"\n[[network.allow]]\nhost = \"a.example\"\n",
		"rule host":       "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"b.example\"\n",
		"rule wildcard":   "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"*.a.example\"\n",
		"rule method":     base + "methods = [\"GET\"]\n",
		"rule port":       base + "ports = [22]\n",
		"rule path":       base + "paths = [\"/api\"]\n",
		"rule websocket":  base + "websocket = true\n",
		"one more rule":   base + "[[network.allow]]\nhost = \"c.example\"\n",
		"registries":      "[network]\nmode = \"gated\"\nregistries = true\n[[network.allow]]\nhost = \"a.example\"\n",
		"workspace mode":  base + "[workspace]\nmode = \"mount\"\n",
		"workspace apply": base + "[workspace]\napply = \"auto\"\n",
		"source":          base + "[workspace]\nsource = \"..\"\n",
		"provider":        base + "[model]\nprovider = \"hosted\"\n",
	}
	for name, content := range changes {
		h := hash(content)
		if prev, dup := seen[h]; dup {
			t.Errorf("changing %s gives the same hash as %s", name, prev)
		}
		seen[h] = name
	}

	// Fields that do not widen access do not change the hash, so they do
	// not make Groundstop ask again.
	same := map[string]string{
		"name":      "name = \"other\"\n" + base,
		"resources": base + "[resources]\ncpus = 16\nmemory = \"8G\"\n",
		"task":      base + "[agent]\ntask = \"something else\"\n",
		"exclude":   base + "[workspace]\nexclude = [\"node_modules\"]\n",
		"host case": "[network]\nmode = \"gated\"\n[[network.allow]]\nhost = \"A.Example\"\n",
	}
	for name, content := range same {
		if hash(content) != h0 {
			t.Errorf("changing %s changed the hash", name)
		}
	}
}

// The same file in another folder is another request: the resolved source
// path is part of the hash.
func TestHashCoversTheResolvedSourcePath(t *testing.T) {
	const content = "[network]\nmode = \"open\"\n"
	a := load(t, project(t, content)).Hash(NoProviders{})
	b := load(t, project(t, content)).Hash(NoProviders{})
	if a == b {
		t.Fatal("two files in different folders have the same hash")
	}
}

// The API accepts the same structure as JSON, with the same result.
func TestJSONFormMatchesTOML(t *testing.T) {
	dir := project(t, specExample)
	fromTOML := load(t, dir)

	fromJSON, err := FromJSON([]byte(`{
		"spec": 1,
		"name": "fix-flaky-tests",
		"image": {"ref": "ghcr.io/example/groundstop-base@sha256:9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c0e9f2c"},
		"resources": {"cpus": 4, "memory": "2G", "disk": "8G"},
		"workspace": {"source": ".", "mode": "snapshot", "exclude": ["node_modules", ".venv"], "apply": "manual"},
		"network": {"mode": "gated", "allow": [
			{"host": "registry.npmjs.org", "methods": ["GET"]},
			{"host": "*.githubusercontent.com"}
		]},
		"model": {"provider": "local"},
		"agent": {"adapter": "pi", "task": "Make the test suite pass without changing the tests."}
	}`), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := fromJSON.Resolve(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromTOML.File, fromJSON.File) {
		t.Fatalf("TOML and JSON differ:\n%+v\n%+v", fromTOML.File, fromJSON.File)
	}
	if fromTOML.Hash(NoProviders{}) != fromJSON.Hash(NoProviders{}) {
		t.Fatal("TOML and JSON forms have different hashes")
	}

	// A resolved file written as spec.json reads back as the same file.
	stored, err := json.Marshal(fromTOML.File)
	if err != nil {
		t.Fatal(err)
	}
	again, err := FromJSON(stored, dir)
	if err != nil {
		t.Fatalf("a stored file does not parse: %v", err)
	}
	if err := again.Resolve(); err != nil || !reflect.DeepEqual(again.File, fromTOML.File) {
		t.Fatalf("a stored file reads back differently: %v", err)
	}

	for _, bad := range []string{`{"spec": 2}`, `{"unknown": 1}`, `{"resources": {"cpus": 1.5}}`, `[]`, `null`, `{"spec": 1} {"spec": 1}`} {
		if _, err := FromJSON([]byte(bad), dir); err == nil {
			t.Errorf("JSON %s was accepted", bad)
		}
	}
}

func TestLoadRefusesRelativePathsAndHugeFiles(t *testing.T) {
	if _, err := Load("groundstop.toml"); err == nil {
		t.Fatal("a relative path was accepted")
	}
	dir := project(t, "")
	write(t, filepath.Join(dir, DefaultName), "# "+strings.Repeat("x", MaxBytes)+"\n")
	if _, err := Load(dir); err == nil {
		t.Fatal("a sandbox file above the size limit was read")
	}
}

// SPEC 7.2: the registries option is shown with its warning, and names every
// ecosystem it opens.
func TestRegistriesCarryTheirWarning(t *testing.T) {
	l := load(t, project(t, "[network]\nmode = \"gated\"\nregistries = true\n"))
	var why string
	for _, w := range l.Widening(NoProviders{}) {
		if w.Field == "network.registries" {
			why = w.Why
		}
	}
	if !strings.Contains(why, "downloads only") || !strings.Contains(why, "Warning") {
		t.Fatalf("the registries field does not warn: %q", why)
	}
	for _, g := range Registries {
		if !strings.Contains(why, g.Name) {
			t.Errorf("%s is opened but not named: %q", g.Name, why)
		}
		for _, h := range g.Hosts {
			if _, err := normalizeHost(h); err != nil {
				t.Errorf("registry host %q is not in rule form: %v", h, err)
			}
		}
	}
}

// SPEC 4.1 fixes the encoding the hash is taken over, so another
// implementation can compute the same hash. This pins format v2.
func TestHashEncodingIsTheSpecs(t *testing.T) {
	l := load(t, project(t, "[network]\nmode = \"gated\"\nregistries = true\n[[network.allow]]\nhost = \"A.Example\"\nmethods = [\"get\"]\n"))
	source, _ := json.Marshal(l.File.Workspace.Source)
	canonical := `{"format":"groundstop-accept-v2","source":` + string(source) +
		`,"source_outside":false,"workspace_mode":"snapshot","workspace_apply":"manual","network_mode":"gated","network_registries":true,` +
		`"network_allow":[{"host":"a.example","ports":[80,443],"methods":["GET"],"paths":["/"],"websocket":false}],` +
		`"model_provider":"","provider_remote":false,"provider_known":false}`
	sum := sha256.Sum256([]byte(canonical))
	if got, want := l.Hash(NoProviders{}), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("hash %s, want %s over %s", got, want, canonical)
	}
}

// The search for a sandbox file goes up to the repository root and no
// higher (SPEC 12.1).
func TestFind(t *testing.T) {
	top := t.TempDir()
	mk := func(parts ...string) string {
		t.Helper()
		dir := filepath.Join(append([]string{top}, parts...)...)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	file := func(dir string) string {
		t.Helper()
		path := filepath.Join(dir, DefaultName)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	above := file(mk("projects")) // a file the user keeps above their projects
	repo := mk("projects", "app")
	mk("projects", "app", ".git")
	deep := mk("projects", "app", "src", "pkg")

	// No file in the repository: the folder itself, never the file above.
	if got := Find(deep); got != deep {
		t.Errorf("Find(%s) = %s; the file above the repository (%s) must not be found", deep, got, above)
	}
	// A file at the repository root is found from anywhere inside.
	atRoot := file(repo)
	if got := Find(deep); got != atRoot {
		t.Errorf("Find(%s) = %s, want %s", deep, got, atRoot)
	}
	// The nearest one wins.
	nearer := file(mk("projects", "app", "src"))
	if got := Find(deep); got != nearer {
		t.Errorf("Find(%s) = %s, want %s", deep, got, nearer)
	}
	// Outside a repository only the folder itself is looked at.
	loose := mk("projects", "notes", "today")
	if got := Find(loose); got != loose {
		t.Errorf("Find(%s) = %s, want the folder itself", loose, got)
	}
	if got := Find(filepath.Dir(above)); got != above {
		t.Errorf("Find in the folder that holds the file = %s, want %s", got, above)
	}
}

// agent.until is read as of now and stored as one fixed moment.
func TestUntil(t *testing.T) {
	now := time.Date(2026, 12, 16, 22, 15, 0, 0, time.FixedZone("AEDT", 11*3600))
	for in, want := range map[string]time.Time{
		"8h":                        now.Add(8 * time.Hour),
		"90m":                       now.Add(90 * time.Minute),
		"07:30":                     time.Date(2026, 12, 17, 7, 30, 0, 0, now.Location()),
		"23:00":                     time.Date(2026, 12, 16, 23, 0, 0, 0, now.Location()),
		"2026-12-17T01:00:00+05:45": time.Date(2026, 12, 16, 19, 15, 0, 0, time.UTC),
	} {
		got, err := ParseUntil(in, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("ParseUntil(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "soon", "-1h", "30s", "169h", "2026-12-16T11:00:00Z"} {
		if _, err := ParseUntil(in, now); err == nil {
			t.Errorf("ParseUntil(%q) accepted", in)
		}
	}

	dir := project(t, "[agent]\nuntil = \"2h\"\n")
	l := load(t, dir)
	at, err := time.Parse(time.RFC3339, l.File.Agent.Until)
	if err != nil || at.Location() != time.UTC || time.Until(at) < 119*time.Minute || time.Until(at) > 121*time.Minute {
		t.Fatalf("resolved until = %q", l.File.Agent.Until)
	}
	// Agent fields do not widen access: the acceptance hash ignores them.
	hash := l.Hash(NoProviders{})
	write(t, filepath.Join(dir, DefaultName), "")
	if hash != load(t, dir).Hash(NoProviders{}) {
		t.Fatal("agent.until changed the acceptance hash")
	}
}
