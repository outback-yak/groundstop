package daemon

import (
	"strings"
	"testing"
)

// SPEC 8.1: what a model's answer becomes.
func TestCleanName(t *testing.T) {
	long := strings.Repeat("word ", 20)
	for answer, want := range map[string]string{
		"Fix flaky login test":                   "Fix flaky login test",
		"\n  \"Fix flaky login test.\"  \nMore…": "Fix flaky login test",
		"**Title:** Dark mode settings":          "Dark mode settings",
		"name: “Résumé parser”":                  "Résumé parser",
		"Hide   workspace\tfolder":               "Hide workspace folder",
		long:                                     strings.TrimSpace(strings.Repeat("word ", 12)),
		strings.Repeat("x", 70):                  strings.Repeat("x", 60),
		"c0ffee":                                 "",
		"12345":                                  "",
		"\"\"":                                   "",
		"":                                       "",
		"...":                                    "",
	} {
		if got := cleanName(answer); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", answer, got, want)
		}
	}
	if got := namingText("", strings.Repeat("é", 2100)); got != "Task:\n"+strings.Repeat("é", 2000) {
		t.Errorf("namingText cuts by character: %d bytes", len(got))
	}
}
