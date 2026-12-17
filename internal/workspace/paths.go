// Package workspace is what goes into a sandbox as a snapshot and what comes
// out of it as a change set (SPEC section 6): the baseline the host records
// when it copies the project folder in, the comparison of the guest's copy
// with it, the paths that are never or only on request written back, and
// writing a change set into the project folder.
//
// Everything that came out of the guest is hostile: its file names, sizes,
// content and the shape of its tree. Nothing here follows a link on the host,
// and nothing is written outside the project folder or through a folder that
// is not a real folder.
package workspace

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits on one path. A longer one is refused rather than handled.
const (
	maxPathBytes = 4096
	maxNameBytes = 255
)

// ValidPath reports whether p is a path Groundstop is willing to touch on
// the host: relative, made of plain components (no empty, "." or ".."), and
// free of control characters and invalid text.
func ValidPath(p string) bool {
	if p == "" || len(p) > maxPathBytes || !utf8.ValidString(p) || strings.HasPrefix(p, "/") {
		return false
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return false
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || len(part) > maxNameBytes {
			return false
		}
	}
	return true
}

// fold makes a name comparable the way the host's file system compares
// names. macOS ignores case and Unicode form, so ".GIT" and ".git" are one
// folder there. Without the Unicode tables this folds more than the file
// system does: combining marks and invisible characters are dropped, and
// full-width letters become their plain forms. For protected paths, folding
// too much only holds back more, which is the safe way to be wrong.
func fold(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Cf, r):
			return -1
		case r >= 0xFF01 && r <= 0xFF5E: // full-width forms of ASCII
			r -= 0xFEE0
		}
		return unicode.ToLower(unicode.ToUpper(r))
	}, name)
}

// heldNames are names that make a tool on the host run code when the
// project is opened, without the user choosing to run the project (SPEC
// 6.4). A path with one of them as any component is held.
var heldNames = map[string]string{
	".claude":            "Claude's configuration, loaded by itself when the project is opened",
	".pi":                "pi's configuration, loaded by itself when the project is opened",
	".vscode":            "VS Code's configuration, which can run tasks when the project is opened",
	".idea":              "JetBrains configuration, which can run tools when the project is opened",
	".cursor":            "Cursor's configuration, loaded by itself when the project is opened",
	".codex":             "Codex's configuration, loaded by itself when the project is opened",
	".gemini":            "Gemini's configuration, loaded by itself when the project is opened",
	".zed":               "Zed's configuration, loaded by itself when the project is opened",
	".devcontainer":      "a dev container definition, which editors build and run",
	".devcontainer.json": "a dev container definition, which editors build and run",
	".husky":             "git hooks, which run on commit",
	".githooks":          "git hooks, which run on commit",
	".envrc":             "direnv runs it when you enter the folder",
	".mcp.json":          "MCP servers an agent starts by itself",

	// Hooks that a tool installs or runs from a file in the project.
	".pre-commit-config.yaml": "pre-commit's hooks, which run on commit",
	"lefthook.yml":            "lefthook's hooks, which run on commit",
	"lefthook.yaml":           "lefthook's hooks, which run on commit",
	".lefthook.yml":           "lefthook's hooks, which run on commit",
	".lefthook.yaml":          "lefthook's hooks, which run on commit",
	// Run somewhere else with the repository's secrets once pushed.
	".github": "GitHub's workflows and settings, which run with the repository's secrets once pushed",
	// Configuration that names programs a package manager runs.
	".npmrc":      "npm's configuration, which can name the shell and the registry npm uses",
	".yarnrc.yml": "Yarn's configuration, which can name a program Yarn runs in its place",
	".cargo":      "cargo's configuration, which can name programs cargo runs when it builds",
	// Instructions an agent on this computer reads by itself.
	"agents.md":    "instructions an agent on this computer follows when it opens the project",
	"claude.md":    "instructions Claude follows when it opens the project",
	"gemini.md":    "instructions Gemini follows when it opens the project",
	".cursorrules": "instructions Cursor follows when it opens the project",
}

