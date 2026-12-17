package daemon

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/driver/gondolin"
	"github.com/outback-yak/groundstop/internal/drivers"
	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// Without --driver a daemon uses its platform's driver (SPEC 14). While the
// driver's parts are missing it serves all the same, refuses sandboxes and
// says why; once they are installed it finds them without a restart.
func TestDefaultDriverWaitsForItsParts(t *testing.T) {
	if drivers.Default() != gondolin.Name {
		t.Skip("the gondolin driver is not this platform's default")
	}
	data := t.TempDir()
	t.Setenv("GROUNDSTOP_DATA_DIR", data)
	d := newTestDaemon(t)
	if d.driver == nil || d.driver.Name != gondolin.Name {
		t.Fatalf("driver %+v, want %s", d.driver, gondolin.Name)
	}

	version := func() api.Version {
		t.Helper()
		var v api.Version
		if err := json.Unmarshal(call(t, d, "GET", "/version", "").Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := version(); v.Driver != gondolin.Name || v.Isolation != "vm" || len(v.Warnings) != 1 || !strings.Contains(v.Warnings[0], "not set up") {
		t.Errorf("version while the parts are missing: %+v", v)
	}
	rec := call(t, d, "POST", "/v1/sandboxes", `{}`)
	var body api.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error == nil {
		t.Fatalf("create while the parts are missing: %d %s", rec.Code, rec.Body)
	}
	if rec.Code != http.StatusServiceUnavailable || body.Error.Code != api.CodeDriverUnavailable || !strings.Contains(body.Error.Message, "groundstop start") {
		t.Errorf("create while the parts are missing: %d %s", rec.Code, rec.Body)
	}

	// Install the parts, which the driver only looks for, and ask again.
	g := hostconfig.Runtime{Root: data}.Gondolin()
	for _, f := range []string{g.Gondolind, g.KrunRunner, g.Kernel, g.Initrd, g.BaseDisk} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(g.AgentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := d.driverReady(); err != nil {
		t.Fatalf("the parts are installed and the driver is still not ready: %v", err)
	}
	if v := version(); len(v.Warnings) != 0 {
		t.Errorf("warnings once the parts are installed: %v", v.Warnings)
	}
}
