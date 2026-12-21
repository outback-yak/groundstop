// Package piext holds the extensions Groundstop loads into pi (SPEC section
// 9). They are part of the Groundstop binary. In a guest the driver shows
// them read-only at Dir, so a guest cannot rewrite them and no file on the
// host has to be kept beside the binary. On the host (SPEC 14.1) the driver
// writes them into the sandbox's folder before each start.
//
//   - gate.ts asks for approval before a command that deletes, installs or
//     talks to the network, and on the host before more. It is a courtesy of
//     the agent, not a boundary.
//   - environment.ts tells the model where it runs and what it may reach.
//   - kit.ts repairs and guards tool calls of models that are weaker than
//     the ones pi was tuned on, checks the syntax of files the agent
//     changed, and gives it background jobs.
//   - pagecheck.mjs is a command-line checker for web pages: it drives a
//     headless browser (the guest's Chromium, or the Mac's Chrome) and prints
//     a short report with screenshots.
//   - bin/ is put on the PATH of an agent on the host: checkpoint keeps
//     restorable states of its work in a repository of its own, outside the
//     user's, and pagecheck runs the checker (host only).
//   - skills/ are pi skills: short guides the model reads when a task
//     matches them (browser checks, small steps, long runs, three.js, and on
//     the host the Mac's tools). A SKILL.md is a template of text/template:
//     .Host says the agent runs on the host, .Lib is where these files are,
//     and .Pagecheck is the command that runs the checker.
//
// None of them is a control: the seal, approvals and the review of files
// are decided on the host, and an agent on the host is not contained at all.
package piext

import (
	"bytes"
	"embed"
	"io/fs"
	"path"
	"strings"
	"text/template"
)

// Dir is where the guest finds the extensions.
const Dir = "/usr/local/lib/groundstop"

// SkillsDir is where the guest finds Groundstop's skills.
const SkillsDir = Dir + "/skills"

// WorkspaceSkills is where, relative to the workspace, the project's own
// skills are looked for: the Agent Skills location. pi loads them from an
// explicit path without asking for project trust, and a missing folder is
// only a warning.
const WorkspaceSkills = ".agents/skills"

// Place is where pi runs.
type Place string

const (
	// Guest is a virtual machine.
	Guest Place = "guest"
	// Host is this computer, with the user's rights (SPEC 14.1).
	Host Place = "host"
)

// names are the extensions in the order pi loads them.
var names = []string{"gate.ts", "environment.ts", "kit.ts"}

// hostOnly are files a guest is never shown, and guestOnly the reverse: a
// skill is left out by its folder.
var (
	hostOnly  = []string{"bin/", "skills/macos-tools/"}
	guestOnly = []string{}
)

//go:embed gate.ts environment.ts kit.ts pagecheck.mjs bin skills
var files embed.FS

// Files returns every file a guest sees inside Dir, by its path there with a
// leading slash: the extensions, the checker and the skills.
func Files() map[string][]byte { return FilesFor(Guest, Dir) }

// FilesFor returns every file an agent at place is shown, by its path inside
// dir with a leading slash, where dir is the folder the agent finds them in.
// Skills are rendered for that place.
func FilesFor(place Place, dir string) map[string][]byte {
	out := map[string][]byte{}
	data := struct {
		Host      bool
		Lib       string
		Pagecheck string
	}{place == Host, dir, "node " + path.Join(dir, "pagecheck.mjs")}
	if place == Host {
		data.Pagecheck = "pagecheck" // on the agent's PATH, from bin/
	}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !shown(place, name) {
			return err
		}
		body, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		if strings.HasPrefix(name, "skills/") && strings.HasSuffix(name, ".md") {
			t, err := template.New(name).Option("missingkey=error").Parse(string(body))
			if err != nil {
				return err
			}
			var b bytes.Buffer
			if err := t.Execute(&b, data); err != nil {
				return err
			}
			body = b.Bytes()
		}
		out["/"+name] = body
		return nil
	})
	if err != nil {
		panic("piext: " + err.Error()) // the files are part of the binary, and tested
	}
	return out
}

// shown reports whether the file name is shown to an agent at place.
func shown(place Place, name string) bool {
	other := hostOnly
	if place == Host {
		other = guestOnly
	}
	for _, p := range other {
		if name == p || strings.HasSuffix(p, "/") && strings.HasPrefix(name, p) {
			return false
		}
	}
	return true
}

// Args returns the arguments that make a guest's pi load the extensions and
// nothing else: no extension of the guest's own. Skills are Groundstop's and
// the workspace's own (workspace is its path in the guest); pi's discovery
// of other skills stays off.
func Args(workspace string) []string { return ArgsAt(Dir, workspace) }

// ArgsAt is Args for extensions found in dir.
func ArgsAt(dir, workspace string) []string {
	args := []string{"--no-extensions"}
	for _, name := range names {
		args = append(args, "-e", path.Join(dir, name))
	}
	args = append(args, "--no-skills", "--skill", path.Join(dir, "skills"))
	if workspace != "" {
		args = append(args, "--skill", path.Join(workspace, WorkspaceSkills))
	}
	return args
}