// gitOwn are the names git reads in a folder it takes for a repository:
// what a folder named .git holds. A folder with any other name that has
// HEAD, objects and refs is a repository to git all the same (a bare one),
// and a git command run in it does what its config and hooks say.
var gitOwn = map[string]bool{
	"head": true, "config": true, "config.worktree": true, "hooks": true, "objects": true, "refs": true,
	"packed-refs": true, "info": true, "commondir": true, "gitdir": true, "worktrees": true, "modules": true, "shallow": true,
}

const embeddedWhy = "part of a git repository that is not named .git (a folder with HEAD, objects and refs): a git command run there does what its config and hooks say"

// EmbeddedRepos finds the folders that git would take for a repository
// among the files of a tree: those that hold a file named HEAD and
// something under objects and under refs. paths are the tree's files,
// relative, with forward slashes. The result is keyed by the folded folder,
// "" for the top of the tree.
func EmbeddedRepos(paths []string) map[string]bool {
	const head, objects, refs = 1, 2, 4
	seen := map[string]int{}
	for _, p := range paths {
		parts := strings.Split(p, "/")
		dir := ""
		for i, part := range parts {
			name := fold(part)
			last := i == len(parts)-1
			switch {
			case last && name == "head":
				seen[dir] |= head
			case !last && name == "objects":
				seen[dir] |= objects
			case !last && name == "refs":
				seen[dir] |= refs
			}
			if dir == "" {
				dir = name
			} else {
				dir += "/" + name
			}
		}
	}
	out := map[string]bool{}
	for dir, got := range seen {
		if got == head|objects|refs {
			out[dir] = true
		}
	}
	return out
}

// InEmbeddedRepo reports whether p is one of git's own files in one of
// repos (from EmbeddedRepos).
func InEmbeddedRepo(repos map[string]bool, p string) bool {
	if len(repos) == 0 {
		return false
	}
	dir := ""
	for _, part := range strings.Split(p, "/") {
		name := fold(part)
		if repos[dir] && gitOwn[name] {
			return true
		}
		if dir == "" {
			dir = name
		} else {
			dir += "/" + name
		}
	}
	return false
}

const neverWhy = "inside a .git folder or a .git file: Groundstop never writes git's own files"

// Rules decide where a path stands with the host.
type Rules struct {
	// Exclude are names skipped in both directions, at any depth.
	Exclude []string
	// Held are further names held at any depth (from host configuration).
	Held []string
	// HeldPaths are folders whose content is held: the repository's
	// core.hooksPath. They are relative to the top of the repository, which
	// is the project unless Prefix says otherwise.
	HeldPaths []string
	// Prefix is where the project lies in the repository it is part of: ""
	// at its top, "docs/site" two folders down. A path is judged with it in
	// front, so that a project that is a folder named .vscode, or one inside
	// .git, has its files held or never written as they would be from the
	// top. Excluded names are names inside the project only.
	Prefix string
}

// Class is where a path stands.
type Class int

const (
	// Ordinary paths are applied when the user applies.
	Ordinary Class = iota
	// Held paths are applied only when the user releases them.
	Held
	// Never paths are never written, replaced or deleted.
	Never
	// Excluded paths are not part of the workspace at all.
	Excluded
)

// Classify says where a path stands, and for a held one why.
func (r Rules) Classify(p string) (Class, string) {
	parts := strings.Split(p, "/")
	var folded []string
	if r.Prefix != "" {
		for _, part := range strings.Split(r.Prefix, "/") {
			folded = append(folded, fold(part))
		}
	}
	above := len(folded)
	for _, part := range parts {
		folded = append(folded, fold(part))
	}
	for _, part := range folded {
		if part == ".git" {
			return Never, neverWhy
		}
	}
	for i, part := range parts {
		for _, name := range r.Exclude {
			if part == name || folded[above+i] == fold(name) {
				return Excluded, ""
			}
		}
	}
	for _, part := range folded {
		if why, ok := heldNames[part]; ok {
			return Held, why
		}
		if strings.HasSuffix(part, ".code-workspace") {
			return Held, "a VS Code workspace file, which can run tasks when it is opened"
		}
		for _, name := range r.Held {
			if part == fold(name) {
				return Held, "held by this computer's configuration"
			}
		}
	}
	whole := strings.Join(folded, "/")
	for _, dir := range r.HeldPaths {
		d := fold(dir)
		if whole == d || strings.HasPrefix(whole, d+"/") {
			return Held, "the repository's git hooks folder (core.hooksPath), which runs on commit"
		}
	}
	return Ordinary, ""
}

