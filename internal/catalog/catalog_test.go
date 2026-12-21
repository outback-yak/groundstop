package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The repository's own catalog builds, and every verified model in it can
// be installed as published: a pinned recipe whose checksum matches its text.
func TestRepositoryCatalog(t *testing.T) {
	c, err := Build("../..", time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if c.Schema != Schema || len(c.Models) == 0 {
		t.Fatalf("catalog: %+v", c)
	}
	verified := 0
	for _, m := range c.Models {
		if m.Status != Verified {
			continue
		}
		verified++
		sum := sha256.Sum256([]byte(m.Recipe))
		if m.Recipe == "" || hex.EncodeToString(sum[:]) != m.RecipeSHA256 {
			t.Errorf("%s: recipe and checksum disagree", m.ID)
		}
		if m.DownloadBytes <= 0 || m.MemoryBytes <= 0 || m.Context <= 0 || m.Runtime == "" {
			t.Errorf("%s: what follows from the recipe is missing: %+v", m.ID, m)
		}
		if strings.Contains(strings.Split(m.About, "\n\n")[0], "\n") {
			t.Errorf("%s: about keeps the file's line breaks", m.ID)
		}
		if m.Check == nil || m.MacMemoryGB <= 0 {
			t.Errorf("%s: no check or Mac size", m.ID)
		}
	}
	if verified == 0 {
		t.Error("no verified model")
	}
	if c.Models[0].Status != Verified {
		t.Error("verified models come first")
	}
}

func TestBuildRefuses(t *testing.T) {
	recipe := `id = "tiny"
model = "tiny"
runtime = "llama.cpp"
memory = 1000
[[file]]
role = "model"
repo = "o/r"
revision = "%s"
path = "tiny.gguf"
size = 10
sha256 = "00"
`
	pinned := strings.Replace(recipe, "%s", strings.Repeat("a", 40), 1)
	cases := map[string]struct{ entry, recipe string }{
		"unknown status":         {`status = "maybe"`, pinned},
		"verified without check": {`status = "verified"` + "\nmac_memory_gb = 8", pinned},
		"unpinned recipe":        {`status = "verified"` + "\nmac_memory_gb = 8\n[model.check]\ndate = \"2026-12-21\"\non = \"a Mac\"", strings.Replace(recipe, "%s", "main", 1)},
		"unknown tag":            {`status = "testing"` + "\ntags = [\"magic\"]", ""},
		"http homepage":          {`status = "testing"` + "\nhomepage = \"http://example.com\"", ""},
	}
	for name, tc := range cases {
		root := t.TempDir()
		os.MkdirAll(filepath.Join(root, "catalog"), 0o755)
		ref := ""
		if tc.recipe != "" {
			os.WriteFile(filepath.Join(root, "tiny.toml"), []byte(tc.recipe), 0o644)
			ref = "recipe = \"tiny.toml\"\n"
		}
		src := "[[model]]\nid = \"tiny\"\nname = \"Tiny\"\nmaker = \"Us\"\nsummary = \"A test.\"\n" + ref + tc.entry + "\n"
		os.WriteFile(filepath.Join(root, "catalog", "models.toml"), []byte(src), 0o644)
		if _, err := Build(root, time.Now()); err == nil {
			t.Errorf("%s: built", name)
		}
	}
}
