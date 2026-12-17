package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
)

// The workspace's commands (docs/API.md, SPEC 6 and 12). Paths and file
// content in a change set are the guest's: they are printed through
// plainText, never raw.

// wsPaths is a flag that may be given more than once.
type wsPaths []string

func (p *wsPaths) String() string     { return strings.Join(*p, ",") }
func (p *wsPaths) Set(v string) error { *p = append(*p, v); return nil }

// wsOpen parses a workspace command and finds its sandbox. It returns the
// client and identifier, or the exit code to use.
func (a *App) wsOpen(c *command, synopsis string, args []string, min, max int) (*client.Client, string, int) {
	if code := a.parse(c, synopsis, args, min, max); code >= 0 {
		return nil, "", code
	}
	cl, err := a.connect()
	if err != nil {
		return nil, "", a.fail(c, err)
	}
	id, code := a.sandbox(c, cl, synopsis, c.args[0])
	return cl, id, code
}

// ---- sandbox collect ----

func (a *App) cmdSandboxCollect(args []string) int {
	const synopsis = "sandbox collect <sandbox> [--json]"
	c := a.newCommand("sandbox collect")
	c.about = "Copies the agent's workspace out now and shows what changed. It replaces the pending change set."
	cl, id, code := a.wsOpen(c, synopsis, args, 1, 1)
	if code >= 0 {
		return code
	}
	set, err := cl.Collect(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(set)
	} else {
		a.printChangeSet(set)
	}
	return ExitOK
}

// ---- sandbox diff ----

func (a *App) cmdSandboxDiff(args []string) int {
	const synopsis = "sandbox diff <sandbox> [path] [--json]"
	c := a.newCommand("sandbox diff")
	c.about = "Lists the pending change set, or shows one file of it as a unified diff."
	cl, id, code := a.wsOpen(c, synopsis, args, 1, 2)
	if code >= 0 {
		return code
	}
	set, err := cl.Changes(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if len(c.args) == 1 {
		if *c.json {
			a.printJSON(set)
		} else {
			a.printChangeSet(set)
		}
		return ExitOK
	}
	if set.N == 0 {
		return a.fail(c, &api.Error{Code: api.CodeNotFound, Message: "nothing is pending in this sandbox"})
	}
	d, err := cl.Diff(background(), id, set.N, c.args[1])
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(d)
		return ExitOK
	}
	writeUnifiedDiff(a.Stdout, d)
	return ExitOK
}

// ---- sandbox apply ----

func (a *App) cmdSandboxApply(args []string) int {
	const synopsis = "sandbox apply <sandbox> [--release path]... [--only path]... [--json]"
	c := a.newCommand("sandbox apply")
	c.about = "Writes the pending change set into the project folder. Replaced and deleted files are backed up first.\n" +
		"Held files (git hooks, editor and agent configuration) are written only when released by --release;\n" +
		"nothing under .git is ever written. A file you changed in the project folder meanwhile is a conflict\n" +
		"and is left as it is. Exits with 4 when something waits for you."
	var release, only wsPaths
	c.fs.Var(&release, "release", "let this held path (or folder) through; may be repeated")
	c.fs.Var(&only, "only", "apply only this path (or folder); may be repeated")
	cl, id, code := a.wsOpen(c, synopsis, args, 1, 1)
	if code >= 0 {
		return code
	}
	set, err := cl.Changes(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if set.N == 0 {
		if *c.json {
			a.printJSON(api.ApplyResult{Applied: []string{}, Held: []string{}, Conflicts: []string{}})
		} else {
			fmt.Fprintln(a.Stdout, "Nothing is pending in this sandbox.")
		}
		return ExitOK
	}
	res, err := cl.Apply(background(), id, set.N, api.ApplyRequest{Release: release, Only: only})
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(res)
	} else {
		fmt.Fprintf(a.Stdout, "Applied %d file(s) of change set %d.\n", len(res.Applied), set.N)
		for _, p := range res.Applied {
			fmt.Fprintf(a.Stdout, "  %s\n", plainText(p, 0))
		}
		if res.Backup != "" {
			fmt.Fprintf(a.Stdout, "What was replaced or deleted is kept in %s\n", res.Backup)
		}
		if len(res.Held) > 0 {
			why := map[string]string{}
			for _, f := range set.Files {
				why[f.Path] = f.HeldWhy
			}
			fmt.Fprintf(a.Stdout, "Held, not written (%d):\n", len(res.Held))
			for _, p := range res.Held {
				fmt.Fprintf(a.Stdout, "  %s  (%s)\n", plainText(p, 0), why[p])
			}
			fmt.Fprintln(a.Stdout, "Read a held file with: groundstop sandbox diff <sandbox> <path>; release it with: --release <path>. Nothing under .git is ever written.")
		}
		if len(res.Conflicts) > 0 {
			fmt.Fprintf(a.Stdout, "Conflicts, not written: the project folder changed there since the copy (%d):\n", len(res.Conflicts))
			for _, p := range res.Conflicts {
				fmt.Fprintf(a.Stdout, "  %s\n", plainText(p, 0))
			}
		}
	}
	if len(res.Held) > 0 || len(res.Conflicts) > 0 {
		return ExitWaiting
	}
	return ExitOK
}

