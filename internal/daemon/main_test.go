package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/outback-yak/groundstop/internal/statedir"
)

// TestMain keeps these tests off this computer's own Groundstop. A daemon
// started without --driver opens its platform's driver (SPEC 14), which
// reads host configuration from the state directory and its parts from the
// data directory the environment names; here both are empty folders.
func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "gs-daemon-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv(statedir.EnvVar, filepath.Join(tmp, "state"))
	os.Setenv("GROUNDSTOP_DATA_DIR", filepath.Join(tmp, "data"))
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}
