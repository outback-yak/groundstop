package cli

// The commands of this file are specified in docs/API.md and SPEC section 12.

import (
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/gateway"
	"github.com/outback-yak/groundstop/internal/sandboxfile"
	"github.com/outback-yak/groundstop/internal/store"
)

// netHosts is a flag given once per host. set records that it was given at
// all, so that --allow "" can empty the list.
type netHosts struct {
	hosts []string
	set   bool
}

func (h *netHosts) String() string { return strings.Join(h.hosts, ",") }

func (h *netHosts) Set(v string) error {
	h.set = true
	if v = strings.TrimSpace(v); v != "" {
		h.hosts = append(h.hosts, v)
	}
	return nil
}

// registriesWarning is shown wherever the registries option is turned on
// (SPEC 7.2).
const registriesWarning = "Package registries open downloads (GET and HEAD) from common package managers' registries. " +
	"Warning: what the agent asks those registries for, and when, still reaches them, which can carry information out, " +
	"and a package can bring code or instructions into the sandbox."

// ---- sandbox net ----

func (a *App) cmdSandboxNet(args []string) int {
	const synopsis = "sandbox net <sandbox> [sealed|gated|open] [--allow host]... [--registries on|off] [--yes] [--json]"
	c := a.newCommand("sandbox net")
	c.about = "Shows a sandbox's network policy and what it reached, or changes the policy.\n" +
		"A running sandbox takes a change at once and its agent is told; a stopped one at its next start.\n" +
		"--allow replaces the list of hosts (give it once per host; --allow \"\" empties it).\n" +
		"Moving to open, or turning registries on, asks first."
	var allow netHosts
	c.fs.Var(&allow, "allow", "a host a gated sandbox may reach: example.com or *.example.com")
	registries := c.fs.String("registries", "", "on or off: downloads from common package registries in gated mode")
	yes := c.fs.Bool("yes", false, "do not ask before opening the network")
	if code := a.parse(c, synopsis, args, 1, 2); code >= 0 {
		return code
	}
	var req api.NetworkRequest
	if len(c.args) == 2 {
		mode := c.args[1]
		if err := gateway.CheckMode(mode); err != nil {
			return a.usageError(c, synopsis, err.Error())
		}
		req.Mode = &mode
	}
	if allow.set {
		hosts := append([]string{}, allow.hosts...)
		if _, err := gateway.CheckAllow(hosts); err != nil {
			return a.usageError(c, synopsis, err.Error())
		}
		req.Allow = &hosts
	}
	switch *registries {
	case "":
	case "on", "off":
		on := *registries == "on"
		req.Registries = &on
	default:
		return a.usageError(c, synopsis, "--registries must be on or off")
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	id, code := a.sandbox(c, cl, synopsis, c.args[0])
	if code >= 0 {
		return code
	}
	cur, err := cl.Network(background(), id)
	if err != nil {
		return a.fail(c, err)
	}
	if req.Mode == nil && req.Allow == nil && req.Registries == nil {
		if *c.json {
			a.printJSON(cur)
			return ExitOK
		}
		a.printNetwork(id, cur)
		return ExitOK
	}

	// Widening asks first (SPEC 7); narrowing does not.
	opening := req.Mode != nil && *req.Mode == gateway.Open && cur.Mode != gateway.Open
	registriesOn := req.Registries != nil && *req.Registries && !cur.Registries
	if registriesOn && !*c.json {
		fmt.Fprintln(a.Stderr, registriesWarning)
	}
	if (opening || registriesOn) && !*yes {
		what := "open the network of sandbox " + id + " to any public host"
		if !opening {
			what = "let sandbox " + id + " download from package registries"
		}
		if !a.Interactive || *c.json {
			msg := fmt.Sprintf("this would %s. Pass --yes to confirm.", what)
			if *c.json {
				a.printJSON(api.ErrorBody{Error: &api.Error{Code: "confirmation_required", Message: msg}})
			} else {
				fmt.Fprintf(a.Stderr, "groundstop sandbox net: %s\n", msg)
			}
			return ExitWaiting
		}
		if !a.confirm(strings.ToUpper(what[:1]) + what[1:] + "?") {
			fmt.Fprintln(a.Stderr, "Not changed.")
			return ExitWaiting
		}
	}
	sb, err := cl.SetNetwork(background(), id, req)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(sb)
		return ExitOK
	}
	n := sb.Network
	if n == nil {
		n = &store.NetStatus{}
	}
	fmt.Fprintf(a.Stdout, "Sandbox %s: network %s.\n", sb.ID, policyText(n.Mode, n.Allow, n.Registries))
	if sb.Machine != store.MachineRunning {
		fmt.Fprintln(a.Stdout, "The sandbox is not running; it takes the policy at its next start.")
	}
	return ExitOK
}

// policyText describes a policy in one line.
func policyText(mode string, allow []string, registries bool) string {
	switch mode {
	case gateway.Open:
		return "open (the model and any public host)"
	case gateway.Gated:
		var parts []string
		if len(allow) > 0 {
			parts = append(parts, strings.Join(allow, ", "))
		}
		if registries {
			parts = append(parts, "package registries (downloads only)")
		}
		if len(parts) == 0 {
			return "gated (the model only: no hosts listed)"
		}
		return "gated (the model, " + strings.Join(parts, ", ") + ")"
	default:
		return "sealed (the model and nothing else)"
	}
}

