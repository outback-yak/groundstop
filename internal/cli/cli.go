// Package cli is the groundstop command line (SPEC section 12).
//
// Every command accepts --json. The JSON form is part of the contract and
// prints the API's own shapes; the human form is not and may change.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/client"
	"github.com/outback-yak/groundstop/internal/driver/fake"
	"github.com/outback-yak/groundstop/internal/recipe"
	"github.com/outback-yak/groundstop/internal/service"
	"github.com/outback-yak/groundstop/internal/setup"
	"github.com/outback-yak/groundstop/internal/statedir"
	"github.com/outback-yak/groundstop/internal/supervisor"
	"github.com/outback-yak/groundstop/internal/webapp"
)

// Exit codes (SPEC section 12).
const (
	ExitOK       = 0
	ExitFailure  = 1
	ExitUsage    = 2
	ExitNoDaemon = 3
	// ExitWaiting means the command needs a decision from the user: an
	// unaccepted sandbox file, or a removal that was not confirmed.
	ExitWaiting = 4
)

// App is one run of the command line.
type App struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Interactive says whether a person is there to answer a question.
	Interactive bool
	// Services installs and removes the login service. Nil means the
	// service manager of this platform.
	Services service.Backend
	// OpenURL hands an address to the user's browser. Nil means the
	// system's opener.
	OpenURL func(url string) error
	// Setup installs the driver's missing parts for start. Nil means
	// setup.Run, which builds and downloads them.
	Setup func(ctx context.Context, opt setup.Options) error
}

// runSetup installs the driver's missing parts.
func (a *App) runSetup(ctx context.Context, opt setup.Options) error {
	if a.Setup != nil {
		return a.Setup(ctx, opt)
	}
	return setup.Run(ctx, opt)
}

const usage = `groundstop runs coding agents in sandboxes on your own computer.

Usage: groundstop <command> [arguments] [--json]

A new computer:
  setup [--check] [--yes]          set everything up, step by step: the daemon, a model, a first sandbox
  help tour                        what the parts are and what crosses the line, in two minutes
  help extend                      your own models, sandbox files, instructions and skills

The daemon:
  start [--driver <name>]          start the daemon, now and at every login
  stop                             stop the daemon and the web app; sandboxes keep running
  status                           what is running: the daemon, the web app, sandboxes

The web app (optional: everything it does is also a command):
  web start [sandbox] [--print]    start the web app and open it in your browser, signed in
  web stop                         stop the web app, which signs every browser out

Sandboxes:
  run [path] [--task "..."]        start a sandbox from a sandbox file or a folder (--scratch: a new one)
  run [path] --host                run the agent on this computer itself, NOT in a sandbox (asks every time)
  ls                               list sandboxes
  sandbox chat <sandbox>           talk to the agent in this terminal
  sandbox send <sandbox> "..."     send the agent one message and print its answer
  sandbox show <sandbox>           one sandbox in detail
  sandbox rename <sandbox> "..."   give a sandbox a name of your own
  sandbox events <sandbox>         print a sandbox's event log (--follow to keep printing)
  sandbox stop <sandbox>           stop a sandbox
  sandbox start <sandbox>          start a stopped sandbox again
  sandbox rm <sandbox>             remove a stopped sandbox
  sandbox abort <sandbox>          end the agent's turn where it is
  sandbox thinking <sandbox> <level>     off, low, medium, high or xhigh
  sandbox approvals <sandbox> ask|auto   have the agent's questions wait for you, or not
  sandbox approve|deny <sandbox> [id]    answer a question that waits
  sandbox compact <sandbox>        compact the agent's context (--auto on|off)
  sandbox net <sandbox> [mode]     show or change what the sandbox may reach
  sandbox requests <sandbox>       what the sandbox asked for outside itself
  sandbox diff <sandbox>           what the agent changed and has not applied
  sandbox apply <sandbox>          write those changes to the project folder
  sandbox discard <sandbox>        drop them

Model providers:
  provider ls                      list the model providers and whether each is running
  provider add <name> --url <url>  add a local or remote model provider
  provider rm <name>               remove a model provider
  provider start <name>            start a local provider's model server (--switch to replace another)
  provider stop [name]             stop it
  provider log [name]              print its output (--follow to keep printing)
  provider download <name>         download a local provider's model files

Models (recipes: files with checksums, a runtime, how to serve; each is a provider):
  model ls                         the models, downloaded or not, running or not
  model add <owner/repo>           make a recipe from a GGUF repository of Hugging Face
  model pull <id>                  download its files and runtime, verified (--from <dir> links yours)
  model check <id>                 try it as an agent would: tools, thinking, images, speed, memory
  model start|stop|log <id>        as provider start|stop|log
  model show|edit|rm <id>          its recipe; edit copies a built-in one to yours first
  runtime ls|install|update|use    llama.cpp and Splash versions, checked by checksum

Images (what every sandbox starts from; made in a machine of their own):
  image ls                         the base disk and the agent that are installed
  image build                      build the base disk
  image agent                      install pi, the agent

Other:
  settings [name value]            show or change a setting: host-agents on|off, naming model|task|folder
  doctor                           check the installation, and find what earlier runs left behind
  version                          print versions
  help [command]                   this text, the arguments of one command, or a topic: tour, extend
  daemon [--driver <name>]         run the daemon in this terminal, for development

"run" and "ls" are short for "sandbox run" and "sandbox ls". A <sandbox> is an
identifier from "groundstop ls", the start of one, or a sandbox's name.

Every command accepts --json. The state directory is ~/.local/state/groundstop
unless ` + statedir.EnvVar + ` or XDG_STATE_HOME says otherwise.

Exit codes: 0 success, 1 failure, 2 usage error, 3 the daemon is not running,
4 waiting on the user.
`

