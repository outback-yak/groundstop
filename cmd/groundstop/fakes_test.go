package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/outback-yak/groundstop/internal/cli"
	"github.com/outback-yak/groundstop/internal/proc"
	"github.com/outback-yak/groundstop/internal/service"
	"github.com/outback-yak/groundstop/internal/setup"
	"github.com/outback-yak/groundstop/internal/statedir"
)

// useFakes replaces what reaches outside the test: the service manager and
// the browser. Both keep their records beside the state directory, because
// every command of a test is a process of its own.
func useFakes(app *cli.App) {
	base := filepath.Dir(os.Getenv(statedir.EnvVar))
	app.Services = &fakeServices{dir: filepath.Join(base, "svc")}
	app.OpenURL = func(url string) error {
		f, err := os.OpenFile(filepath.Join(base, "opened.txt"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = fmt.Fprintln(f, url)
		return err
	}
	// Setting up the driver, which builds and downloads for minutes, only
	// notes the steps start asked for, in setup.txt. It fails when the
	// test has put a file named setup-fails there.
	app.Setup = func(ctx context.Context, opt setup.Options) error {
		var names []string
		for _, s := range setup.Missing(opt) {
			names = append(names, s.Name)
		}
		f, err := os.OpenFile(filepath.Join(base, "setup.txt"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := fmt.Fprintln(f, strings.Join(names, ", ")); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(base, "setup-fails")); err == nil {
			return errors.New("the test's setup failed")
		}
		return nil
	}
}

// fakeServices stands in for launchd and systemd. "Installing" a service
// starts its daemon in a session of its own, as a service manager would.
// It does not start the daemon again when it exits.
type fakeServices struct{ dir string }

type fakeServiceRecord struct {
	Spec service.Spec `json:"spec"`
	PID  int          `json:"pid"`
}

func (f *fakeServices) name(instance string) string {
	if instance == "" {
		return "groundstop-test"
	}
	return "groundstop-test-" + instance
}

func (f *fakeServices) file(instance string) string {
	return filepath.Join(f.dir, f.name(instance)+".json")
}

func (f *fakeServices) read(instance string) (fakeServiceRecord, bool) {
	var rec fakeServiceRecord
	b, err := os.ReadFile(f.file(instance))
	if err != nil || json.Unmarshal(b, &rec) != nil {
		return rec, false
	}
	return rec, true
}

func (f *fakeServices) Notice() string { return "TEST NOTICE: a background item will be added" }

func (f *fakeServices) Status(instance string) (service.Status, error) {
	st := service.Status{Kind: "fake", Name: f.name(instance), File: f.file(instance)}
	if rec, ok := f.read(instance); ok {
		st.Installed = true
		if proc.Alive(rec.PID) {
			st.Loaded, st.PID = true, rec.PID
		}
	}
	return st, nil
}

func (f *fakeServices) Current(spec service.Spec) bool {
	rec, ok := f.read(spec.Instance)
	if !ok {
		return false
	}
	have, _ := json.Marshal(rec.Spec)
	want, _ := json.Marshal(spec)
	return string(have) == string(want)
}

func (f *fakeServices) Install(spec service.Spec) error {
	if err := f.Remove(spec.Instance); err != nil {
		return err
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(spec.LogPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(spec.Exe, spec.Args...)
	cmd.Env = append(os.Environ(), statedir.EnvVar+"="+spec.StateDir)
	cmd.Stdout, cmd.Stderr = logf, logf
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	b, _ := json.Marshal(fakeServiceRecord{Spec: spec, PID: cmd.Process.Pid})
	return os.WriteFile(f.file(spec.Instance), b, 0o600)
}

func (f *fakeServices) Remove(instance string) error {
	rec, ok := f.read(instance)
	if !ok {
		return nil
	}
	if proc.Alive(rec.PID) {
		_ = syscall.Kill(rec.PID, syscall.SIGTERM)
		// The daemon is this process's child only if this process started
		// it; collect it in that case, and wait for it to go in any case.
		deadline := time.Now().Add(10 * time.Second)
		for proc.Alive(rec.PID) {
			var ws syscall.WaitStatus
			_, _ = syscall.Wait4(rec.PID, &ws, syscall.WNOHANG, nil)
			if time.Now().After(deadline) {
				return errors.New("the stand-in service's daemon did not stop")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return os.Remove(f.file(instance))
}

// modelServer makes the test binary a stand-in model server on the address
// that follows: it answers /health with 503 for a moment, as a server does
// while it loads a model, and with 200 after.
const modelServer = "test-model-server"

func serveFakeModel(addr string) {
	ready := time.Now().Add(300 * time.Millisecond)
	http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if time.Now().Before(ready) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	fmt.Println("stand-in model server on", addr)
	fmt.Fprintln(os.Stderr, http.ListenAndServe(addr, nil))
	os.Exit(1)
}
