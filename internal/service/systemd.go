package service

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// SystemdUnit is the unit of the default state directory, without ".service".
const SystemdUnit = "groundstop"

// Systemd manages units of the user's own systemd instance.
type Systemd struct {
	// Dir is $XDG_CONFIG_HOME/systemd/user.
	Dir string
	// Run calls systemctl --user and returns its output and exit status.
	Run func(args ...string) (output string, status int, err error)
}

// NewSystemd returns the systemd backend of the current user.
func NewSystemd() (*Systemd, error) {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" || !filepath.IsAbs(config) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		config = filepath.Join(home, ".config")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil, ErrUnsupported
	}
	return &Systemd{Dir: filepath.Join(config, "systemd", "user"), Run: systemctl}, nil
}

func systemctl(args ...string) (string, int, error) {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode(), nil
	}
	if err != nil {
		return string(out), -1, err
	}
	return string(out), 0, nil
}

func systemdUnit(instance string) string {
	if instance == "" {
		return SystemdUnit + ".service"
	}
	return SystemdUnit + "-" + instance + ".service"
}

func (s *Systemd) file(instance string) string { return filepath.Join(s.Dir, systemdUnit(instance)) }

// Notice is empty: systemd announces nothing to the user.
func (s *Systemd) Notice() string { return "" }

// Status asks systemd about the unit.
func (s *Systemd) Status(instance string) (Status, error) {
	st := Status{Kind: "systemd", Name: systemdUnit(instance), File: s.file(instance)}
	if _, err := os.Stat(st.File); err == nil {
		st.Installed = true
	}
	out, _, err := s.Run("show", st.Name, "--property=ActiveState,MainPID")
	if err != nil {
		return st, fmt.Errorf("systemctl: %w", err)
	}
	for _, line := range strings.Split(out, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "ActiveState":
			st.Loaded = value == "active" || value == "activating" || value == "reloading"
		case "MainPID":
			st.PID, _ = strconv.Atoi(value)
		}
	}
	return st, nil
}

// Current compares the installed definition with what spec would write.
func (s *Systemd) Current(spec Spec) bool {
	have, err := os.ReadFile(s.file(spec.Instance))
	return err == nil && bytes.Equal(have, SystemdUnitFile(spec))
}

// Install writes the unit, enables it for every login and (re)starts it.
func (s *Systemd) Install(spec Spec) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	if err := writeFile(s.file(spec.Instance), SystemdUnitFile(spec), 0o644); err != nil {
		return err
	}
	unit := systemdUnit(spec.Instance)
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unit}, {"restart", unit}} {
		out, status, err := s.Run(args...)
		if err != nil {
			return fmt.Errorf("systemctl: %w", err)
		}
		if status != 0 {
			return fmt.Errorf("systemd did not start the service (systemctl --user %s: %s)", strings.Join(args, " "), oneLine(out))
		}
	}
	return nil
}

// Remove stops and disables the unit and deletes its file.
func (s *Systemd) Remove(instance string) error {
	unit := systemdUnit(instance)
	if _, err := os.Stat(s.file(instance)); err == nil {
		out, status, err := s.Run("disable", "--now", unit)
		if err != nil {
			return fmt.Errorf("systemctl: %w", err)
		}
		if status != 0 {
			return fmt.Errorf("systemd did not stop the service (systemctl --user disable --now %s: %s)", unit, oneLine(out))
		}
	}
	if err := os.Remove(s.file(instance)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, _, _ = s.Run("daemon-reload")
	return nil
}

// SystemdUnitFile is the user unit for spec.
//
// KillMode=process makes systemd stop the daemon alone: without it, stopping
// the unit would end every supervisor and machine the daemon started, and
// stopping the service must not stop the sandboxes (SPEC 3.2).
func SystemdUnitFile(spec Spec) []byte {
	var b bytes.Buffer
	b.WriteString("# Written by \"groundstop start\". Remove it with \"groundstop stop\".\n")
	b.WriteString("[Unit]\nDescription=Groundstop daemon\n\n[Service]\n")
	words := make([]string, 0, len(spec.Args)+1)
	for _, arg := range append([]string{spec.Exe}, spec.Args...) {
		words = append(words, systemdQuote(arg, true))
	}
	fmt.Fprintf(&b, "ExecStart=%s\n", strings.Join(words, " "))
	fmt.Fprintf(&b, "Environment=%s\n", systemdQuote("GROUNDSTOP_STATE_DIR="+spec.StateDir, false))
	if spec.DataDir != "" {
		fmt.Fprintf(&b, "Environment=%s\n", systemdQuote("GROUNDSTOP_DATA_DIR="+spec.DataDir, false))
	}
	fmt.Fprintf(&b, "StandardOutput=append:%s\nStandardError=append:%s\n", spec.LogPath, spec.LogPath)
	b.WriteString("Restart=always\nRestartSec=2\nKillMode=process\n\n[Install]\nWantedBy=default.target\n")
	return b.Bytes()
}

// systemdQuote writes one word of a unit file so that systemd reads it back
// unchanged. In a command line, "$" also starts a variable.
func systemdQuote(s string, command bool) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		case '$':
			if command {
				b.WriteString("$$")
			} else {
				b.WriteRune(r)
			}
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