const imageUsage = `Usage: groundstop image <command> [arguments] [--json]

Every sandbox starts from a base disk, which it gets a copy of, and is shown
the agent read-only. Both are made here, each in a virtual machine of its own
that can reach the package hosts it needs and nothing else. They are kept in
the data directory, ~/.local/share/groundstop unless GROUNDSTOP_DATA_DIR or
XDG_DATA_HOME says otherwise.

  ls                          the base disk and the agent that are installed
  build [--size <GB>]         build the base disk (see: groundstop image build --help)
  agent [--version <v>]       install pi, the agent

The driver's other parts (its engine and the guest's kernel) are installed by
"groundstop start", which also runs the two steps above when their parts are missing.
`

const webUsage = `Usage: groundstop web <command> [--json]

The web app is a page in your browser that shows what the commands show. It is
optional, and it runs only between "web start" and "web stop".

  start [sandbox] [--print]   start the web app and open it in your browser, signed in
  stop                        stop the web app, which signs every browser out
`

const sandboxUsage = `Usage: groundstop sandbox <command> [arguments] [--json]

  run [path] [--task "..."]   start a sandbox from a sandbox file or a folder; --scratch
                              instead of a path starts it in a new, empty folder
  ls                          list sandboxes
  chat <sandbox>              talk to the agent in this terminal
  send <sandbox> "message"    send the agent one message and print its answer
  show <sandbox>              one sandbox in detail
  rename <sandbox> "name"     give a sandbox a name of your own
  events <sandbox> [--follow] print a sandbox's event log
  stop <sandbox>              stop a sandbox
  start <sandbox>             start a stopped sandbox again
  rm <sandbox> [--yes]        remove a stopped sandbox

A <sandbox> is an identifier from "groundstop ls", the start of one, or a
sandbox's name. "groundstop run" and "groundstop ls" are short for the first two.
`

const providerUsage = `Usage: groundstop provider <command> [arguments] [--json]

A provider is a model endpoint: a model server on this computer, which
Groundstop can start and stop for you, or a remote service.

  ls                          list the providers and whether each is running
  add <name> --url <url>      add a provider (see: groundstop provider add --help)
  rm <name>                   remove a provider
  start <name> [--switch]     start a local provider's model server; --switch stops the
                              one that runs at the same address first
  stop [name]                 stop it; without a name, the one that runs
  log [name] [--follow]       print its output; without a name, the one that runs
  download <name>             download a local provider's model files (--cancel stops it)
`

// subcommand is one command of a group such as "groundstop web".
type subcommand struct {
	name string
	run  func(args []string) int
}

// topLevel are the words that can follow "groundstop", for suggesting one
// when a word is not a command.
var topLevel = []string{"setup", "start", "stop", "status", "web", "sandbox", "provider", "model", "runtime", "image", "run", "ls", "doctor", "daemon", "version", "help"}

