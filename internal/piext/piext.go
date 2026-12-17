// Package piext holds the extensions Groundstop loads into pi, the agent
// that runs in the guest (SPEC section 9). They are part of the Groundstop
// binary: the driver shows them to the guest read-only at Dir, so a guest
// cannot rewrite them and no file on the host has to be kept beside the
// binary.
//
//   - gate.ts asks for approval before a command that deletes, installs or
//     talks to the network. It is a courtesy of the agent, not a boundary.
//   - environment.ts tells the model where it runs and what it may reach.
//   - kit.ts repairs and guards tool calls of models that are weaker than
//     the ones pi was tuned on, checks the syntax of files the agent
//     changed, and gives it background jobs.
//   - pagecheck.mjs is a command-line checker for web pages: it drives the
//     guest's headless Chromium and prints a short report with screenshots.
//   - skills/ are pi skills: short guides the model reads when a task
//     matches them (browser checks, small steps, long runs, three.js).
//
// None of them is a control: the seal, approvals and the review of files
// are decided on the host.
package piext

import (
	"embed"
	"io/fs"
	"path"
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

// names are the extensions in the order pi loads them.
var names = []string{"gate.ts", "environment.ts", "kit.ts"}

//go:embed gate.ts environment.ts kit.ts pagecheck.mjs skills
var files embed.FS

// Files returns every file the guest sees inside Dir, by its path there
// with a leading slash: the extensions, the checker and the skills.
func Files() map[string][]byte {
	out := map[string][]byte{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		out["/"+name] = data
		return nil
	})
	if err != nil {
		panic("piext: " + err.Error()) // the files are part of the binary
	}
	return out
}

// Args returns the arguments that make pi load the extensions and nothing
// else: no extension of the guest's own. Skills are Groundstop's and the
// workspace's own (workspace is its path in the guest); pi's discovery of
// other skills stays off.
func Args(workspace string) []string {
	args := []string{"--no-extensions"}
	for _, name := range names {
		args = append(args, "-e", path.Join(Dir, name))
	}
	args = append(args, "--no-skills", "--skill", SkillsDir)
	if workspace != "" {
		args = append(args, "--skill", path.Join(workspace, WorkspaceSkills))
	}
	return args
}
