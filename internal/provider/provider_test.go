package provider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/outback-yak/groundstop/internal/hostconfig"
)

var local = Provider{
	Name: "local", Kind: KindOpenAIChat, BaseURL: "http://127.0.0.1:8080",
	Command: []string{"/opt/models/serve.sh", "qwen4", `a "quoted" arg\`},
}

var hosted = Provider{
	Name: "hosted", Kind: KindOpenAIChat, BaseURL: "https://api.example.com/v1", Remote: true,
	Model: "example-large", Secret: "keychain:groundstop/hosted",
}

func TestValidate(t *testing.T) {
	for _, p := range []Provider{local, hosted, {Name: "lan-box", Kind: KindOpenAIChat, BaseURL: "http://localhost:1234"}} {
		if err := p.Validate(); err != nil {
			t.Errorf("%s: %v", p.Name, err)
		}
	}
	change := func(p Provider, fn func(*Provider)) Provider { fn(&p); return p }
	for want, p := range map[string]Provider{
		"provider name":     change(local, func(p *Provider) { p.Name = "Local Model" }),
		"kind":              change(local, func(p *Provider) { p.Kind = "anthropic" }),
		"http or https":     change(local, func(p *Provider) { p.BaseURL = "file:///etc/passwd" }),
		"user name":         change(hosted, func(p *Provider) { p.BaseURL = "https://key@api.example.com" }),
		"remote = true":     change(hosted, func(p *Provider) { p.Remote = false }),
		"never the secret":  change(hosted, func(p *Provider) { p.Secret = "sk-live-1234" }),
		"cannot have":       change(hosted, func(p *Provider) { p.Command = []string{"/bin/true"} }),
		"absolute path":     change(local, func(p *Provider) { p.Command = []string{"serve.sh"} }),
		"control character": change(local, func(p *Provider) { p.Model = "a\nb" }),
	} {
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error naming %q, got %v", want, err)
		}
	}
	// A machine on the local network is not this computer.
	lan := Provider{Name: "lan", Kind: KindOpenAIChat, BaseURL: "http://192.168.1.20:8080"}
	if err := lan.Validate(); err == nil {
		t.Error("a provider on another machine passed as local")
	}
}

// Adding and removing a provider changes that provider's lines and nothing
// else: the file is the user's, comments included.
func TestAddAndRemoveLeaveTheRestAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	const mine = "# my settings\n[web]\nport = 5000 # moved off the default\n"
	if err := os.WriteFile(path, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	if list, err := Load(path); err != nil || len(list) != 0 {
		t.Fatalf("a file without providers: %v, %v", list, err)
	}

	for _, p := range []Provider{local, hosted} {
		if err := Add(path, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := Add(path, local); !errors.Is(err, ErrExists) {
		t.Errorf("adding a name twice: %v", err)
	}
	list, err := Load(path)
	if err != nil || len(list) != 2 || list[0].Name != "hosted" || list[1].Name != "local" {
		t.Fatalf("after two adds: %+v, %v", list, err)
	}
	// What was written reads back exactly, quotes and backslashes included.
	if got, _ := Find(list, "local"); strings.Join(got.Command, "|") != strings.Join(local.Command, "|") || got.Remote {
		t.Errorf("local read back as %+v", got)
	}
	if got, _ := Find(list, "hosted"); got.Secret != hosted.Secret || got.Model != hosted.Model || !got.Remote {
		t.Errorf("hosted read back as %+v", got)
	}
	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), mine) {
		t.Errorf("adding providers changed the user's own lines:\n%s", data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("the configuration has mode %v after an edit, want 0600", fi.Mode().Perm())
	}

	// The user writes between the two, by hand.
	text := strings.Replace(string(data), "[providers.hosted]", "# the paid one\n[providers.hosted]", 1)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path, "local"); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path, "local"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing a name twice: %v", err)
	}
	data, _ = os.ReadFile(path)
	if !strings.HasPrefix(string(data), mine) || !strings.Contains(string(data), "# the paid one\n[providers.hosted]\n") ||
		strings.Contains(string(data), "serve.sh") || strings.Contains(string(data), "\n\n\n") {
		t.Errorf("after removing local:\n%s", data)
	}
	if err := Remove(path, "hosted"); err != nil {
		t.Fatal(err)
	}
	if data, _ = os.ReadFile(path); string(data) != mine {
		t.Errorf("after removing both, the file is not what the user wrote:\n%q", data)
	}
}

func TestLoadRefusesWhatItDoesNotKnow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for content, want := range map[string]string{
		"[providers.local]\nkind = \"openai-chat\"\nbase_url = \"http://127.0.0.1:1\"\nremot = true\n": "providers.local.remot",
		"[providers.far]\nkind = \"openai-chat\"\nbase_url = \"https://example.com\"\n":                "remote = true",
		"[providers.Bad_Name]\nkind = \"openai-chat\"\nbase_url = \"http://127.0.0.1:1\"\n":            "provider name",
		"[providers.x]\nkind = \"openai-chat\"\nbase_url = 5\n":                                        "providers.x",
		"[providers\n": "config.toml",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want one naming %q", content, err, want)
		}
		// A file that cannot be read has no providers, so every name is
		// unknown, and an unknown provider is treated as remote.
		if _, known := File(path).Remote("local"); known {
			t.Errorf("%q: a provider of an unreadable file is known", content)
		}
	}
	// An edit that would break the file is not written.
	good := "[providers.local]\nkind = \"openai-chat\"\nbase_url = \"http://127.0.0.1:1\"\n"
	os.WriteFile(path, []byte(good), 0o600)
	if err := Add(path, Provider{Name: "x", Kind: KindOpenAIChat, BaseURL: "nonsense"}); err == nil {
		t.Error("an invalid provider was added")
	}
	if data, _ := os.ReadFile(path); string(data) != good {
		t.Errorf("a refused edit changed the file:\n%s", data)
	}
	if remote, known := File(path).Remote("local"); remote || !known {
		t.Errorf("local: remote %v, known %v", remote, known)
	}
}

// A model's files, its download and its sizes are written, read back and
// checked like the rest.
func TestModelFiles(t *testing.T) {
	withFiles := local
	withFiles.Name = "big"
	withFiles.Files = []string{"/models/big/a.gguf", "/models/big/b.gguf"}
	withFiles.Download = []string{"/opt/scripts/download.sh", "big model"}
	withFiles.DownloadBytes = 21_300_000_000
	withFiles.MemoryBytes = 24 << 30
	if err := withFiles.Validate(); err != nil {
		t.Fatal(err)
	}
	if !withFiles.Downloadable() || local.Downloadable() {
		t.Error("Downloadable is wrong")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Add(path, withFiles); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{`files = ["/models/big/a.gguf", "/models/big/b.gguf"]`, `download = ["/opt/scripts/download.sh", "big model"]`, "download_bytes = 21300000000", "memory_bytes = 25769803776"} {
		if !strings.Contains(string(data), want+"\n") {
			t.Errorf("config.toml lacks %s:\n%s", want, data)
		}
	}
	list, err := Load(path)
	if err != nil || len(list) != 1 {
		t.Fatalf("load: %v %v", list, err)
	}
	got := list[0]
	if strings.Join(got.Files, "|") != strings.Join(withFiles.Files, "|") || strings.Join(got.Download, "|") != strings.Join(withFiles.Download, "|") ||
		got.DownloadBytes != withFiles.DownloadBytes || got.MemoryBytes != withFiles.MemoryBytes {
		t.Errorf("read back %+v", got)
	}

	change := func(p Provider, fn func(*Provider)) Provider { fn(&p); return p }
	for want, p := range map[string]Provider{
		"clean absolute path": change(withFiles, func(p *Provider) { p.Files = []string{"models/a.gguf"} }),
		"twice":               change(withFiles, func(p *Provider) { p.Files = []string{"/m/a", "/m/a"} }),
		"also name its files": change(withFiles, func(p *Provider) { p.Files = nil }),
		"download must begin": change(withFiles, func(p *Provider) { p.Download = []string{"download.sh"} }),
		"download_bytes":      change(withFiles, func(p *Provider) { p.DownloadBytes = -1 }),
		"memory_bytes":        change(withFiles, func(p *Provider) { p.MemoryBytes = 1 << 60 }),
		"remote provider":     change(hosted, func(p *Provider) { p.Files = []string{"/m/a"} }),
		"control characters":  change(withFiles, func(p *Provider) { p.Files = []string{"/m/a\n"} }),
	} {
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error naming %q, got %v", want, err)
		}
	}
	// A file written by hand is checked as strictly.
	bad := filepath.Join(t.TempDir(), "config.toml")
	_ = os.WriteFile(bad, []byte("[providers.x]\nkind = \"openai-chat\"\nbase_url = \"http://127.0.0.1:1\"\nremote = false\ndownload = [\"/bin/dl\"]\n"), 0o600)
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "files") {
		t.Errorf("a download without files was read: %v", err)
	}
}

// config.toml's [models] table names the default; All marks it, and only a
// local provider can be it.
func TestAllMarksDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(def string) {
		t.Helper()
		text := "[models]\ndefault = \"" + def + "\"\n\n" +
			"[providers.a]\nkind = \"openai-chat\"\nbase_url = \"http://127.0.0.1:8081\"\nremote = false\n\n" +
			"[providers.b]\nkind = \"openai-chat\"\nbase_url = \"http://127.0.0.1:8082\"\nremote = false\n\n" +
			"[providers.far]\nkind = \"openai-chat\"\nbase_url = \"https://api.example.com\"\nremote = true\n"
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for def, want := range map[string]string{"b": "b", "far": "", "nope": ""} {
		write(def)
		list, err := All(path)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if p, ok := Default(list); ok {
			got = p.Name
		}
		if got != want {
			t.Errorf("default %q: got %q, want %q", def, got, want)
		}
	}
}

// Edits made at the same moment each keep their change: every one reads
// the whole file and writes the whole file, so without a lock around that
// the first to write would lose what it added.
func TestEditsAtOnceAllLand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[web]\nport = 5000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const n = 24
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			errs <- Add(path, Provider{Name: fmt.Sprintf("p%02d", i), Kind: KindOpenAIChat, BaseURL: fmt.Sprintf("http://127.0.0.1:%d", 9000+i)})
		}(i)
		go func(i int) {
			defer wg.Done()
			errs <- hostconfig.SetNamingMode(path, []string{"model", "task", "folder"}[i%3])
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	list, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != n {
		t.Errorf("%d of %d providers are in the file", len(list), n)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "port = 5000") || strings.Count(string(data), "[naming]") != 1 {
		t.Errorf("the rest of the file:\n%s", data)
	}
	// Then half of them are removed at once.
	wg = sync.WaitGroup{}
	for i := 0; i < n; i += 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := Remove(path, fmt.Sprintf("p%02d", i)); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if list, err := Load(path); err != nil || len(list) != n/2 {
		t.Errorf("after removing half: %d providers, %v", len(list), err)
	}
}