// moved are commands that had another name in an earlier draft. They say
// where they went instead of "unknown command".
var moved = map[string]string{
	"up": "start", "down": "stop", "open": "web start",
	"show": "sandbox show", "events": "sandbox events", "rm": "sandbox rm",
	"chat": "sandbox chat", "send": "sandbox send",
}

// notBuilt are commands of SPEC section 12 that this version does not have
// yet. They say so, as distinct from a word that is no command at all.
var notBuilt = map[string]bool{}

// imageNotBuilt are the image commands of SPEC 12 that are still to come:
// the store of OCI images by digest.
var imageNotBuilt = map[string]bool{"pull": true, "rm": true}

// sandboxNotBuilt are the same for "groundstop sandbox".
var sandboxNotBuilt = map[string]bool{}

// Run executes one command and returns the process's exit code.
func (a *App) Run(args []string) int {
	recipe.Install()
	// --json may come before the command as well as after it.
	jsonFirst := false
	for len(args) > 0 && args[0] == "--json" {
		jsonFirst, args = true, args[1:]
	}
	if len(args) == 0 {
		// Without a command there is nothing to do. SPEC 12.1 gives the
		// bare command a meaning in a terminal (carry on with this folder's
		// sandbox); that needs "sandbox chat", which is not built yet.
		if jsonFirst {
			a.printJSON(api.ErrorBody{Error: &api.Error{Code: "usage", Message: "no command given; see: groundstop help"}})
		} else {
			fmt.Fprint(a.Stderr, usage)
		}
		return ExitUsage
	}
	cmd, rest := args[0], args[1:]
	if jsonFirst {
		rest = append([]string{"--json"}, rest...)
	}
	switch cmd {
	case "start":
		return a.cmdStart(rest)
	case "stop":
		return a.cmdStop(rest)
	case "status":
		return a.cmdStatus(rest)
	case webapp.Command:
		return a.group("web", webUsage, rest, nil, []subcommand{
			{"start", a.cmdWebStart}, {"stop", a.cmdWebStop}, {webapp.ServeCommand, a.cmdWebServe},
		})
	case "sandbox":
		return a.group("sandbox", sandboxUsage, rest, sandboxNotBuilt, []subcommand{
			{"run", a.cmdSandboxRun}, {"ls", a.cmdSandboxLs}, {"show", a.cmdSandboxShow}, {"rename", a.cmdSandboxRename}, {"events", a.cmdSandboxEvents},
			{"stop", a.cmdSandboxStop}, {"start", a.cmdSandboxStart}, {"rm", a.cmdSandboxRm},
			{"send", a.cmdSandboxSend}, {"chat", a.cmdSandboxChat},
			// channel.go
			{"abort", a.cmdSandboxAbort}, {"thinking", a.cmdSandboxThinking}, {"approvals", a.cmdSandboxApprovals},
			{"approve", a.cmdSandboxApprove}, {"deny", a.cmdSandboxDeny}, {"compact", a.cmdSandboxCompact},
			// network.go
			{"net", a.cmdSandboxNet}, {"requests", a.cmdSandboxRequests},
			// workspace.go
			{"collect", a.cmdSandboxCollect}, {"diff", a.cmdSandboxDiff}, {"apply", a.cmdSandboxApply}, {"discard", a.cmdSandboxDiscard},
		})
	case "provider":
		return a.group("provider", providerUsage, rest, nil, []subcommand{
			{"ls", a.cmdProviderLs}, {"add", a.cmdProviderAdd}, {"rm", a.cmdProviderRm},
			{"start", a.cmdProviderStart}, {"stop", a.cmdProviderStop}, {"log", a.cmdProviderLog}, {"download", a.cmdProviderDownload},
		})
	case "model":
		return a.group("model", modelUsage, rest, nil, []subcommand{
			{"ls", a.cmdModelLs}, {"show", a.cmdModelShow}, {"add", a.cmdModelAdd}, {"pull", a.cmdModelPull},
			{"check", a.cmdModelCheck}, {"start", a.cmdProviderStart}, {"stop", a.cmdProviderStop},
			{"log", a.cmdProviderLog}, {"edit", a.cmdModelEdit}, {"rm", a.cmdModelRm},
		})
	case "runtime":
		return a.group("runtime", runtimeUsage, rest, nil, []subcommand{
			{"ls", a.cmdRuntimeLs}, {"install", a.cmdRuntimeInstall}, {"update", a.cmdRuntimeUpdate},
			{"use", a.cmdRuntimeUse}, {"rm", a.cmdRuntimeRm}, {"trust", a.cmdRuntimeTrust},
		})
	case "image":
		return a.group("image", imageUsage, rest, imageNotBuilt, []subcommand{
			{"ls", a.cmdImageLs}, {"build", a.cmdImageBuild}, {"agent", a.cmdImageAgent},
		})
	case "setup":
		return a.cmdSetup(rest)
	case "doctor":
		return a.cmdDoctor(rest)
	case "settings":
		return a.cmdSettings(rest)
	case "run":
		return a.cmdSandboxRun(rest)
	case "ls":
		return a.cmdSandboxLs(rest)
	case "daemon":
		return a.cmdDaemon(rest)
	case "version", "--version":
		return a.cmdVersion(rest)
	case "help", "-h", "--help":
		// "help web" and "help sandbox stop" are those commands' own help.
		var words []string
		for _, arg := range rest {
			if !strings.HasPrefix(arg, "-") {
				words = append(words, arg)
			}
		}
		if len(words) == 1 && topics[words[0]] != "" {
			fmt.Fprint(a.Stdout, topics[words[0]])
			return ExitOK
		}
		if len(words) > 0 {
			return a.Run(append(words, "--help"))
		}
		fmt.Fprint(a.Stdout, usage)
		return ExitOK

	// Hidden commands. The daemon re-executes the binary as a supervisor,
	// and the fake driver re-executes it as a stand-in guest.
	case supervisor.Command:
		return supervisor.Main(rest)
	case fake.GuestCommand:
		return fake.GuestMain(rest)
	}

	asJSON := hasJSON(rest)
	switch {
	case notBuilt[cmd]:
		return a.sayNotBuilt("groundstop "+cmd, asJSON)
	case sandboxNotBuilt[cmd]:
		// The sandbox commands of SPEC 12 that are still to come.
		return a.sayNotBuilt("groundstop sandbox "+cmd, asJSON)
	case moved[cmd] != "":
		return a.sayUsage(fmt.Sprintf("%q is now %q", "groundstop "+cmd, "groundstop "+moved[cmd]), "", asJSON)
	}
	return a.sayUsage(unknown(cmd, topLevel), `Run "groundstop help" for the list of commands.`, asJSON)
}

