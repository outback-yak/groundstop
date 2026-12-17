package cli

import (
	"fmt"
)

// ---- sandbox rename ----

func (a *App) cmdSandboxRename(args []string) int {
	const synopsis = `sandbox rename <sandbox> "name" [--json]`
	c := a.newCommand("sandbox rename")
	c.about = "Gives a sandbox a name of your own, whether it runs or not. Groundstop never\n" +
		"replaces a name you gave. A name with spaces cannot be typed as a <sandbox> in\n" +
		"other commands; use the sandbox's identifier there."
	cl, id, rest, code := a.channelCommand(c, synopsis, args, 2)
	if code >= 0 {
		return code
	}
	if len(rest) != 1 {
		return a.usageError(c, synopsis, "give the new name, in quotes if it has spaces")
	}
	sb, err := cl.Rename(background(), id, rest[0])
	if err != nil {
		return a.fail(c, err)
	}
	text := fmt.Sprintf("Sandbox %s is now called %q.", sb.ID, plainText(sb.Name, 128))
	if !refShape.MatchString(sb.Name) {
		text += "\nThat name cannot be typed as a <sandbox> in commands; use " + sb.ID + " there."
	}
	return a.channelDone(c, sb, text)
}