// ---- sandbox discard ----

func (a *App) cmdSandboxDiscard(args []string) int {
	const synopsis = "sandbox discard <sandbox> [--json]"
	c := a.newCommand("sandbox discard")
	c.about = "Drops the pending change set. The project folder is not touched. What it held is not offered\n" +
		"again unless the agent changes those files further."
	cl, id, code := a.wsOpen(c, synopsis, args, 1, 1)
	if code >= 0 {
		return code
	}
	set, err := cl.Changes(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if set.N == 0 {
		if *c.json {
			a.printJSON(api.Discarded{})
		} else {
			fmt.Fprintln(a.Stdout, "Nothing is pending in this sandbox.")
		}
		return ExitOK
	}
	res, err := cl.Discard(background(), id, set.N)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(res)
	} else {
		fmt.Fprintf(a.Stdout, "Discarded change set %d (%d file(s)).\n", set.N, len(set.Files))
	}
	return ExitOK
}

// printChangeSet lists a change set, one file a line.
func (a *App) printChangeSet(set api.ChangeSet) {
	if set.N == 0 {
		fmt.Fprintln(a.Stdout, "Nothing is pending in this sandbox.")
		return
	}
	k := set.Counts
	fmt.Fprintf(a.Stdout, "Change set %d, collected %s: %d added, %d modified, %d deleted; %d held, %d conflicts.\n",
		set.N, set.Collected, k.Added, k.Modified, k.Deleted, k.Held, k.Conflicts)
	for _, f := range set.Files {
		mark := map[string]string{"added": "A", "modified": "M", "deleted": "D"}[f.Status]
		note := ""
		if f.Binary {
			note += "  binary"
		}
		switch {
		case f.ModeChanged && f.Executable:
			note += "  made executable"
		case f.ModeChanged:
			note += "  no longer executable"
		case f.Status == "added" && f.Executable:
			note += "  executable"
		}
		if f.Held {
			note += "  held: " + f.HeldWhy
		}
		if f.Conflict {
			note += "  conflict: changed in the project folder"
		}
		fmt.Fprintf(a.Stdout, "  %s %s%s\n", mark, plainText(f.Path, 0), note)
	}
	if set.Truncated {
		fmt.Fprintf(a.Stdout, "  … and more; only the first %d are listed\n", len(set.Files))
	}
}

// ---- unified diff ----

