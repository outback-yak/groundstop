package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/outback-yak/groundstop/internal/statedir"
)

// TestMain keeps these tests off this computer's own Groundstop. A daemon
// started without --driver opens its platform's driver (SPEC 14), which
// reads host configuration from the state directory and its parts from the
// data directory the environment names; here both are empty folders.
//
// Run with standInMachine set, the test binary is a stand-in for a machine
// process instead (TestLeftovers): it runs a minute and does nothing.
func TestMain(m *testing.M) {
	if os.Getenv(standInMachine) != "" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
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

// standInMachine makes the test binary a stand-in machine process.
const standInMachine = "GROUNDSTOP_TEST_STAND_IN_MACHINE"
