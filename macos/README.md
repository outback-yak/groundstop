# Groundstop for Mac

A native Mac app for Groundstop: a third window onto the daemon, beside the `groundstop` command
and the web app. It talks to the same daemon over the same socket and the same API
([docs/API.md](../docs/API.md)), so everything it shows is what the other two show, and anything
done in one appears in the others.

It is written in SwiftUI for macOS 26, builds with Swift Package Manager and the Command Line
Tools (no Xcode), and adds three things the web app does not have: what takes what **memory**,
what takes what **disk**, and **dictation** on the Mac itself.

```
make app                    # from the repository root: builds macos/build/Groundstop.app
open macos/build/Groundstop.app
```

## What it does

| Screen | What is there |
|---|---|
| **Overview** | What waits for you (with Approve and Deny); tokens written, by model; what runs right now; this Mac's memory and disk as gauges; network requests, allowed and blocked, in one card; model calls; every sandbox with the latest activity beside it; the doctor's checks. |
| **New sandbox** | The task, a folder or a new one, images, the seal it starts with, thinking, approvals, a deadline: each an icon that opens a short menu, with a line about every choice. Tasks to begin from. A folder whose sandbox file asks for more than a sealed sandbox shows every field and why before anything starts. |
| **A sandbox** | The conversation as it is written, the composer, questions that wait, and its details beside it: the seal and the network log, the changes with a review sheet, the agent's settings and usage, and what the sandbox is. |
| **Models** | Two tabs. **On this Mac**: every model, whether it fits, what it needs and holds, download, start, stop, its files and checksums, its last check, its log; the runtimes; adding a model of your own, from Hugging Face or a server you run; the Hugging Face token. **Discover**: the catalog of models the Groundstop team ran on real Macs ([catalog/README.md](../catalog/README.md)), our pick for this Mac, filters, each model against this Mac's memory with how it was checked, and Get, which adds its recipe and downloads it (Try it, after a warning, for a recipe the team has not run yet); the grid ends with a card for bringing your own, from Hugging Face or a server you run. |
| **Sidebar** | Overview, Models (with the model that runs), Memory and Storage (each with a live reading and a gauge, coloured when memory is under pressure or the disk is short), New sandbox, then the sandboxes by when they were last used (the latest message, tool call or turn): Today, Yesterday, This week (the seven days before today) and Older, which is closed until you open it. Each row says whether it runs or has ended, with a dot and a word; one that runs is always listed under Today. The filter at the top looks in names, folders and states, under closed headings too. Right-click a row to rename, stop or remove it. |
| **Clean up** | Removes several ended sandboxes at once, from the Older heading, Storage, the Sandbox menu or ⌘K: those last used over a week ago, or another period, with what each takes. One with changes you never applied is not chosen until you choose it. |
| **Memory** | The Mac's memory cut into models, sandboxes, Groundstop itself and everything else; what still fits; each model and sandbox with what it holds now. |
| **Storage** | Where Groundstop's files are and what each part takes; deleting a model's files, a stopped sandbox, the speech model, and what earlier runs left behind. |
| **Setup guide** | Seven steps for a new Mac: what Groundstop is, what this Mac can run, the daemon, a model, dictation, where files are kept, ready. Help › Setup Guide opens it again. |
| **Menu bar** | What waits, what runs, what it takes, without the window. |
| **Settings** | What new sandboxes start with, the send key, keeping the Mac awake while agents work, notifications by kind, opening at login; theme, accent colour and text size; dictation; downloads; another daemon. |

The words on screen are the web app's, so the two never say one thing two ways. Text that a
sandbox wrote (a command, a path, a prompt, a host name) is shown in the monospaced face and never
as markup: an agent's message is rendered as Markdown, but nothing in it becomes a link and
nothing is fetched.

## How it is built

```
Sources/Groundstop/
  App/        GroundstopApp (the scenes and menus), AppModel (what the daemon said, by polling, and
              every action), SandboxSession (one conversation's two streams), Timeline (the event
              log as a conversation), Prefs, SelfCheck and Snapshot (checks of a build)
  Daemon/     UnixHTTP (HTTP/1.1 and server-sent events over the Unix socket), DaemonClient (the
              API route by route), APITypes (its shapes, in the wire's own names), CLI, Paths
  System/     ProcessMemory, DiskUsage, Keychain (the Hugging Face token), Notifications
  Dictation/  Dictation: the recorder, the speech model, its files
  UI/         one file per screen, and Components, Format, Markdown, Composer
```

