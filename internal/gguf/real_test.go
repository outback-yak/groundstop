package gguf

import (
	"os"
	"strings"
	"testing"
)

// GGUF_REAL=<file>[,<file>] prints the shape of real model files.
func TestRealFiles(t *testing.T) {
	for _, p := range strings.Split(os.Getenv("GGUF_REAL"), ",") {
		if p == "" {
			t.Skip("GGUF_REAL not set")
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Read(f)
		f.Close()
		if err != nil {
			t.Fatal(p, err)
		}
		s := m.Shape()
		s.ChatTemplate = ""
		t.Logf("%s: %+v kv/tok f16=%d q8=%d tpl=%+v", p, s, s.KVBytesPerToken("f16"), s.KVBytesPerToken("q8_0"), ReadTemplate(m.String("tokenizer.chat_template")))
		for k, v := range m.KV {
			if strings.HasPrefix(k, s.Arch+".") && strings.Contains(k, "attention") {
				t.Logf("  %s = %v", k, v)
			}
		}
	}
}
