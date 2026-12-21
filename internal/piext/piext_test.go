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

// A guest is shown no host files, and its skills read as they did before
// skills became templates; a host agent gets the Mac's skill and tools on its
// PATH, and no advice that holds only in a guest.
func TestPlaces(t *testing.T) {
	guest := Files()
	for name, data := range guest {
		if strings.HasPrefix(name, "/bin/") || strings.HasPrefix(name, "/skills/macos-tools/") {
			t.Errorf("a guest is shown %s", name)
		}
		if strings.Contains(string(data), "{{") && strings.HasSuffix(name, ".md") {
			t.Errorf("%s is not rendered", name)
		}
	}
	for name, want := range map[string]string{
		"/skills/browser-check/SKILL.md": "node /usr/local/lib/groundstop/pagecheck.mjs index.html",
		"/skills/long-run/SKILL.md":      `git add -A && git commit -qm "<what>"`,
		"/skills/small-steps/SKILL.md":   "Commit with git if the folder is a repository",
		"/skills/threejs-scene/SKILL.md": "WebGL here is drawn in software",
	} {
		if !strings.Contains(string(guest[name]), want) {
			t.Errorf("the guest's %s lacks %q", name, want)
		}
	}

	host := FilesFor(Host, "/state/sandboxes/abc/host/lib")
	for _, name := range []string{"/bin/checkpoint", "/bin/pagecheck", "/skills/macos-tools/SKILL.md", "/gate.ts", "/kit.ts"} {
		if len(host[name]) == 0 {
			t.Errorf("a host agent lacks %s", name)
		}
	}
	for name, data := range host {
		text := string(data)
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		for _, wrong := range []string{"{{", "this Linux", "git commit", "git init` once", "drawn in software", "/usr/local/lib/groundstop", "the sandbox refuses"} {
			if strings.Contains(text, wrong) {
				t.Errorf("the host's %s says %q", name, wrong)
			}
		}
	}
	if !strings.Contains(string(host["/skills/browser-check/SKILL.md"]), "pagecheck index.html") ||
		!strings.Contains(string(host["/skills/long-run/SKILL.md"]), `checkpoint save "menu works"`) {
		t.Error("the host's skills do not name the tools on its PATH")
	}
	args := strings.Join(ArgsAt("/state/sandboxes/abc/host/lib", "/Users/me/project"), " ")
	for _, want := range []string{"-e /state/sandboxes/abc/host/lib/gate.ts", "--skill /state/sandboxes/abc/host/lib/skills", "--skill /Users/me/project/.agents/skills"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
}
