package hostconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	// No file: the defaults of SPEC 13.1.
	cfg, err := Load(path)
	if err != nil || cfg.Web.Port != 4781 || cfg.Web.IdleTimeout != 30*time.Minute || cfg.Web.SessionLifetime != 12*time.Hour {
		t.Fatalf("defaults: %+v, %v", cfg, err)
	}

	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Tables of parts that are not built yet are left alone.
	write("[providers.local]\nkind = \"openai-chat\"\n\n[models]\ndefault = \"qwen4s\"\n\n[web]\nport = 5000\nidle_timeout = \"5m\"\nsession_lifetime = \"1h\"\n")
	cfg, err = Load(path)
	if err != nil || cfg.Web.Port != 5000 || cfg.Web.IdleTimeout != 5*time.Minute || cfg.Web.SessionLifetime != time.Hour || cfg.Models.Default != "qwen4s" {
		t.Fatalf("configured: %+v, %v", cfg, err)
	}

	for content, want := range map[string]string{
		"[web]\nprot = 5000\n":               "web.prot",
		"[web]\nport = 70000\n":              "web.port",
		"[web]\nport = \"4781\"\n":           "web.port",
		"[web]\nidle_timeout = 30\n":         "web.idle_timeout",
		"[web]\nidle_timeout = \"soon\"\n":   "web.idle_timeout",
		"[web]\nsession_lifetime = \"1s\"\n": "web.session_lifetime",
		"web = 3\n":                          "web must be a table",
		"[models]\ndefualt = \"qwen4s\"\n":   "models.defualt",
		"[models]\ndefault = \"Qwen 4\"\n":   "models.default",
		"[models]\ndefault = 4\n":            "models.default",
		"models = \"qwen4s\"\n":              "models must be a table",
		"[web\n":                             "config.toml",
	} {
		write(content)
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want one naming %q", content, err, want)
		}
	}
}

// The driver's parts are those of the data directory unless config.toml
// names another place for one.
func TestGondolinDefaults(t *testing.T) {
	data := t.TempDir()
	t.Setenv("GROUNDSTOP_DATA_DIR", data)
	path := filepath.Join(t.TempDir(), "config.toml")

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Gondolin
	if g.Gondolind != filepath.Join(data, "engine", "gondolind") || g.BaseDisk != filepath.Join(data, "images", "base.img") ||
		g.AgentDir != filepath.Join(data, "agent") || g.Kernel != filepath.Join(data, "guest", "kernel") || g.PiModels != "" {
		t.Fatalf("defaults: %+v", g)
	}
	if len(g.Missing()) != 0 {
		t.Errorf("missing: %v", g.Missing())
	}

	if err := os.WriteFile(path, []byte("[gondolin]\nbase_disk = \"/elsewhere/base.img\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil || cfg.Gondolin.BaseDisk != "/elsewhere/base.img" || cfg.Gondolin.AgentDir != filepath.Join(data, "agent") {
		t.Fatalf("one part elsewhere: %+v, %v", cfg.Gondolin, err)
	}
}

func TestDataDir(t *testing.T) {
	t.Setenv("GROUNDSTOP_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "/xdg/data")
	if got := DataDir(); got != "/xdg/data/groundstop" {
		t.Errorf("XDG_DATA_HOME: %q", got)
	}
	// A relative path is not a place: it is passed over.
	t.Setenv("XDG_DATA_HOME", "relative")
	t.Setenv("HOME", "/home/someone")
	if got := DataDir(); got != "/home/someone/.local/share/groundstop" {
		t.Errorf("home: %q", got)
	}
	t.Setenv("GROUNDSTOP_DATA_DIR", "/chosen/")
	if got := DataDir(); got != "/chosen" {
		t.Errorf("GROUNDSTOP_DATA_DIR: %q", got)
	}
}

// SPEC 8.1: the [naming] table, read and written in place.
func TestNamingMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	mode := func() string {
		t.Helper()
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Naming.Mode
	}
	if got := mode(); got != NamingModel {
		t.Errorf("default mode %q", got)
	}

	// No file: the table is the whole file.
	if err := SetNamingMode(path, NamingTask); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "[naming]\nmode = \"task\"\n" {
		t.Errorf("a new file:\n%s", data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("a new file is %v", fi.Mode().Perm())
	}

	// The rest of the file stays as it was written.
	mine := "# mine\n[web]\nport = 0\n\n[naming]   # how sandboxes are named\n# mode = \"model\"\nmode = \"task\"\n\n[providers.local]\nkind = \"openai-chat\"\n"
	if err := os.WriteFile(path, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetNamingMode(path, NamingFolder); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != strings.Replace(mine, "mode = \"task\"\n", "mode = \"folder\"\n", 1) || mode() != NamingFolder {
		t.Errorf("a line replaced:\n%s", data)
	}
	// A table without the key gets it under its header; a file without the table, at its end.
	for before, after := range map[string]string{
		"[naming]\n[web]\nport = 0\n": "[naming]\nmode = \"model\"\n[web]\nport = 0\n",
		"[web]\nport = 0":             "[web]\nport = 0\n\n[naming]\nmode = \"model\"\n",
	} {
		if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SetNamingMode(path, NamingModel); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(path); string(data) != after {
			t.Errorf("from %q: %q, want %q", before, data, after)
		}
	}

	// Refused: a mode this version does not know, and an edit that would
	// leave the file unreadable. Neither changes it.
	if err := SetNamingMode(path, "never"); err == nil {
		t.Error("an unknown mode was written")
	}
	broken := "naming = { mode = \"task\" }\n"
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetNamingMode(path, NamingModel); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("an inline table: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != broken {
		t.Errorf("a refused edit changed the file: %q", data)
	}
	for content, want := range map[string]string{
		"[naming]\nmode = \"often\"\n": "naming.mode",
		"[naming]\nmodel = \"x\"\n":    "naming.model",
		"naming = 3\n":                 "naming must be a table",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", content, err, want)
		}
	}
	// The configuration and the lock its edits hold, and no temporary file.
	if entries, _ := os.ReadDir(dir); len(entries) != 2 || entries[0].Name() != "config.toml" || entries[1].Name() != "config.toml.lock" {
		t.Errorf("files left behind: %v", entries)
	}
}
