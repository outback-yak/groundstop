package webapp

import (
	"regexp"
	"strings"
	"testing"
)

// The page's scripts are classic scripts that share one global scope, so a
// top-level name declared in two of them is not an error: the later
// function silently replaces the earlier one everywhere. (The network log
// once never loaded because app.js declared its own loadLog.)
func TestScriptsDeclareEachNameOnce(t *testing.T) {
	page, err := web.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	src := regexp.MustCompile(`<script src="/assets/([a-z0-9_.-]+\.js)"></script>`)
	decl := regexp.MustCompile(`(?m)^(?:async\s+)?(?:function\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)`)
	where := map[string]string{}
	scripts := 0
	for _, m := range src.FindAllStringSubmatch(string(page), -1) {
		name := m[1]
		if strings.Contains(name, "/") {
			continue // vendored code keeps its names inside its own scope
		}
		body, err := web.ReadFile("web/" + name)
		if err != nil {
			t.Fatalf("index.html loads %s: %v", name, err)
		}
		scripts++
		for _, d := range decl.FindAllStringSubmatch(string(body), -1) {
			if first, ok := where[d[1]]; ok {
				t.Errorf("%s is declared at the top level of both %s and %s; the later one replaces the other", d[1], first, name)
				continue
			}
			where[d[1]] = name
		}
	}
	if scripts < 5 {
		t.Fatalf("found %d of the page's scripts in index.html; the pattern no longer matches its script tags", scripts)
	}
}