- **The daemon is the only source of truth.** The app keeps nothing between polls but what the
  daemon said. It asks for the sandboxes every 2 seconds (8 when it is in the background), for the
  overview, the models and the setup report when a screen that shows them is open, and reads an
  open sandbox's event log and live stream as server-sent events.
- **The socket.** URLSession has no Unix sockets, so `UnixHTTP` is a small client of its own: one
  request per connection, and event streams read as they arrive.
- **What only the command line may do, the command line does.** The daemon takes a new model's
  recipe and a new provider from a terminal only (it refuses them through the web app). The app
  runs `groundstop model add` and `groundstop provider add` for the user, shows the command, and
  shows what it printed. It adds a server only at an address on this Mac. Starting the daemon is
  `groundstop start`, as in the README.
- **The Hugging Face token** is kept in the Keychain, or read from where Hugging Face's own tools
  keep it (`~/.cache/huggingface/token`) once the user says it may be used. It leaves the app in
  the request that starts a download, which the daemon passes to that download and keeps nowhere.
- **Memory** is read from the system for each process and what it started
  (`proc_pid_rusage`): the larger of what the system charges it and what it has in memory. A
  model's weights are a mapped file, which only the second counts; a sandbox's machine holds its
  guest's memory, which only the first counts. On an M2 Max with a 71 GB model and seven idle
  sandboxes: 67.9 GB for the model, 0.4 to 1.2 GB a sandbox.
- **Memory is written as the Mac states it:** a Mac sold with 96 GB has 96 GB (`Fmt.mem`, in
  units of 1024), not the 103 GB it is in the thousands that disk sizes and downloads use
  (`Fmt.bytes`). The daemon's own sentences count in thousands, so the app writes its own.
- **A conversation opens at its latest messages.** The end of the event log is read first, built
  in one piece and shown once; a log that is mostly network requests is read further back until
  it holds a few messages. "Show earlier activity" reads the stretch before. Nothing grows or
  moves under the reader while a long conversation loads.
