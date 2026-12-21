package cli

// Help topics: "groundstop help tour" and "groundstop help extend". They
// are what a new user reads once; "groundstop setup" shows the tour while
// the first model downloads. The web app's welcome page says the same.

var topics = map[string]string{"tour": tourText, "extend": extendText}

const tourText = `What Groundstop is for

  A coding agent is most useful when it may run commands, install packages and edit files
  without asking each time. On your own computer that also lets it read your keys, reach
  your network and change any file you can. Groundstop gives the agent a computer of its
  own instead, and decides what crosses the line between that computer and yours.

The parts

  the command   groundstop, this program. Everything is a command; the web app is optional.
  the daemon    One per user, started at login. It keeps the list of sandboxes, and answers
                the command and the web app over a socket only you can open. It listens on
                no network port.
  a sandbox     A virtual machine with a copy of one folder and an agent (pi) in it. Each
                has a supervisor of its own on your computer, the only process that reads
                what the machine sends. Sandboxes keep running when the daemon stops.
  the gateway   Every request a sandbox makes leaves through it and is recorded. Sealed,
                the default: the model and nothing else. Gated: the hosts you list. Open:
                any public host, and never this computer or your network.
  the model     A model server on this computer. Groundstop downloads and starts one from
                a recipe, or talks to one you run yourself (a provider).
  the web app   A page on 127.0.0.1 that shows what the commands show.

What crosses the line

  in    a copy of the folder you name, your messages, and the model's answers
  out   a change set: the files the agent changed. You read it (groundstop sandbox diff)
        and apply it yourself (groundstop sandbox apply). .git is never written, and files
        that run code on your computer, such as git hooks and editor settings, are held
        until you release them.

Not a sandbox: agents on this computer

  groundstop run --host runs the agent on this computer itself, with your rights, in the
  folder itself. Nothing contains it and nothing records what it does. It is off until
  groundstop settings host-agents on, and every start asks again (SPEC 14.1).

Where it lives

  ~/.local/state/groundstop    sandboxes, their event logs, config.toml, your recipes
  ~/.local/share/groundstop    the engine, the agent, the base disk, model files

Read on: docs/ARCHITECTURE.md (how the code fits together), docs/THREAT-MODEL.md (what it
defends against, and what it does not), docs/SPEC.md (the contract).
`

const extendText = `Making Groundstop yours

What a sandbox gets: the sandbox file
  A groundstop.toml in a project says which folder is copied in, what the network may
  reach, how large the machine is, and the task:

      [resources]
      memory = "4G"

      [network]
      mode = "gated"
      registries = true          # npm, PyPI, crates.io and the like

      [agent]
      task = "Make the test suite pass without changing the tests."

  It is a request, not a grant: anything wider than the sealed default is shown to you
  and needs your yes. Every field: docs/SPEC.md, section 4.

Your own model
  groundstop model add <owner/repo>      a recipe from a GGUF repository on Hugging Face,
                                         sized to this computer's memory
  groundstop model edit <id>             how one is served: context, lanes, runtime
  groundstop model check <id>            whether it calls tools, thinks and reads images
  groundstop provider add <name> --url http://127.0.0.1:11434 --model <its name>
                                         a server you run: Ollama, LM Studio, llama-server
  Recipes are files in the state directory's recipes folder; providers are tables in its
  config.toml. Both are plain text you can write by hand: docs/MODELS.md.

What the agent knows: instructions and skills
  AGENTS.md (or CLAUDE.md) in the project is read by the agent, as on your own computer.
  Skills are folders with a SKILL.md in the project's .agents/skills; the agent reads one
  when a task matches it. Groundstop adds a few of its own: checking pages in the
  sandbox's browser, working in small steps, long runs. An agent on this computer
  (run --host) gets them written for the Mac, with macos-tools, and saves checkpoints
  beside your folder instead of committing to your repository.

What a sandbox does not load, on purpose
  pi's extensions, prompt templates and skills from outside the project. The agent runs
  with Groundstop's own extension and nothing else, so that what it can reach is decided
  by the sandbox file and not by something a project brought along.

What every sandbox starts from: the base disk
  groundstop image build --package <name>   adds an Alpine package to it

From your own tools
  Every command takes --json. The API is HTTP and JSON over the daemon's socket:
  docs/API.md.
`