// group runs one command of a group: "groundstop web stop" is the command
// "stop" of the group "web". The command comes first, before any flag.
func (a *App) group(name, text string, args []string, later map[string]bool, subs []subcommand) int {
	asJSON := false
	for len(args) > 0 && args[0] == "--json" {
		asJSON, args = true, args[1:]
	}
	if len(args) == 0 {
		if asJSON {
			return a.sayUsage(fmt.Sprintf("%q needs a command", "groundstop "+name), "", true)
		}
		fmt.Fprint(a.Stderr, text)
		return ExitUsage
	}
	sub, rest := args[0], args[1:]
	if sub == "help" || sub == "-h" || sub == "--help" {
		fmt.Fprint(a.Stdout, text)
		return ExitOK
	}
	if asJSON {
		rest = append([]string{"--json"}, rest...)
	}
	var names []string
	for _, s := range subs {
		if s.name == sub {
			return s.run(rest)
		}
		names = append(names, s.name)
	}
	asJSON = hasJSON(rest)
	if later[sub] {
		return a.sayNotBuilt("groundstop "+name+" "+sub, asJSON)
	}
	return a.sayUsage("groundstop "+name+": "+unknown(sub, names), fmt.Sprintf("Run %q for its commands.", "groundstop help "+name), asJSON)
}

func hasJSON(args []string) bool {
	for _, arg := range args {
		if arg == "--json" {
			return true
		}
	}
	return false
}

// sayNotBuilt answers for a command the specification has and this version
// does not: exit code 1, as distinct from a usage error.
func (a *App) sayNotBuilt(command string, asJSON bool) int {
	msg := fmt.Sprintf("%q is not built yet in this version of Groundstop", command)
	if asJSON {
		a.printJSON(api.ErrorBody{Error: &api.Error{Code: api.CodeNotImplemented, Message: msg}})
	} else {
		fmt.Fprintf(a.Stderr, "groundstop: %s\n", msg)
	}
	return ExitFailure
}

