package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/hostinfo"
	"github.com/outback-yak/groundstop/internal/provider"
	"github.com/outback-yak/groundstop/internal/recipe"
)

func withRecipes(t *testing.T) {
	t.Helper()
	t.Setenv("GROUNDSTOP_DATA_DIR", t.TempDir())
	saved := provider.Source
	provider.Source = recipe.LoadProviders
	t.Cleanup(func() { provider.Source = saved })
}

// The built-in models are listed with the runtimes; pulling one that is
// not a provider yet starts its download, and it is a provider from then on.
func TestModelRoutes(t *testing.T) {
	withRecipes(t)
	d := newTestDaemon(t)
	rec := call(t, d, "GET", "/v1/models", "")
	var list api.ModelList
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	ids := map[string]api.Model{}
	for _, m := range list.Models {
		ids[m.Recipe.ID] = m
	}
	r, err := recipe.Default(d.layout.ConfigFile()).Find("qwen4")
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, f := range r.Files {
		size += f.Size
	}
	q, ok := ids["qwen4"]
	if !ok || q.Provider.Installed || !strings.Contains(q.Problem, "not installed") || q.Bytes != size {
		t.Fatalf("qwen4: %+v", q)
	}
	if len(list.Runtimes) != 3 {
		t.Errorf("runtimes %+v", list.Runtimes)
	}
	rec = call(t, d, "GET", "/v1/models/qwen4", "")
	if rec.Code != 200 {
		t.Fatalf("one model: %d %s", rec.Code, rec.Body)
	}
	rec = call(t, d, "GET", "/v1/models/nope", "")
	if rec.Code != 404 {
		t.Errorf("an unknown model: %d", rec.Code)
	}
	// A built-in model has no recipe of the user's to remove.
	rec = call(t, d, "DELETE", "/v1/models/qwen4", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "removed") {
		t.Errorf("removing a built-in: %d %s", rec.Code, rec.Body)
	}
	// Not listed among providers until its files are coming.
	rec = call(t, d, "GET", "/v1/providers", "")
	if strings.Contains(rec.Body.String(), `"name":"qwen4"`) {
		t.Error("a built-in model with no files is a provider")
	}
	part := recipe.Default(d.layout.ConfigFile()).FilePath(r.Files[0]) + ".part"
	os.MkdirAll(filepath.Dir(part), 0o755)
	os.WriteFile(part, []byte("x"), 0o644)
	rec = call(t, d, "GET", "/v1/providers", "")
	if !strings.Contains(rec.Body.String(), `"name":"qwen4"`) {
		t.Errorf("a built-in model being downloaded is not a provider: %s", rec.Body)
	}
	// Starting it says what is missing.
	rec = call(t, d, "POST", "/v1/providers/qwen4/start", "")
	if rec.Code != 409 {
		t.Errorf("starting a model without files: %d %s", rec.Code, rec.Body)
	}
}

// A model that needs more memory than the computer has is refused.
func TestAdmitRefusesTooBig(t *testing.T) {
	withRecipes(t)
	d := newTestDaemon(t)
	total := hostinfo.Read().MemoryBytes
	if total == 0 {
		t.Skip("this computer does not say its memory")
	}
	os.MkdirAll(filepath.Dir(d.layout.ConfigFile()), 0o700)
	os.WriteFile(d.layout.ConfigFile(), []byte(fmt.Sprintf(`
[providers.huge]
kind = "openai-chat"
base_url = "http://127.0.0.1:1"
remote = false
command = ["/bin/sleep", "60"]
memory_bytes = %d
`, total)), 0o600)
	rec := call(t, d, "POST", "/v1/providers/huge/start", "")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), api.CodeNotEnoughMemory) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