// writeUnifiedDiff prints a file's change as a unified diff with three lines
// of context. Every line is guest text and goes through plainText.
func writeUnifiedDiff(w io.Writer, d api.FileDiff) {
	path := plainText(d.Path, 0)
	if d.Binary {
		fmt.Fprintf(w, "Binary file %s %s\n", path, d.Status)
		return
	}
	switch {
	case d.ModeChanged && d.Executable:
		fmt.Fprintf(w, "mode of %s: made executable\n", path)
	case d.ModeChanged:
		fmt.Fprintf(w, "mode of %s: no longer executable\n", path)
	case d.Status == "added" && d.Executable:
		fmt.Fprintf(w, "mode of %s: executable\n", path)
	}
	oldName, newName := "a/"+path, "b/"+path
	var oldText, newText string
	if d.Old != nil {
		oldText = *d.Old
	} else {
		oldName = "/dev/null"
	}
	if d.New != nil {
		newText = *d.New
	} else {
		newName = "/dev/null"
	}
	fmt.Fprintf(w, "--- %s\n+++ %s\n", oldName, newName)
	a, b := splitLines(oldText), splitLines(newText)
	ops := diffLines(a, b)
	for _, h := range hunks(ops, 3) {
		fmt.Fprintf(w, "@@ -%s +%s @@\n", hunkRange(h.aStart, h.aLen), hunkRange(h.bStart, h.bLen))
		for _, op := range ops[h.from:h.to] {
			line := strings.TrimSuffix(op.text, "\n")
			fmt.Fprintf(w, "%c%s\n", op.kind, plainText(line, 0))
			if !strings.HasSuffix(op.text, "\n") {
				fmt.Fprintln(w, `\ No newline at end of file`)
			}
		}
	}
	if d.Truncated {
		fmt.Fprintln(w, "(the file is longer than what is shown; only its beginning was compared)")
	}
}

// splitLines splits text into lines that keep their line break.
func splitLines(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

type diffOp struct {
	kind byte // ' ', '-' or '+'
	text string
}

// diffLines finds a shortest edit between two lists of lines: the common
// start and end are kept, and the middle is compared line by line when that
// is small enough, or shown as replaced when it is not.
func diffLines(a, b []string) []diffOp {
	var ops []diffOp
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	for _, l := range a[:pre] {
		ops = append(ops, diffOp{' ', l})
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(ma)*len(mb) <= 4_000_000 {
		// Longest common subsequence, from the end.
		n, m := len(ma), len(mb)
		lcs := make([][]int32, n+1)
		for i := range lcs {
			lcs[i] = make([]int32, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else if lcs[i+1][j] >= lcs[i][j+1] {
					lcs[i][j] = lcs[i+1][j]
				} else {
					lcs[i][j] = lcs[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n || j < m {
			switch {
			case i < n && j < m && ma[i] == mb[j]:
				ops = append(ops, diffOp{' ', ma[i]})
				i, j = i+1, j+1
			case j < m && (i == n || lcs[i][j+1] > lcs[i+1][j]):
				ops = append(ops, diffOp{'+', mb[j]})
				j++
			default:
				ops = append(ops, diffOp{'-', ma[i]})
				i++
			}
		}
	} else {
		for _, l := range ma {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range mb {
			ops = append(ops, diffOp{'+', l})
		}
	}
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, diffOp{' ', l})
	}
	return ops
}

type hunk struct {
	from, to     int // ops[from:to]
	aStart, aLen int
	bStart, bLen int
}

// hunks groups changed lines with up to ctx lines of context around them.
func hunks(ops []diffOp, ctx int) []hunk {
	var out []hunk
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		from := i - ctx
		if from < 0 {
			from = 0
		}
		if len(out) > 0 && from <= out[len(out)-1].to {
			from = out[len(out)-1].from
			out = out[:len(out)-1]
		}
		// Extend while changes are within 2*ctx lines of each other.
		to := i
		for to < len(ops) {
			if ops[to].kind != ' ' {
				to++
				continue
			}
			run := to
			for run < len(ops) && ops[run].kind == ' ' {
				run++
			}
			if run < len(ops) && run-to <= 2*ctx {
				to = run
				continue
			}
			to += ctx
			if to > len(ops) {
				to = len(ops)
			}
			break
		}
		h := hunk{from: from, to: to}
		aLine, bLine := 1, 1
		for _, op := range ops[:from] {
			if op.kind != '+' {
				aLine++
			}
			if op.kind != '-' {
				bLine++
			}
		}
		h.aStart, h.bStart = aLine, bLine
		for _, op := range ops[from:to] {
			if op.kind != '+' {
				h.aLen++
			}
			if op.kind != '-' {
				h.bLen++
			}
		}
		out = append(out, h)
		i = to
	}
	return out
}

// hunkRange writes a hunk's start and length the way unified diffs do: an
// empty side starts at the line before it.
func hunkRange(start, n int) string {
	if n == 0 {
		start--
	}
	if n == 1 {
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d,%d", start, n)
}