// sayUsage answers a command line that cannot be understood, in a line or
// two rather than the whole manual.
func (a *App) sayUsage(msg, hint string, asJSON bool) int {
	if asJSON {
		if hint != "" {
			msg += ". " + hint
		}
		a.printJSON(api.ErrorBody{Error: &api.Error{Code: "usage", Message: msg}})
		return ExitUsage
	}
	if !strings.HasPrefix(msg, "groundstop ") {
		msg = "groundstop: " + msg
	}
	fmt.Fprintln(a.Stderr, msg)
	if hint != "" {
		fmt.Fprintln(a.Stderr, hint)
	}
	return ExitUsage
}

// unknown names a word that is no command, with the nearest real one.
func unknown(word string, candidates []string) string {
	msg := fmt.Sprintf("unknown command %q", word)
	best, bestDistance := "", 3
	for _, c := range candidates {
		if d := distance(word, c); d < bestDistance {
			best, bestDistance = c, d
		}
	}
	if best != "" {
		msg += fmt.Sprintf("; did you mean %q?", best)
	}
	return msg
}

// distance is the number of single-letter edits between two words.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		prev := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := prev
			if a[i-1] != b[j-1] {
				cost++
			}
			prev = row[j]
			row[j] = min(cost, row[j]+1, row[j-1]+1)
		}
	}
	return row[len(b)]
}

// command is the parsed form of one invocation.
type command struct {
	name string
	// about is a sentence or two for the command's own help.
	about string
	fs    *flag.FlagSet
	json  *bool
	args  []string // positional arguments
}

// newCommand prepares the flags every command has.
func (a *App) newCommand(name string) *command {
	c := &command{name: name, fs: flag.NewFlagSet(name, flag.ContinueOnError)}
	c.fs.SetOutput(io.Discard)
	c.json = c.fs.Bool("json", false, "print JSON instead of text")
	c.fs.Usage = func() {}
	return c
}

// parse reads flags and positional arguments in any order, as in
// "groundstop events <id> --follow". It reports usage errors itself and
// returns the exit code to use, or -1 to go on.
func (a *App) parse(c *command, synopsis string, args []string, minArgs, maxArgs int) int {
	// Everything after "--" is positional.
	var tail []string
	for i, arg := range args {
		if arg == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	for {
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintf(a.Stdout, "Usage: groundstop %s\n", synopsis)
				if c.about != "" {
					fmt.Fprintf(a.Stdout, "\n%s\n", c.about)
				}
				fmt.Fprintln(a.Stdout)
				// Flags are shown the way the usage writes them.
				c.fs.VisitAll(func(f *flag.Flag) {
					name := "--" + f.Name
					if kind, _ := flag.UnquoteUsage(f); kind != "" {
						name += " <" + kind + ">"
					}
					fmt.Fprintf(a.Stdout, "  %-20s %s\n", name, f.Usage)
				})
				return ExitOK
			}
			return a.usageError(c, synopsis, err.Error())
		}
		args = c.fs.Args()
		if len(args) == 0 {
			break
		}
		c.args = append(c.args, args[0])
		args = args[1:]
	}
	c.args = append(c.args, tail...)
	if len(c.args) < minArgs {
		return a.usageError(c, synopsis, "missing argument")
	}
	if len(c.args) > maxArgs {
		return a.usageError(c, synopsis, "too many arguments")
	}
	return -1
}

func (a *App) usageError(c *command, synopsis, msg string) int {
	if *c.json {
		a.printJSON(api.ErrorBody{Error: &api.Error{Code: "usage", Message: msg + "; usage: groundstop " + synopsis}})
	} else {
		fmt.Fprintf(a.Stderr, "groundstop %s: %s\nUsage: groundstop %s\n", c.name, msg, synopsis)
	}
	return ExitUsage
}

