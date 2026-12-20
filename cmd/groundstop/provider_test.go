package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/modelrunner"
)

// Model providers are added, started, stopped and removed with one command
// each, local and remote alike (SPEC 8).
func TestProviders(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("# mine\n[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	if stdout, _, code := h.cli("provider", "ls"); code != cli.ExitOK || !strings.Contains(stdout, "No model providers") {
		t.Fatalf("provider ls with none: exit %d, %s", code, stdout)
	}
	one := func(name string) api.Provider {
		t.Helper()
		stdout, _, _ := h.cli("provider", "ls", "--json")
		for _, p := range decode[api.ProviderList](t, stdout).Providers {
			if p.Name == name {
				return p
			}
		}
		t.Fatalf("no provider %q in: %s", name, stdout)
		return api.Provider{}
	}

	// A local provider, with the command that starts its model server.
	stdout, stderr, code := h.cli("provider", "add", "local", "--url", "http://"+addr, "--", h.exe, modelServer, addr)
	if code != cli.ExitOK || !strings.Contains(stdout, "groundstop provider start local") {
		t.Fatalf("provider add local: exit %d, %s%s", code, stdout, stderr)
	}
	if p := one("local"); p.Remote || p.State != modelrunner.Stopped || len(p.Command) != 3 || p.Kind != "openai-chat" {
		t.Fatalf("local after add: %+v", p)
	}
	// A remote one. Where its address is decides that it is remote.
	stdout, _, code = h.cli("provider", "add", "hosted", "--url", "https://api.example.com/v1", "--model", "example-large", "--secret", "env:EXAMPLE_KEY", "--json")
	if hosted := decode[api.Provider](t, stdout); code != cli.ExitOK || !hosted.Remote || hosted.State != api.ProviderRemote || hosted.Model != "example-large" {
		t.Fatalf("provider add hosted: exit %d, %s", code, stdout)
	}
	if _, _, code := h.cli("provider", "add", "lan", "--url", "http://192.168.1.20:8080"); code != cli.ExitOK || !one("lan").Remote {
		t.Errorf("a provider on another machine was not marked remote (exit %d)", code)
	}
	// What is refused: a secret itself, a command for a remote provider, a
	// name twice.
	for _, args := range [][]string{
		{"provider", "add", "leaky", "--url", "https://api.example.com", "--secret", "sk-live-1234"},
		{"provider", "add", "far", "--url", "https://api.example.com", "--", "/bin/true"},
		{"provider", "add", "x", "--url", "file:///etc/passwd"},
	} {
		if _, _, code := h.cli(args...); code != cli.ExitUsage {
			t.Errorf("groundstop %v exited %d, want 2", args, code)
		}
	}
	stdout, _, code = h.cli("provider", "add", "local", "--url", "http://127.0.0.1:1", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeProviderExists {
		t.Errorf("adding a name twice: exit %d, %s", code, stdout)
	}
	// The configuration is the user's file: their own lines are untouched.
	if data, _ := os.ReadFile(h.layout.ConfigFile()); !strings.HasPrefix(string(data), "# mine\n[web]\nport = 0\n") || strings.Contains(string(data), "sk-live") {
		t.Errorf("config.toml after the adds:\n%s", data)
	}

	// The provider registry is what decides whether a sandbox file needs
	// acceptance for its model: a remote provider does, a local one does not.
	if acc := h.refusal(h.project("[model]\nprovider = \"hosted\"\n")); fieldNames(acc) != "model.provider" {
		t.Errorf("a sandbox on a remote provider asks to accept: %s", fieldNames(acc))
	}
	h.started(h.project("[model]\nprovider = \"local\"\n"))

	// start: the name can be left out when one provider can be started. It
	// returns when the model is loaded.
	stdout, stderr, code = h.cli("provider", "start")
	if code != cli.ExitOK || !strings.Contains(stdout, "local is ready at http://"+addr) || !strings.Contains(stderr, "Waiting for the model to load") {
		t.Fatalf("provider start: exit %d, %s%s", code, stdout, stderr)
	}
	running := one("local")
	if running.State != modelrunner.Ready || running.PID == 0 || running.Log == "" {
		t.Fatalf("local after start: %+v", running)
	}
	if stdout, _, code := h.cli("provider", "start", "local", "--json"); code != cli.ExitOK || decode[api.Provider](t, stdout).PID != running.PID {
		t.Errorf("a second start: exit %d, %s", code, stdout)
	}
	if stdout, _, _ := h.cli("provider", "ls"); !strings.Contains(stdout, "ready") || !strings.Contains(stdout, "remote") {
		t.Errorf("provider ls:\n%s", stdout)
	}
	// A provider whose server runs is not removed.
	stdout, _, code = h.cli("provider", "rm", "local", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeProviderRunning {
		t.Errorf("removing a running provider: exit %d, %s", code, stdout)
	}
	// A remote provider has nothing to start here.
	stdout, _, code = h.cli("provider", "start", "hosted", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotStartable {
		t.Errorf("starting a remote provider: exit %d, %s", code, stdout)
	}

	// The model server outlives the daemon, like a sandbox, and the next
	// daemon finds it. Stopping the daemon says that it is left running.
	stdout, _, _ = h.cli("stop", "--json")
	if left := decode[api.DaemonStopped](t, stdout).ModelServersRunning; len(left) != 1 || left[0] != "local" {
		t.Errorf("stop does not name the model server it leaves running: %s", stdout)
	}
	h.stopDaemon()
	// It can be stopped without a daemon, and started again with one.
	if stdout, _, code := h.cli("provider", "stop"); code != cli.ExitOK || !strings.Contains(stdout, "Stopped the model server of local") || pidAlive(running.PID) {
		t.Fatalf("provider stop without a daemon: exit %d, %s", code, stdout)
	}
	if stdout, _, code := h.cli("provider", "stop", "local"); code != cli.ExitOK || !strings.Contains(stdout, "runs no model server") {
		t.Errorf("a second stop without a daemon: exit %d, %s", code, stdout)
	}
	h.startDaemon("--driver", "fake")
	if stdout, _, code := h.cli("provider", "start", "local", "--json"); code != cli.ExitOK {
		t.Fatalf("provider start after the daemon came back: exit %d, %s", code, stdout)
	}
	running = one("local")
	h.stopDaemon()
	h.startDaemon("--driver", "fake")
	if after := one("local"); after.State != modelrunner.Ready || after.PID != running.PID {
		t.Fatalf("the model server did not survive the daemon: %+v", after)
	}

	stdout, _, code = h.cli("provider", "stop", "local")
	if code != cli.ExitOK || !strings.Contains(stdout, "Stopped the model server of local") || pidAlive(running.PID) {
		t.Fatalf("provider stop: exit %d, %s", code, stdout)
	}
	if stdout, _, code := h.cli("provider", "stop", "local"); code != cli.ExitOK || !strings.Contains(stdout, "not running") {
		t.Errorf("a second stop: exit %d, %s", code, stdout)
	}

	// A model server that cannot start: the command fails and says why.
	h.cli("provider", "rm", "local")
	if _, _, code := h.cli("provider", "add", "broken", "--url", "http://"+addr, "--", "/bin/sh", "-c", "echo 'no model file at /models/x.gguf' >&2; exit 3"); code != cli.ExitOK {
		t.Fatalf("provider add broken exited %d", code)
	}
	_, stderr, code = h.cli("provider", "start", "broken")
	if code != cli.ExitFailure || !strings.Contains(stderr, "no model file at /models/x.gguf") {
		t.Errorf("starting a broken provider: exit %d, %s", code, stderr)
	}

	// rm: the providers go, the user's own lines stay.
	for _, name := range []string{"broken", "hosted", "lan"} {
		if _, stderr, code := h.cli("provider", "rm", name); code != cli.ExitOK {
			t.Errorf("provider rm %s: exit %d, %s", name, code, stderr)
		}
	}
	if stdout, _, code := h.cli("provider", "rm", "hosted", "--json"); code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotFound {
		t.Errorf("removing a provider twice: exit %d, %s", code, stdout)
	}
	if data, _ := os.ReadFile(h.layout.ConfigFile()); string(data) != "# mine\n[web]\nport = 0\n" {
		t.Errorf("config.toml after removing every provider:\n%q", data)
	}
}

// A provider's model files are downloaded with the command its
// configuration names, followed to the end, cancelled with what was
// downloaded kept, and a failure says why (docs/API.md).
func TestProviderDownload(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")
	// Downloads are processes of their own; stop any the test leaves.
	t.Cleanup(func() {
		files, _ := filepath.Glob(filepath.Join(h.layout.Models(), "*", "download", "run.json"))
		for _, file := range files {
			var rec struct{ PID int }
			if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &rec) == nil && rec.PID > 1 {
				_ = syscall.Kill(-rec.PID, syscall.SIGKILL)
			}
		}
	})
	models := t.TempDir()
	one := func(name string) api.Provider {
		t.Helper()
		stdout, _, _ := h.cli("provider", "ls", "--json")
		for _, p := range decode[api.ProviderList](t, stdout).Providers {
			if p.Name == name {
				return p
			}
		}
		t.Fatalf("no provider %q in: %s", name, stdout)
		return api.Provider{}
	}
	// add runs "provider add" with a stand-in download: a shell script.
	add := func(name, script string, extra ...string) string {
		t.Helper()
		file := filepath.Join(models, name+".gguf")
		args := append([]string{"provider", "add", name, "--url", "http://127.0.0.1:9", "--file", file,
			"--download", "/bin/sh", "--download-arg", "-c", "--download-arg", script, "--download-arg", "sh", "--download-arg", file}, extra...)
		if stdout, stderr, code := h.cli(args...); code != cli.ExitOK {
			t.Fatalf("provider add %s: exit %d, %s%s", name, code, stdout, stderr)
		}
		return file
	}

	// One that writes 4000 bytes in about a second.
	file := add("quick", `while [ "$(wc -c < "$1" 2>/dev/null || echo 0)" -lt 4000 ]; do printf %0100d 0 >> "$1"; sleep 0.02; done`,
		"--download-bytes", "4000", "--memory-bytes", "1GiB")
	if data, _ := os.ReadFile(h.layout.ConfigFile()); !strings.Contains(string(data), `files = ["`+file+`"]`) ||
		!strings.Contains(string(data), `download = ["/bin/sh", "-c", `) || !strings.Contains(string(data), "download_bytes = 4000\n") ||
		!strings.Contains(string(data), "memory_bytes = 1073741824\n") {
		t.Errorf("config.toml:\n%s", data)
	}
	if p := one("quick"); p.Installed || !p.Downloadable || p.Download == nil || p.Download.State != api.DownloadIdle || p.MemoryBytes != 1<<30 || len(p.Files) != 1 {
		t.Fatalf("before the download: %+v", p)
	}
	stdout, stderr, code := h.cli("provider", "download", "quick")
	if code != cli.ExitOK || !strings.Contains(stdout, "are all there") {
		t.Fatalf("provider download: exit %d, %s%s", code, stdout, stderr)
	}
	if p := one("quick"); !p.Installed || p.Download.State != api.DownloadDone || p.Download.BytesDone != 4000 || p.Download.BytesTotal != 4000 {
		t.Errorf("after the download: %+v %+v", p, p.Download)
	}
	if stdout, _, _ := h.cli("provider", "ls"); !strings.Contains(stdout, "installed") {
		t.Errorf("provider ls:\n%s", stdout)
	}

	// One that never ends: followed, then cancelled with its bytes kept.
	slowFile := add("slow", `while :; do printf %0100d 0 >> "$1"; sleep 0.05; done`, "--download-bytes", "100MB")
	stdout, _, code = h.cli("provider", "download", "slow", "--no-wait", "--json")
	if p := decode[api.Provider](t, stdout); code != cli.ExitOK || p.Download.State != api.DownloadRunning || p.Download.BytesTotal != 100_000_000 {
		t.Fatalf("download --no-wait: exit %d, %s", code, stdout)
	}
	var running api.Provider
	h.eventually("a speed and a time left", func() bool {
		running = one("slow")
		return running.Download.BytesPerSecond != nil && *running.Download.BytesPerSecond > 0 && running.Download.ETASeconds != nil
	})
	if stdout, _, _ := h.cli("provider", "ls"); !strings.Contains(stdout, "downloading") {
		t.Errorf("provider ls while downloading:\n%s", stdout)
	}
	stdout, _, code = h.cli("provider", "rm", "slow", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeProviderRunning {
		t.Errorf("removing a provider whose download runs: exit %d, %s", code, stdout)
	}
	stdout, _, code = h.cli("provider", "download", "slow", "--cancel", "--json")
	cancelled := decode[api.Provider](t, stdout)
	if code != cli.ExitOK || cancelled.Download.State != api.DownloadIdle || cancelled.Download.BytesDone == 0 {
		t.Fatalf("cancel: exit %d, %s", code, stdout)
	}
	if fi, err := os.Stat(slowFile); err != nil || fi.Size() == 0 {
		t.Errorf("the cancel lost what was downloaded: %v", err)
	}
	if stdout, _, _ := h.cli("provider", "ls"); !strings.Contains(stdout, "partly downloaded") {
		t.Errorf("provider ls after the cancel:\n%s", stdout)
	}

	// The token for Hugging Face of the command's own environment reaches
	// the download the daemon starts, which the system started without it,
	// and is written into nothing the daemon keeps.
	const token = "hf_TestTokenOfTheCommandLine0123456789"
	tokened := add("tokened", `printf %s "$HF_TOKEN" > "$1"`)
	withToken := func(env string, args ...string) int {
		cmd := exec.Command(h.exe, args...)
		cmd.Env = append(h.env(), env)
		cmd.Dir = t.TempDir()
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode()
	}
	if code := withToken("HF_TOKEN="+token, "provider", "download", "tokened"); code != cli.ExitOK {
		t.Fatalf("provider download with a token: exit %d", code)
	}
	if got, _ := os.ReadFile(tokened); string(got) != token {
		t.Errorf("the download's HF_TOKEN: %q", got)
	}
	_ = filepath.WalkDir(h.layout.Root, func(path string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), token) {
				t.Errorf("the token was written into %s", path)
			}
		}
		return nil
	})
	// From a file, as HF_TOKEN_FILE names one.
	tokenFile := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tokenFile, []byte("hf_FromAFile\n"), 0o600)
	os.Remove(tokened)
	if code := withToken("HF_TOKEN_FILE="+tokenFile, "provider", "download", "tokened"); code != cli.ExitOK {
		t.Fatalf("provider download with a token file: exit %d", code)
	}
	if got, _ := os.ReadFile(tokened); string(got) != "hf_FromAFile" && os.Getenv("HF_TOKEN") == "" {
		t.Errorf("the download's HF_TOKEN from a file: %q", got)
	}
	// What is no token is refused, and starts nothing.
	if _, err := h.cl.DownloadProvider(context.Background(), "tokened", "two words\nand a line"); !isCode(err, api.CodeBadRequest) {
		t.Errorf("a token with a line break: %v", err)
	}

	// One that fails says why.
	add("bad", `echo 'mirror says no' >&2; exit 4`)
	_, stderr, code = h.cli("provider", "download", "bad")
	if code != cli.ExitFailure || !strings.Contains(stderr, "code 4") || !strings.Contains(stderr, "mirror says no") {
		t.Errorf("a failed download: exit %d, %s", code, stderr)
	}
	if p := one("bad"); p.Download.State != api.DownloadFailed || p.Installed {
		t.Errorf("after a failed download: %+v", p.Download)
	}

	// A provider without a download command, and flags that make no sense.
	h.cli("provider", "add", "plain", "--url", "http://127.0.0.1:9")
	stdout, _, code = h.cli("provider", "download", "plain", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotDownloadable {
		t.Errorf("downloading without a command: exit %d, %s", code, stdout)
	}
	for _, args := range [][]string{
		{"provider", "add", "x", "--url", "http://127.0.0.1:9", "--download-arg", "a"},
		{"provider", "add", "x", "--url", "http://127.0.0.1:9", "--download", "/bin/dl"},
		{"provider", "add", "x", "--url", "http://127.0.0.1:9", "--file", "rel.gguf"},
		{"provider", "add", "x", "--url", "http://127.0.0.1:9", "--memory-bytes", "lots"},
		{"provider", "add", "x", "--url", "https://api.example.com", "--file", "/m/a.gguf"},
	} {
		if _, _, code := h.cli(args...); code != cli.ExitUsage {
			t.Errorf("groundstop %v exited %d, want 2", args, code)
		}
	}
}

