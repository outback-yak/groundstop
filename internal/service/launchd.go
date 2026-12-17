package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// LaunchdLabel is the label of the launchd agent of the default state
// directory. It follows the address of the repository; another state
// directory appends its instance.
const LaunchdLabel = "io.github.outback-yak.groundstop"

// Launchd manages launchd agents in the user's own domain.
type Launchd struct {
	// Dir is ~/Library/LaunchAgents.
	Dir string
	// Domain is the launchd domain of the user's login session: gui/<uid>.
	Domain string
	// Run calls launchctl and returns its output and exit status. Tests
	// replace it.
	Run func(args ...string) (output string, status int, err error)
	// Patience is how long a start or stop may take. Zero means 10 seconds.
	Patience time.Duration
}

// NewLaunchd returns the launchd backend of the current user.
func NewLaunchd() (*Launchd, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Launchd{
		Dir:    filepath.Join(home, "Library", "LaunchAgents"),
		Domain: "gui/" + strconv.Itoa(os.Getuid()),
		Run:    launchctl,
	}, nil
}

func launchctl(args ...string) (string, int, error) {
	out, err := exec.Command("/bin/launchctl", args...).CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode(), nil
	}
	if err != nil {
		return string(out), -1, err
	}
	return string(out), 0, nil
}

func launchdLabel(instance string) string {
	if instance == "" {
		return LaunchdLabel
	}
	return LaunchdLabel + "." + instance
}

func (l *Launchd) file(instance string) string {
	return filepath.Join(l.Dir, launchdLabel(instance)+".plist")
}

func (l *Launchd) target(instance string) string {
	return l.Domain + "/" + launchdLabel(instance)
}

func (l *Launchd) patience() time.Duration {
	if l.Patience > 0 {
		return l.Patience
	}
	return 10 * time.Second
}

// Notice is the warning SPEC 3.2 asks for: macOS announces every new launch
// agent, and the user should know beforehand that this one is theirs.
func (l *Launchd) Notice() string {
	return `macOS will show a "Background Items Added" notice for groundstop. That is this service: ` +
		"it starts the Groundstop daemon when you log in and again whenever it exits."
}

var launchdPID = regexp.MustCompile(`(?m)^\s*pid = (\d+)\s*$`)

// Status asks launchd about the agent.
func (l *Launchd) Status(instance string) (Status, error) {
	st := Status{Kind: "launchd", Name: launchdLabel(instance), File: l.file(instance)}
	if _, err := os.Stat(st.File); err == nil {
		st.Installed = true
	}
	out, status, err := l.Run("print", l.target(instance))
	if err != nil {
		return st, fmt.Errorf("launchctl: %w", err)
	}
	if status == 0 {
		st.Loaded = true
		if m := launchdPID.FindStringSubmatch(out); m != nil {
			st.PID, _ = strconv.Atoi(m[1])
		}
	}
	return st, nil
}

// Current compares the installed definition with what spec would write.
func (l *Launchd) Current(spec Spec) bool {
	have, err := os.ReadFile(l.file(spec.Instance))
	return err == nil && bytes.Equal(have, LaunchdPlist(spec))
}

// Install writes the agent and loads it. An agent that is already loaded is
// unloaded first, so the daemon restarts with the new definition.
func (l *Launchd) Install(spec Spec) error {
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	if err := l.unload(spec.Instance); err != nil {
		return err
	}
	if err := writeFile(l.file(spec.Instance), LaunchdPlist(spec), 0o644); err != nil {
		return err
	}
	target := l.target(spec.Instance)
	// A service the user once disabled does not load until it is enabled.
	_, _, _ = l.Run("enable", target)
	// launchd may still be letting go of the old instance: try for a while.
	var out string
	var status int
	deadline := time.Now().Add(l.patience())
	for {
		var err error
		out, status, err = l.Run("bootstrap", l.Domain, l.file(spec.Instance))
		if err != nil {
			return fmt.Errorf("launchctl: %w", err)
		}
		if status == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if status != 0 {
		return fmt.Errorf("launchd did not load the service (launchctl bootstrap %s: %s)", l.Domain, oneLine(out))
	}
	return nil
}

// Remove unloads the agent and deletes its file.
func (l *Launchd) Remove(instance string) error {
	if err := l.unload(instance); err != nil {
		return err
	}
	if err := os.Remove(l.file(instance)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// unload makes launchd stop and forget the agent, and waits until it has.
func (l *Launchd) unload(instance string) error {
	target := l.target(instance)
	if _, status, err := l.Run("print", target); err != nil {
		return fmt.Errorf("launchctl: %w", err)
	} else if status != 0 {
		return nil // not loaded
	}
	out, _, err := l.Run("bootout", target)
	if err != nil {
		return fmt.Errorf("launchctl: %w", err)
	}
	// bootout may answer before the service is gone.
	deadline := time.Now().Add(l.patience())
	for {
		if _, status, _ := l.Run("print", target); status != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("launchd did not stop the service (launchctl bootout %s: %s)", target, oneLine(out))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// LaunchdPlist is the launch agent for spec.
//
// KeepAlive starts the daemon again whenever it exits. AbandonProcessGroup
// keeps launchd from ending the processes the daemon started when the daemon
// stops: stopping the service must not stop the sandboxes (SPEC 3.2).
func LaunchdPlist(spec Spec) []byte {
	var b bytes.Buffer
	str := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s))
		return "<string>" + e.String() + "</string>"
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by "groundstop start". Remove it with "groundstop stop". -->
<plist version="1.0">
<dict>
`)
	fmt.Fprintf(&b, "\t<key>Label</key>\n\t%s\n", str(launchdLabel(spec.Instance)))
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, arg := range append([]string{spec.Exe}, spec.Args...) {
		fmt.Fprintf(&b, "\t\t%s\n", str(arg))
	}
	b.WriteString("\t</array>\n")
	fmt.Fprintf(&b, "\t<key>EnvironmentVariables</key>\n\t<dict>\n\t\t<key>GROUNDSTOP_STATE_DIR</key>\n\t\t%s\n", str(spec.StateDir))
	if spec.DataDir != "" {
		fmt.Fprintf(&b, "\t\t<key>GROUNDSTOP_DATA_DIR</key>\n\t\t%s\n", str(spec.DataDir))
	}
	b.WriteString("\t</dict>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<true/>\n")
	b.WriteString("\t<key>AbandonProcessGroup</key>\n\t<true/>\n")
	fmt.Fprintf(&b, "\t<key>StandardOutPath</key>\n\t%s\n", str(spec.LogPath))
	fmt.Fprintf(&b, "\t<key>StandardErrorPath</key>\n\t%s\n", str(spec.LogPath))
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes()
}

// writeFile replaces a file in one step, so a reader never sees half of it.
func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".groundstop-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "no output"
	}
	return s
}
