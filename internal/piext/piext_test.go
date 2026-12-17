package piext

import (
	"strings"
	"testing"
)

// The guest gets the extensions, the checker and every skill, and pi is
// told to load the skills and nothing it would discover itself.
func TestFilesAndArgs(t *testing.T) {
	files := Files()
	for _, name := range []string{"/gate.ts", "/environment.ts", "/kit.ts", "/pagecheck.mjs",
		"/skills/browser-check/SKILL.md", "/skills/long-run/SKILL.md", "/skills/small-steps/SKILL.md",
		"/skills/threejs-scene/SKILL.md", "/skills/threejs-scene/references/pitfalls.md"} {
		if len(files[name]) == 0 {
			t.Errorf("%s is missing", name)
		}
	}
	for name, data := range files {
		if strings.HasSuffix(name, "/SKILL.md") {
			head := string(data)
			if !strings.HasPrefix(head, "---\nname: ") || !strings.Contains(head, "\ndescription: ") {
				t.Errorf("%s has no frontmatter with a name and a description", name)
			}
			if want := strings.Split(name, "/")[2]; !strings.HasPrefix(head, "---\nname: "+want+"\n") {
				t.Errorf("%s is not named %s", name, want)
			}
		}
	}
	args := strings.Join(Args("/workspace"), " ")
	for _, want := range []string{"--no-extensions", "-e /usr/local/lib/groundstop/kit.ts", "--no-skills",
		"--skill /usr/local/lib/groundstop/skills", "--skill /workspace/.agents/skills"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
}