// Providers that share an address take turns: one runs there, the others
// say so, a start without --switch is refused, and --switch stops the one
// that runs. Its output is read with "provider log".
func TestProviderSwitch(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	one := func(name string) api.Provider {
		t.Helper()
		stdout, _, _ := h.cli("provider", "ls", "--json")
		for _, p := range decode[api.ProviderList](t, stdout).Providers {
			if p.Name == name {
				return p
			}
		}
		t.Fatalf("no provider %q in: %s", name, stdout)
		return api.Provider{}
	}
	for _, name := range []string{"first", "second"} {
		if _, stderr, code := h.cli("provider", "add", name, "--url", "http://"+addr, "--model", "m", "--", h.exe, modelServer, addr); code != cli.ExitOK {
			t.Fatalf("provider add %s: exit %d, %s", name, code, stderr)
		}
	}
	// No log before a server ever ran.
	if stdout, _, code := h.cli("provider", "log", "first", "--json"); code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeNotFound {
		t.Errorf("a log before any start: exit %d, %s", code, stdout)
	}
	if stdout, stderr, code := h.cli("provider", "start", "first"); code != cli.ExitOK {
		t.Fatalf("provider start first: exit %d, %s%s", code, stdout, stderr)
	}
	first := one("first")
	if second := one("second"); second.State != modelrunner.Stopped || second.ServedBy != "first" || first.State != modelrunner.Ready {
		t.Fatalf("after starting first: first %+v, second %+v", first, second)
	}
	if stdout, _, _ := h.cli("provider", "ls"); !strings.Contains(stdout, "stopped (first runs there)") {
		t.Errorf("provider ls does not say who runs at the address:\n%s", stdout)
	}
	// Without --switch, the one that runs is left alone.
	stdout, _, code := h.cli("provider", "start", "second", "--json")
	if code != cli.ExitFailure || decode[api.ErrorBody](t, stdout).Error.Code != api.CodeAddressInUse || !pidAlive(first.PID) {
		t.Fatalf("starting second without --switch: exit %d, %s", code, stdout)
	}
	// The log of the one that runs, by name and without one.
	stdout, stderr, code := h.cli("provider", "log")
	if code != cli.ExitOK || !strings.Contains(stdout, "stand-in model server on "+addr) || stderr != "" {
		t.Errorf("provider log: exit %d, %q, %q", code, stdout, stderr)
	}
	stdout, _, _ = h.cli("provider", "log", "first", "--json")
	if l := decode[api.ProviderLog](t, stdout); !l.Running || l.Path != first.Log || !strings.Contains(l.Text, "stand-in model server") {
		t.Errorf("provider log --json: %s", stdout)
	}
	// --switch stops first and starts second there.
	if stdout, stderr, code := h.cli("provider", "start", "second", "--switch"); code != cli.ExitOK || !strings.Contains(stdout, "second is ready") {
		t.Fatalf("provider start second --switch: exit %d, %s%s", code, stdout, stderr)
	}
	if pidAlive(first.PID) {
		t.Errorf("the switch left first running")
	}
	if f, s := one("first"), one("second"); f.ServedBy != "second" || f.PID != 0 || s.State != modelrunner.Ready || s.PID == 0 {
		t.Fatalf("after the switch: first %+v, second %+v", f, s)
	}
	// A stopped server's log stays, and says it is not running.
	if stdout, stderr, code := h.cli("provider", "log", "first"); code != cli.ExitOK || !strings.Contains(stdout, "stand-in model server") || !strings.Contains(stderr, "not running") {
		t.Errorf("the log of a stopped server: exit %d, %q, %q", code, stdout, stderr)
	}
	// The doctor: a provider that takes turns is fine.
	stdout, _, _ = h.cli("doctor", "--json")
	if c := checkNamed(decode[api.Doctor](t, stdout), "provider first"); !c.OK || !strings.Contains(c.Detail, "takes turns with second") {
		t.Errorf("doctor on a provider that takes turns: %+v", c)
	}
	// stop without a name means the one that runs.
	if stdout, _, code := h.cli("provider", "stop"); code != cli.ExitOK || !strings.Contains(stdout, "Stopped the model server of second") {
		t.Errorf("provider stop without a name: exit %d, %s", code, stdout)
	}
	// With none running, the doctor says so once, not once a provider.
	stdout, _, _ = h.cli("doctor", "--json")
	report := decode[api.Doctor](t, stdout)
	if c := checkNamed(report, "model server"); c.OK || c.Fix != "groundstop provider start first" {
		t.Errorf("doctor with no model server running: %+v", c)
	}
	if c := checkNamed(report, "provider second"); !c.OK {
		t.Errorf("doctor on a stopped provider: %+v", c)
	}
}