- **Which model a sandbox talks to is always in view:** under its name, beside its message box
  and in its Agent tab, from the daemon's `provider` (recorded at each boot). The start screen
  chooses one (`provider` in the create request) or leaves it to the daemon ("Automatic",
  `ModelChoice.swift` mirrors the daemon's rule). A server you run, such as Ollama, has no Start
  button: it is used while it answers, and the app says so when it does not.
- **Tokens by model are an attribution, and say so.** The daemon keeps each sandbox's totals,
  not the model of each call. A sandbox's tokens are counted for the model it started with: the
  provider its sandbox file names, else the provider of the first `model.call` in its log (the
  host's call for a name). A sandbox with neither is "Model not recorded" (`TokenLedger`).
- **Agents on this computer** (SPEC 14.1) are offered only by a daemon that reports
  `host_agents` and only once the user turns them on in Settings › General, after the daemon's
  warning. Then the seal menu of a new sandbox has a last item, "On this computer — not a
  sandbox", for that one sandbox: it sends `driver: "host"` and no network, and asks first by
  default. Every start, the first and each later one, answers `host_confirmation_required`; the
  app shows the warning and the folder, and resends with the token only if the user confirms
  (`AppModel.confirmHost`). The token is kept nowhere. Such a sandbox is marked with a warning
  sign wherever it is listed, its page has a banner that does not scroll away, its seal is
  "Unrestricted" and cannot be changed, and it has nothing to review. `--exercise` checks the
  whole flow when the throwaway daemon has them on; it never turns them on itself.
- **The yak** is Outback Yak's yak in a pilot's cap, with the sun over the ground line for a
  badge, drawn minimal: one flat colour a part, so that it reads at sidebar size.
  `assets/mascot.py` draws it and writes both `assets/mascot.svg` and the copy in
  `Mascot.swift`; change the drawing there, not in either output.
- **The catalog** is read from the `catalog` release on GitHub (`CatalogStore`), or the address
  in Settings › Downloads, or `GROUNDSTOP_CATALOG_URL` (a `file://` address works, for checks).
  The app keeps the last copy in its Application Support folder and carries the copy
  `scripts/build-app.sh` builds. An entry whose recipe does not match its `recipe_sha256` is
  dropped. Get writes the recipe to `Application Support/Groundstop/Recipes/<id>.toml` and runs
  `groundstop model add <file> --yes --pull`; a built-in model the daemon lists is only
  downloaded. When your recipe of a catalog model differs from the catalog's, the model offers
  Update, which asks before it replaces your file (`--replace`).
- **Disk** is measured by walking the state folder, the data folder and the app's own folder,
  counting what files take on disk and a file with several names once.

## Dictation

Hold Right Option in a composer (or press the microphone), say what the agent should do, let go:
the words land at the caret, for you to read before you send them. Off until turned on: the
microphone in every composer says what dictation is and turns it on, and so do Settings and the
setup guide.

- **Model:** Cohere Transcribe 2.0 Nano (Apache 2.0, 450M parameters), the choice of
  [docs/research/dictation.md](../docs/research/dictation.md), through
  [FluidAudio](https://github.com/FluidInference/FluidAudio)'s Core ML build on the Neural Engine,
  so it never competes with the agent's model for the GPU. Fourteen languages; not Nepali or
  Hindi.
- **Private:** the audio is kept in memory while you talk and dropped after. It goes to no
  server, not to the daemon, and never into a sandbox.
- **Measured** on an M2 Max (96 GB) with a 71 GB model loaded and idle, on two clips spoken by
  the `say` voice Samantha, so the accuracy is flattering:

  | | |
  |---|---|
  | Download | 595 MB, 17 files, into `~/Library/Application Support/Groundstop/Speech` |
  | First load after the download | 19.7 s, while macOS prepares the model for the Neural Engine; the app does this once, right after the download |
  | Later loads | 0.19 s |
  | 7.6 s of speech | 0.40 to 0.43 s |
  | 20.1 s of speech | 0.84 s |
  | The app's memory | 4 MB before, 48 to 60 MB with the model loaded; the weights are on the Neural Engine, which macOS does not charge to the app |
  | Clean mode | "um" and a repeated "the the" left out, "read me" written README; one full stop misplaced in the longer clip |

- **Not measured:** a real voice through the microphone, and dictation while an agent is
  decoding or in a long prefill.

## Building

`make app` runs `macos/scripts/build-app.sh`:

```
./scripts/build.sh                     swift build, with two flags this needs (below)
./scripts/build-app.sh                 a release build into build/Groundstop.app
CONFIG=debug ./scripts/build-app.sh    quicker
CLI=none|bin|dist ./scripts/build-app.sh
```

- The app carries the `groundstop` command for a Mac that has none (`CLI=dist`: the release in
  `../dist`, the command and its engine). The setup guide copies it to `~/.local`, as `install.sh`
  does, and starts the daemon from there, because a login service must not point inside an app
  that can move. A Mac that already has the command is left as it is.
- The app is signed ad hoc and not notarized. On another Mac:
  `xattr -dr com.apple.quarantine Groundstop.app`. Its signature changes with every build, so
  macOS asks again for the microphone after one.
- `--disable-keychain`: SwiftPM otherwise asks the Keychain for a GitHub password before it
  downloads FluidAudio's prebuilt part, and a build without a person at the screen waits on that
  prompt for ever.
- Some installs of the Command Line Tools lack the C++ headers where the compiler looks for
  them; `build.sh` notices and points it at the SDK's.

## Handing it to someone

```
./scripts/package.sh        # or: make app-package, from the repository root
```

builds the app and packs it into `macos/dist/`: `Groundstop-<version>.dmg` (the app, a shortcut
to Applications, and "Read Me First"), the same app as a zip, and their checksums.
`scripts/READ-ME-FIRST.txt` is the page of first steps: what the Mac needs, how to open an app
that is not notarized, what the guide does, what lands on the disk and how to remove it.

- The app carries the `groundstop` command and its engine, so the other Mac needs nothing else:
  the guide installs them under `~/.local` and starts the daemon.
- macOS marks an app that came through a browser or AirDrop as downloaded, and refuses to open
  one that is not notarized until the user says "Open Anyway" in System Settings › Privacy &
  Security (or clears the mark with `xattr`). Files copied out of a marked app are marked too,
  and macOS would refuse to run the command from a terminal or a login service: the app clears
  the mark from the copies it installs (`CLI.installFromBundle`).
- A copy of the app that carries a newer release than the daemon runs offers "Update" on the
  Overview (`CommandUpdate.swift`): it installs the app's command and runs `groundstop start`,
  which moves the daemon onto it. A developer's build (`0.1.0-dev+…`) is never offered an update.
  The guide's daemon step also replaces an older installed release before it starts the daemon.
  Rebuild the release tarball (`scripts/dist.sh`) before packing: the app carries the newest
  tarball in `dist/`.
- Checked here: the image mounts, the signature and the checksums verify, `spctl` rejects it as
  expected of an app that is not notarized, a copy marked as downloaded brings up macOS's "Not
  Opened" notice, and a command installed from marked files in the app
  (`Groundstop --install-cli-to <dir>`) carries no mark and runs. Not checked: a first run on
  another Mac, from "Open Anyway" to a first sandbox.

For a release, `scripts/release.sh <tag>` does the same around the release's own tarball, once
the release workflow has published it, and uploads `Groundstop-<tag>.dmg` to the release with its
checksum ("Making a release" in [docs/DEVELOPMENT.md](../docs/DEVELOPMENT.md)). The disk image is Groundstop's product for Macs.

## Checking a build

No test needs a person at the screen:

```
Groundstop --probe                read the daemon as the app does, changing nothing
Groundstop --exercise             take every action; refuses any daemon but one on the fake driver
Groundstop --install-speech       download the speech model
Groundstop --transcribe clip.aiff run it on a recording, three times, with timings and memory
Groundstop --days                 the sidebar's headings and what the clean-up lists, for fixed dates
Groundstop --ledger               which model wrote how many tokens, as the Overview shows it
Groundstop --install-cli-to <dir> install the bundled command under <dir>, as the guide does under ~/.local
```

```
GROUNDSTOP_SNAPSHOT=/tmp/shots \
GROUNDSTOP_SNAPSHOT_STEPS=overview,models,discover,catalog:<id>,sandbox:<id>:files,guide:3,settings:dictation,menubar \
GROUNDSTOP_APPEARANCE=dark  Groundstop
```

writes a picture of the app's own windows at each step (`Snapshot.swift` lists the steps). It asks
the window server for this app's window only, which needs no screen-recording permission.
`new:host` opens the start screen with "On this computer" chosen, where the daemon offers it;
an alert the app raises is captured as a window of its own, but a click cannot answer it.

For anything that changes state, use a throwaway daemon, never the one that runs your sandboxes:

```
mkdir -p /tmp/gs/s /tmp/gs/d && chmod 700 /tmp/gs/s
GROUNDSTOP_STATE_DIR=/tmp/gs/s GROUNDSTOP_DATA_DIR=/tmp/gs/d bin/groundstop daemon --driver fake &
GROUNDSTOP_STATE_DIR=/tmp/gs/s GROUNDSTOP_DATA_DIR=/tmp/gs/d macos/.build/debug/Groundstop --exercise
```

## Traps, all met

- **A stream's socket is closed by the thread that reads it, and by no other.** Closed from the
  consumer's side, its number was handed to the next connection while the old reader still read
  from it, and events went missing at random (`SocketHandle`).
- **The daemon follows an event log unless told not to:** `follow=false` has to be said.
- **`ScrollViewReader.scrollTo` moves the whole window's content** on macOS when its scroll view
  has nothing to scroll. Every scroll here goes through `ScrollPosition`, which moves its own
  scroll view and nothing else.
- **Text that takes whatever height it needs, outside a scroll view,** asks at the window's
  narrowest width for more height than the window has, and the split view then pushes the sidebar
  and the composer out of the window. Such text is in a scroll view, or has a line limit
  (`Banner(compact:)`).

## Not built, and open

- **The last press of an apply or a discard was not exercised.** With a real change set (rc4), the
  review sheet showed the diff and "Apply all" asked for confirmation; no automated click can answer
  that alert. The requests are the ones docs/API.md gives, and the command line's apply was run.
- **The microphone path was not exercised:** it needs a person to allow the microphone and to
  speak. The speech model was run on recordings.
- **Starting the daemon from the guide was not exercised** on this Mac, whose daemon already
  runs; it runs `groundstop start` and shows what it prints.
- **Opening at login and keeping the Mac awake were not exercised:** the first registers a login
  item for this user, the second holds a power assertion while a turn runs. Both are off until
  chosen in Settings.
- **Live words while you speak.** The model transcribes when you let go. Apple's
  `SpeechTranscriber` could show words meanwhile and cost no memory (docs/research/dictation.md,
  "Live transcription").
- **Words from the project.** A second pass by the sandbox's own model could fix identifiers the
  speech model writes as ordinary words.
- **A model check from the app.** `groundstop model check <id>` is offered as a line to copy.
- **Built by the release workflow.** The disk image is added to a release by hand, with
  `scripts/release.sh`, because it needs the macOS 26 SDK.