// ProtectedNames lists the names a live mount must present read-only.
func ProtectedNames(r Rules) []string {
	out := []string{".git"}
	for name := range heldNames {
		out = append(out, name)
	}
	out = append(out, r.Held...)
	out = append(out, r.HeldPaths...)
	return out
}

// CheckSource refuses a workspace source that a sandbox file may not name:
// git's own folder or one inside it, and a folder of tool configuration
// (.vscode, .claude and the like) between the sandbox file's folder and the
// source. From inside such a folder the files no longer carry the name that
// protects them, so a sandbox file that came with a project could have
// them written back as ordinary files. dir is the folder of the sandbox
// file, or the folder the user named when there is none; both paths are
// real and absolute.
func CheckSource(dir, source string) error {
	for _, part := range strings.Split(filepath.ToSlash(source), "/") {
		if fold(part) == ".git" {
			return fmt.Errorf("workspace.source: %s is git's own folder, or inside it; Groundstop never writes there", source)
		}
	}
	rel, err := filepath.Rel(dir, source)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil // the folder itself, or one outside it, which needs acceptance
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if why, ok := heldNames[fold(part)]; ok {
			return fmt.Errorf("workspace.source: %s is inside %s (%s); a sandbox file cannot name such a folder. To work in it, start the sandbox on that folder itself", source, part, why)
		}
	}
	return nil
}

// gitSays runs the host's git in a folder and returns what it printed, or
// "". The host's git reads the user's own configuration, never the guest's.
func gitSays(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// within returns p relative to top, with forward slashes, when p is top or
// lies inside it and the result is a path Groundstop touches; ok is false
// otherwise. "" is top itself.
func within(top, p string) (rel string, ok bool) {
	r, err := filepath.Rel(top, p)
	if err != nil {
		return "", false
	}
	if r == "." {
		return "", true
	}
	r = filepath.ToSlash(r)
	if !ValidPath(r) {
		return "", false
	}
	return r, true
}

// repoTop returns the top folder of the work tree that holds source, real
// and absolute, or "" when source is in none (or git is not installed).
func repoTop(source string) string {
	top := gitSays(source, "rev-parse", "--show-toplevel")
	if top == "" || !filepath.IsAbs(top) {
		return ""
	}
	if real, err := filepath.EvalSymlinks(top); err == nil {
		top = real
	}
	return top
}

// HooksPath returns the repository's core.hooksPath when it is a folder
// inside the repository whose top is top, relative to that top, or "". A
// relative core.hooksPath is relative to the top; an absolute one counts
// when it lies inside.
func HooksPath(top string) string {
	hooks := gitSays(top, "config", "--type=path", "--get", "core.hooksPath")
	if hooks == "" {
		return ""
	}
	if !filepath.IsAbs(hooks) {
		hooks = filepath.Join(top, hooks)
	}
	hooks = filepath.Clean(hooks)
	if real, err := filepath.EvalSymlinks(hooks); err == nil {
		hooks = real
	}
	rel, ok := within(top, hooks)
	if !ok || rel == "" {
		return ""
	}
	return rel
}

// RulesFor returns the rules of a sandbox's workspace: its excluded names,
// where the workspace lies in its repository, and the repository's hooks
// folder when it has one of its own. source is real and absolute.
func RulesFor(source string, exclude []string) Rules {
	r := Rules{Exclude: append([]string{}, exclude...)}
	if real, err := filepath.EvalSymlinks(source); err == nil {
		source = real
	}
	// Inside git's own folder git names no work tree. Nothing there is
	// ever written, whatever started the sandbox.
	for _, part := range strings.Split(filepath.ToSlash(source), "/") {
		if fold(part) == ".git" {
			r.Prefix = ".git"
			return r
		}
	}
	top := repoTop(source)
	if top == "" {
		return r
	}
	prefix, ok := within(top, source)
	if !ok {
		return r
	}
	r.Prefix = prefix
	if hooks := HooksPath(top); hooks != "" {
		r.HeldPaths = []string{hooks}
	}
	return r
}
