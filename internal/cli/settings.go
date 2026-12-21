package cli

import (
	"fmt"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/hostconfig"
)

// ---- settings ----

// cmdSettings shows or changes the settings of config.toml that the web
// app offers too (GET and PUT /v1/host/settings): how sandboxes are named,
// and whether a sandbox may run its agent on this computer itself
// (SPEC 14.1). Turning the last on shows its warning and asks.
func (a *App) cmdSettings(args []string) int {
	const synopsis = "settings [host-agents on|off | naming model|task|folder] [--yes] [--json]"
	c := a.newCommand("settings")
	c.about = "Shows the host's settings, or changes one. host-agents lets a sandbox run its agent on this computer itself, " +
		"with your rights and NOT in a sandbox, when you confirm it as it starts; naming is how sandboxes without a name get one."
	yes := c.fs.Bool("yes", false, "turn host-agents on without asking")
	if code := a.parse(c, synopsis, args, 0, 2); code >= 0 {
		return code
	}
	if len(c.args) == 1 {
		return a.usageError(c, synopsis, "say what to set it to, such as: settings host-agents off")
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	var out api.HostSettings
	if len(c.args) == 0 {
		out, err = cl.HostSettings(background())
	} else {
		var req api.HostSettings
		switch name, value := c.args[0], c.args[1]; name {
		case "host-agents":
			var on bool
			switch value {
			case "on":
				on = true
			case "off":
			default:
				return a.usageError(c, synopsis, "host-agents is on or off")
			}
			if on && !*yes {
				current, err := cl.HostSettings(background())
				if err != nil {
					return a.fail(c, err)
				}
				warning := ""
				if current.HostAgentsStatus != nil {
					warning = current.HostAgentsStatus.Warning
				}
				if *c.json || !a.Interactive {
					return a.fail(c, fmt.Errorf("turning host-agents on needs --yes when nobody can be asked: %s", warning))
				}
				fmt.Fprintf(a.Stderr, "WARNING: an agent run this way is NOT in a sandbox.\n%s\n\n", wrap(warning, 76))
				fmt.Fprintln(a.Stderr, wrap("With this on, the folder field and the seal menu offer \"on this computer\", and every such sandbox asks you again, with this warning, each time it starts.", 76))
				if !a.confirm("\nAllow agents on this computer?") {
					fmt.Fprintln(a.Stderr, "Left off.")
					return ExitWaiting
				}
			}
			req.HostAgents = &on
		case "naming":
			if !hostconfig.ValidNamingMode(value) {
				return a.usageError(c, synopsis, "naming is model, task or folder")
			}
			req.Naming = value
		default:
			return a.usageError(c, synopsis, fmt.Sprintf("there is no setting %q (host-agents, naming)", name))
		}
		out, err = cl.SetHostSettings(background(), req)
	}
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(out)
		return ExitOK
	}
	host := "off"
	if out.HostAgents != nil && *out.HostAgents {
		host = "on"
		if st := out.HostAgentsStatus; st != nil && !st.Ready && st.Problem != "" {
			host += " (but " + st.Problem + ")"
		}
	}
	fmt.Fprintf(a.Stdout, "naming       %s\nhost-agents  %s\n", out.Naming, host)
	return ExitOK
}