// A model server the user runs (Ollama, LM Studio) is used while it answers,
// though Groundstop never started it; a new sandbox can name its provider;
// and every sandbox says which provider it uses (SPEC 8).
func TestServerTheUserRuns(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.config("[web]\nport = 0\n")
	h.startDaemon("--driver", "fake")

	// A stand-in for Ollama: it answers /v1/models, and 404 to /health.
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Write([]byte(`{"data":[{"id":"qwen4:35b"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollama.Close()
	for _, args := range [][]string{
		{"provider", "add", "ollama", "--url", ollama.URL + "/v1", "--model", "qwen4:35b"},
		{"provider", "add", "asleep", "--url", "http://127.0.0.1:1", "--model", "m"},
		{"provider", "add", "hosted", "--url", "https://api.example.com/v1", "--model", "big", "--secret", "env:K"},
	} {
		if stdout, stderr, code := h.cli(args...); code != cli.ExitOK {
			t.Fatalf("groundstop %v: exit %d, %s%s", args, code, stdout, stderr)
		}
	}
	provider := func(id string) string {
		var got string
		h.eventually("the sandbox's provider", func() bool { got = h.get(id).Provider; return got != "" })
		return got
	}

	// Of the two local servers neither is Groundstop's; the one that
	// answers is the one a sandbox gets.
	if got := provider(h.start(h.project("")).ID); got != "ollama" {
		t.Errorf("a sandbox that names no provider got %q, want ollama", got)
	}
	// The user's choice wins, and needs no acceptance even where the file
	// asked for a remote provider, which it replaces.
	dir := h.project("[model]\nprovider = \"hosted\"\n")
	sb, err := h.cl.Create(context.Background(), api.CreateRequest{Path: dir, Provider: "asleep"})
	if err != nil {
		t.Fatalf("create with a chosen provider: %v", err)
	}
	if got := provider(sb.ID); got != "asleep" {
		t.Errorf("chosen provider: got %q, want asleep", got)
	}
	// A provider that is not there, or remote, is refused.
	for _, name := range []string{"nope", "hosted"} {
		if _, err := h.cl.Create(context.Background(), api.CreateRequest{Path: h.project(""), Provider: name}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("create with provider %q: %v", name, err)
		}
	}
}
