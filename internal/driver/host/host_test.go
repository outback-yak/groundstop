//go:build unix

package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/driver"
)

// The agent's environment is the login shell's without what looks like a
// secret and without the user's own settings of pi and Groundstop; the
// sandbox file may add to it, the driver's own settings win, and the
// driver's tools come first on the PATH.
func TestAgentEnv(t *testing.T) {
	base := map[string]string{
		"PATH": "/opt/homebrew/bin:/usr/bin", "HOME": "/Users/me", "JAVA_HOME": "/jdk",
		"GITHUB_TOKEN": "x", "OPENAI_API_KEY": "x", "AWS_SECRET_ACCESS_KEY": "x", "SSH_AUTH_SOCK": "/tmp/s",
		"PI_CODING_AGENT_DIR": "/Users/me/.pi/agent", "GROUNDSTOP_STATE_DIR": "/x", "SHLVL": "2", "NODE_OPTIONS": "--inspect",
	}
	env := map[string]string{}
	for _, kv := range agentEnv(base, map[string]string{"CI": "true", "GROUNDSTOP_KIT": "off", "PI_OFFLINE": "0"},
		map[string]string{"PI_CODING_AGENT_DIR": "/sb/host/pi", "GROUNDSTOP_PLACE": "host", "GROUNDSTOP_PLAYWRIGHT": ""}, "/sb/host/lib/bin") {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	for _, gone := range []string{"GITHUB_TOKEN", "OPENAI_API_KEY", "AWS_SECRET_ACCESS_KEY", "SSH_AUTH_SOCK", "GROUNDSTOP_STATE_DIR", "SHLVL", "NODE_OPTIONS", "GROUNDSTOP_PLAYWRIGHT"} {
		if _, ok := env[gone]; ok {
			t.Errorf("%s was passed on", gone)
		}
	}
	for k, want := range map[string]string{
		"HOME": "/Users/me", "JAVA_HOME": "/jdk", "CI": "true", "GROUNDSTOP_KIT": "off", "PI_OFFLINE": "1",
		"PI_CODING_AGENT_DIR": "/sb/host/pi", "GROUNDSTOP_PLACE": "host", "PATH": "/sb/host/lib/bin:/opt/homebrew/bin:/usr/bin",
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
}

func TestAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"v26.9.0": true, "v22.19.0": true, "v22.18.9": false, "v20.11.1": false, "v23.0.0-pre": true, "": false} {
		if got := atLeast(v, MinNode); got != want {
			t.Errorf("atLeast(%q) = %v", v, got)
		}
	}
}

// The login shell's environment is read between markers, whatever the
// shell prints around them.
func TestShellEnv(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell")
	script := "#!/bin/sh\necho 'Welcome to a chatty rc file'\nexport FROM_RC=yes\neval \"$3\"\necho trailing noise\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	env := LoginEnv(context.Background())
	if env["FROM_RC"] != "yes" || env["PATH"] == "" {
		t.Errorf("the shell's environment was not read: FROM_RC=%q PATH=%q", env["FROM_RC"], env["PATH"])
	}
}

// An agent starts in the project folder itself, with its own configuration
// of pi, the extensions rendered for the host and the model server's own
// address, and a stop ends it.
func TestStartStop(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on this computer")
	}
	agentDir := t.TempDir()
	report := filepath.Join(t.TempDir(), "report.json")
	// A stand-in for pi: it says where it runs and what it was given, then
	// reads its input until that ends, as pi does in RPC mode.
	stub := `const fs = require("fs");
fs.writeFileSync(process.env.REPORT, JSON.stringify({cwd: process.cwd(), argv: process.argv.slice(2), env: process.env}));
process.stdin.resume(); process.stdin.on("end", () => process.exit(0));`
	if err := os.MkdirAll(filepath.Join(agentDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "bin", "pi"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	d := &Driver{AgentDir: agentDir, DataDir: t.TempDir(), Env: func(context.Context) map[string]string {
		return map[string]string{"PATH": filepath.Dir(node) + ":/usr/bin:/bin", "HOME": os.Getenv("HOME"), "SECRET_TOKEN": "x"}
	}}
	if err := d.Check(context.Background()); err != nil {
		t.Skipf("node is too old here: %v", err)
	}
	sbDir, project := t.TempDir(), t.TempDir()
	m, err := d.Create(context.Background(), driver.Config{
		ID: "abcdefabcdef", Dir: sbDir, Workspace: project, ApprovalMode: "ask",
		Model:    &driver.Model{Host: "127.0.0.1", Port: 9, ID: "test-model"},
		AgentEnv: map[string]string{"REPORT": report},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cwd  string
		Argv []string
		Env  map[string]string
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(report)
		if err == nil && json.Unmarshal(data, &got) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	realProject, _ := filepath.EvalSymlinks(project)
	if got.Cwd != project && got.Cwd != realProject {
		t.Errorf("the agent runs in %s, not the project %s", got.Cwd, project)
	}
	lib := filepath.Join(sbDir, Folder, "lib")
	args := strings.Join(got.Argv, " ")
	for _, want := range []string{"--mode rpc", "-e " + filepath.Join(lib, "gate.ts"), "--skill " + filepath.Join(lib, "skills"), "--model test-model"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if got.Env["GROUNDSTOP_PLACE"] != "host" || got.Env["PI_CODING_AGENT_DIR"] != filepath.Join(sbDir, Folder, "pi") || got.Env["SECRET_TOKEN"] != "" {
		t.Errorf("environment: place %q, pi dir %q, secret %q", got.Env["GROUNDSTOP_PLACE"], got.Env["PI_CODING_AGENT_DIR"], got.Env["SECRET_TOKEN"])
	}
	if !strings.HasPrefix(got.Env["PATH"], filepath.Join(lib, "bin")+":") {
		t.Errorf("PATH %q does not start with the driver's tools", got.Env["PATH"])
	}
	models, err := os.ReadFile(filepath.Join(sbDir, Folder, "pi", "models.json"))
	if err != nil || !strings.Contains(string(models), `"baseUrl":"http://127.0.0.1:9/v1"`) {
		t.Errorf("models.json: %s %v", models, err)
	}
	for _, name := range []string{"skills/macos-tools/SKILL.md", "bin/checkpoint", "bin/pagecheck"} {
		if _, err := os.Stat(filepath.Join(lib, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(lib, "bin", "checkpoint")); err != nil || fi.Mode()&0o111 == 0 {
		t.Errorf("bin/checkpoint cannot be run: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case ex := <-m.Wait():
		if ex.Err != nil {
			t.Errorf("exit: %v", ex.Err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the agent did not end")
	}
	if entries, _ := os.ReadDir(project); len(entries) != 0 {
		t.Errorf("the driver wrote into the project: %v", entries)
	}
	if err := d.Destroy(context.Background(), driver.Config{Dir: sbDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(sbDir, Folder)); !os.IsNotExist(err) {
		t.Errorf("Destroy left %s", filepath.Join(sbDir, Folder))
	}
}
