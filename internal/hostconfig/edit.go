package hostconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/outback-yak/groundstop/internal/flock"
)

// LockEdits takes the lock that every edit of the configuration at path
// holds from reading the file to replacing it, and returns what lets it
// go. Each edit reads the whole file, changes its part and writes the
// whole file: two at once, from two requests or two processes, would each
// write what it read, and the one that wrote first would lose its change.
// The lock is a file beside the configuration; the configuration itself is
// replaced in one step and is never locked, so reading it never waits.
func LockEdits(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock, err := flock.Lock(path+".lock", 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%s is being edited by something else: %w", path, err)
	}
	return func() { lock.Close() }, nil
}

// SetNamingMode writes the mode of the [naming] table into the
// configuration at path. Like the edits of package provider, it changes only
// that line, or adds it, and leaves the rest of the file as it was written.
// A file the edit would leave unreadable is not changed.
func SetNamingMode(path, mode string) error {
	if !ValidNamingMode(mode) {
		return fmt.Errorf(`the naming mode must be "model", "task" or "folder", not %q`, mode)
	}
	release, err := LockEdits(path)
	if err != nil {
		return err
	}
	defer release()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeChecked(path, []byte(setKey(string(data), "naming", "mode", strconv.Quote(mode))))
}

// SetHostAgents writes whether agents may run on this computer itself into
// the [host_agents] table of the configuration at path (SPEC 14.1), the same
// way as SetNamingMode.
func SetHostAgents(path string, allowed bool) error {
	release, err := LockEdits(path)
	if err != nil {
		return err
	}
	defer release()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeChecked(path, []byte(setKey(string(data), "host_agents", "allowed", strconv.FormatBool(allowed))))
}

// setKey sets key = value in the table of that name: the line that sets it
// is replaced, or a line is added under the table's header, or the table is
// added at the end.
func setKey(text, table, key, value string) string {
	header := regexp.MustCompile(`^\s*\[\s*` + regexp.QuoteMeta(table) + `\s*\]\s*(#.*)?$`)
	anyHeader := regexp.MustCompile(`^\s*\[`)
	setting := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=`)
	line := key + " = " + value + "\n"
	lines := strings.SplitAfter(text, "\n")
	for i, l := range lines {
		if !header.MatchString(strings.TrimRight(l, "\r\n")) {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if anyHeader.MatchString(lines[j]) {
				break
			}
			if setting.MatchString(lines[j]) {
				lines[j] = line
				return strings.Join(lines, "")
			}
		}
		if !strings.HasSuffix(l, "\n") {
			lines[i] = l + "\n"
		}
		return strings.Join(lines[:i+1], "") + line + strings.Join(lines[i+1:], "")
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text != "" {
		text += "\n"
	}
	return text + "[" + table + "]\n" + line
}

// writeChecked replaces the configuration in one step, after reading what
// is about to be written as the daemon will: an edit never leaves a file the
// daemon cannot start with.
func writeChecked(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, err := load(tmp.Name()); err != nil {
		return fmt.Errorf("the edit would leave %s unreadable, so nothing was changed; edit it by hand: %s", path, strings.ReplaceAll(err.Error(), tmp.Name()+": ", ""))
	}
	return os.Rename(tmp.Name(), path)
}