// ruleLimits says what a rule narrows its host to, or "" when it has the
// defaults.
func ruleLimits(r sandboxfile.Rule) string {
	var parts []string
	if len(r.Ports) > 0 && !(len(r.Ports) == 2 && r.Ports[0] == 80 && r.Ports[1] == 443) {
		ports := make([]string, len(r.Ports))
		for i, p := range r.Ports {
			ports[i] = strconv.Itoa(p)
		}
		parts = append(parts, "port "+strings.Join(ports, ", "))
	}
	if len(r.Methods) > 0 {
		parts = append(parts, strings.Join(r.Methods, ", "))
	}
	narrowed := false
	for _, p := range r.Paths {
		narrowed = narrowed || p != "/"
	}
	if narrowed {
		parts = append(parts, "under "+strings.Join(r.Paths, ", "))
	}
	if r.WebSocket {
		parts = append(parts, "WebSocket allowed")
	}
	return strings.Join(parts, "; ")
}

func (a *App) printNetwork(id string, n api.Network) {
	fmt.Fprintf(a.Stdout, "Sandbox %s: network %s\n", id, policyText(n.Mode, n.Allow, n.Registries))
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(tw, "  %s\t%s\n", k, v) }
	row("mode", n.Mode)
	if len(n.Allow) > 0 {
		row("allow", strings.Join(n.Allow, ", "))
	} else {
		row("allow", "(none)")
	}
	for _, r := range n.Rules {
		if limits := ruleLimits(r); limits != "" {
			row("  "+r.Host, "only "+limits)
		}
	}
	if n.Registries {
		row("registries", "on (downloads only, in gated mode)")
	} else {
		row("registries", "off")
	}
	row("requests", fmt.Sprintf("%d reached, %d denied, %d model calls", n.Reached, n.Blocked, n.ModelCalls))
	tw.Flush()
	if len(n.Hosts) == 0 {
		return
	}
	fmt.Fprintln(a.Stdout, "Hosts asked for, busiest first (the names are the guest's):")
	tw = tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	for _, h := range n.Hosts {
		fmt.Fprintf(tw, "  %s\t%d reached\t%d denied\n", strconv.Quote(h.Host), h.Reached, h.Blocked)
	}
	tw.Flush()
	fmt.Fprintf(a.Stdout, "See each request with: groundstop sandbox requests %s\n", id)
}

// ---- sandbox requests ----

func (a *App) cmdSandboxRequests(args []string) int {
	const synopsis = "sandbox requests <sandbox> [--denied|--allowed] [--host name] [--model] [--before seq] [--limit n] [--json]"
	c := a.newCommand("sandbox requests")
	c.about = "Pages through a sandbox's network record, newest first. Methods, addresses and hosts are the guest's words."
	denied := c.fs.Bool("denied", false, "only requests that were denied")
	allowed := c.fs.Bool("allowed", false, "only requests that were allowed")
	host := c.fs.String("host", "", "only requests to this host")
	model := c.fs.Bool("model", false, "include model calls")
	before := c.fs.Uint64("before", 0, "only requests older than this sequence number (the next page)")
	limit := c.fs.Int("limit", 50, "how many to show, 1 to 200")
	if code := a.parse(c, synopsis, args, 1, 1); code >= 0 {
		return code
	}
	q := client.RequestsQuery{Host: *host, Model: *model, Before: *before, Limit: *limit}
	switch {
	case *denied && *allowed:
		return a.usageError(c, synopsis, "--denied and --allowed exclude each other")
	case *denied:
		q.Outcome = "deny"
	case *allowed:
		q.Outcome = "allow"
	}
	if *limit < 1 || *limit > 200 {
		return a.usageError(c, synopsis, "--limit must be from 1 to 200")
	}
	cl, err := a.connect()
	if err != nil {
		return a.fail(c, err)
	}
	id, code := a.sandbox(c, cl, synopsis, c.args[0])
	if code >= 0 {
		return code
	}
	page, err := cl.Requests(background(), id, q)
	if err != nil {
		return a.fail(c, err)
	}
	if *c.json {
		a.printJSON(page)
		return ExitOK
	}
	if len(page.Requests) == 0 {
		fmt.Fprintln(a.Stdout, "No requests.")
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	for _, r := range page.Requests {
		clock := r.T
		if len(clock) >= 23 {
			clock = clock[11:23]
		}
		what := r.Decision
		if r.Model {
			what += " (model)"
		}
		line := fmt.Sprintf("  %d\t%s\t%s\t%s\t%s", r.Seq, clock, what, strconv.Quote(r.Method), strconv.Quote(r.URL))
		if r.Reason != "" {
			line += "\t" + plainText(r.Reason, 0)
		}
		fmt.Fprintln(tw, line)
	}
	tw.Flush()
	if page.NextBefore != nil {
		fmt.Fprintf(a.Stdout, "Older requests: groundstop sandbox requests %s --before %d\n", id, *page.NextBefore)
	}
	if !page.Complete {
		fmt.Fprintln(a.Stdout, "The record no longer reaches back to the sandbox's start: the oldest requests were rotated out of its event log. The counts in groundstop sandbox net still cover them.")
	}
	return ExitOK
}