// refShape is what a reference to a sandbox may look like: an identifier,
// the start of one, or a name made of plain characters. Nothing else is
// looked up.
var refShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// sandbox turns what the user typed into a sandbox identifier: a whole
// identifier is taken as it is, and the start of one or a name is looked up
// among the sandboxes the daemon lists. It returns the exit code to use, or
// -1 to go on.
func (a *App) sandbox(c *command, cl *client.Client, synopsis, ref string) (string, int) {
	if !refShape.MatchString(ref) {
		return "", a.usageError(c, synopsis, fmt.Sprintf(
			"%q is not a sandbox: give an identifier from groundstop ls, the start of one, or a sandbox's name", ref))
	}
	if statedir.ValidID(ref) {
		return ref, -1
	}
	list, err := cl.List(background())
	if err != nil {
		return "", a.fail(c, err)
	}
	var found []string
	for _, sb := range list {
		if strings.HasPrefix(sb.ID, ref) || sb.Name == ref {
			found = append(found, sb.ID)
		}
	}
	switch len(found) {
	case 1:
		return found[0], -1
	case 0:
		return "", a.fail(c, &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf(
			"no sandbox has an identifier that starts with %q, or the name %q; see: groundstop ls", ref, ref)})
	default:
		return "", a.fail(c, &api.Error{Code: "ambiguous", Message: fmt.Sprintf(
			"%q matches %d sandboxes (%s); give more of the identifier", ref, len(found), strings.Join(found, ", "))})
	}
}

// connect returns a client for the daemon of the state directory in use.
func (a *App) connect() (*client.Client, error) {
	layout, err := statedir.Resolve()
	if err != nil {
		return nil, err
	}
	return client.New(layout.Socket()), nil
}

// fail prints an error and returns the exit code that fits it.
func (a *App) fail(c *command, err error) int {
	code := ExitFailure
	body := &api.Error{Code: "failed", Message: err.Error()}
	var apiErr *api.Error
	switch {
	case errors.Is(err, client.ErrNotRunning):
		code = ExitNoDaemon
		body = &api.Error{Code: "daemon_not_running", Message: a.notRunning()}
	case errors.As(err, &apiErr):
		body = apiErr
		if apiErr.Code == api.CodeAcceptanceRequired {
			code = ExitWaiting
		}
	}
	if *c.json {
		a.printJSON(api.ErrorBody{Error: body})
	} else {
		fmt.Fprintf(a.Stderr, "groundstop %s: %s\n", c.name, body.Message)
	}
	return code
}

// notRunning says that the daemon does not answer, and what to do about it:
// whether a service is installed for this state directory decides the
// advice (SPEC 3.2). No command starts a daemon by itself.
func (a *App) notRunning() string {
	const plain = "the Groundstop daemon is not running"
	layout, err := statedir.Resolve()
	if err != nil {
		return plain + "; start it with: groundstop start"
	}
	backend, err := a.services()
	if err != nil {
		return plain + "; start it with: groundstop daemon"
	}
	st, err := backend.Status(instance(layout))
	switch {
	case err != nil || !st.Installed && !st.Loaded:
		return plain + ", and no service is installed for this state directory; start it with: groundstop start"
	case !st.Loaded:
		return plain + ": its service is installed but not loaded; start it with: groundstop start"
	default:
		return "the Groundstop daemon does not answer although its service is loaded; see " + layout.DaemonLog() + ", or restart it with: groundstop start"
	}
}

// services returns the service manager in use.
func (a *App) services() (service.Backend, error) {
	if a.Services != nil {
		return a.Services, nil
	}
	return service.System()
}

// instance names the service of a state directory: empty for the default
// one, a hash of the path for any other (SPEC 3.2).
func instance(layout statedir.Layout) string {
	if def, err := statedir.Default(); err == nil && def.Root == layout.Root {
		return ""
	}
	return service.InstanceFor(layout.Root)
}

func (a *App) printJSON(v any) {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// warn prints host-made warnings, such as the absence of isolation, where a
// person will see them and a script reading standard output will not trip
// over them.
func (a *App) warn(warnings []string) {
	seen := map[string]bool{}
	for _, w := range warnings {
		if !seen[w] {
			seen[w] = true
			fmt.Fprintf(a.Stderr, "WARNING: %s\n", w)
		}
	}
}

// confirm asks a yes-or-no question. Anything but a clear yes is a no.
func (a *App) confirm(question string) bool {
	fmt.Fprintf(a.Stderr, "%s [y/N] ", question)
	var line strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := a.Stdin.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				break
			}
			if line.Len() < 16 {
				line.WriteByte(buf[0])
			}
		}
		if err != nil {
			break
		}
	}
	answer := strings.ToLower(strings.TrimSpace(line.String()))
	return answer == "y" || answer == "yes"
}

var background = context.Background
