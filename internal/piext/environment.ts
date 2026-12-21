// The sandbox adapter: the bridge between the harness and the model. It tells the model where it is
// running and what it can and cannot reach, from the first turn, and tells it again whenever the
// user changes a setting.
//
// Mounted read-only, like gate.ts. The facts come only from the supervisor, outside the VM, as the
// /groundstop-environment command over pi's RPC stdin; the supervisor refuses that command from people.
// It is not a boundary: the seal is enforced on the Mac whatever the model believes. It is there so
// the model stops guessing, retrying blocked requests, or blaming websites.
//
// What the model sees:
//   - a <groundstop> section in the system prompt: what the sandbox is and the rules that never
//     change. It is the same text every run, so pi never has to patch the prompt.
//   - "[Groundstop] …" messages with the current settings: before the first run, after a change
//     (steered into a running turn, or held for the next prompt while idle, so quick toggles that
//     cancel out are never mentioned), and again after each compaction.
//
// An agent the user chose to run on the host (SPEC 14.1, place "host") is told the opposite of a
// sandboxed one: it is on the user's Mac with their rights, in their real folder, and nothing
// limits it. Its rules ask it to stay in that folder and leave the rest of the Mac alone. They are
// requests to a cooperative model; nothing enforces them.
import { execFileSync } from "node:child_process";
import fs from "node:fs";

const COMMAND = "groundstop-environment";
const HOST = process.env.GROUNDSTOP_PLACE === "host";
// Where Groundstop's files are: read-only in the guest, in the sandbox's folder on the host.
const LIB = process.env.GROUNDSTOP_LIB || "/usr/local/lib/groundstop";
// Base images built since 2026-12-04 carry a headless browser (groundstop image build); older ones do not.
// On the host the checker drives the Mac's Chrome.
const BROWSER = HOST || fs.existsSync("/usr/bin/chromium");
const TYPE = "groundstop-environment";
const MACOS = HOST ? macVersion() : "";

function macVersion(): string {
  try {
    return execFileSync("/usr/bin/sw_vers", ["-productVersion"], { encoding: "utf8", timeout: 2000 }).trim();
  } catch {
    return "";
  }
}

type Facts = {
  place?: "guest" | "host";
  network?: "model-only" | "gated" | "open" | "unrestricted";
  hosts?: string[]; // gated: the sites the user listed
  registries?: boolean; // gated: common package registries, downloads only
  approvals?: "ask" | "auto";
  workspace?: { mode?: "copy" | "mount" | "live"; folder?: string | null; path?: string | null };
  model?: { id?: string; vision?: boolean | null; contextWindow?: number | null };
  autoCompaction?: boolean;
  until?: string; // the deadline, RFC 3339, from agent.until
};

/** HH:MM on the user's clock: the guest's TZ is the Mac's, as a POSIX string Node may not read. */
function localClock(iso: string): string | null {
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return null;
  // On the host Node knows the Mac's zone itself.
  if (HOST) return new Date(ms).toTimeString().slice(0, 5);
  const m = (process.env.TZ ?? "").match(/^(?:<[^>]*>|[A-Za-z]{3,})([+-]?)(\d{1,2})(?::(\d{2}))?/);
  const offset = m ? (m[1] === "-" ? 1 : -1) * (Number(m[2]) * 60 + Number(m[3] ?? 0)) : 0;
  return new Date(ms + offset * 60000).toISOString().slice(11, 16);
}

const NETWORK = {
  "model-only": "sealed. Only the model is reachable. Downloads, package installs and every other web request will be blocked.",
  open: "open. Any public internet site is reachable, so downloads and installs work. The user's Mac and private networks stay unreachable.",
};
function network(facts: Facts): string {
  if (facts.network === "unrestricted")
    return "not limited. You are on the user's Mac, so Groundstop neither blocks nor records what you reach. Reach only what the task needs.";
  if (facts.network !== "gated") return NETWORK[facts.network ?? "model-only"] ?? NETWORK["model-only"];
  const reach = [
    ...(facts.registries ? ["common package registries (Alpine apk, PyPI, npm, crates.io, Go, Maven, RubyGems), for downloads only: publishing or uploading is refused"] : []),
    ...(facts.hosts?.length ? [`these sites: ${facts.hosts.join(", ")}`] : []),
  ];
  return `gated. The model${reach.length ? `, plus ${reach.join("; and ")}` : " and nothing else yet: the user has not listed any sites"}. Every other request will be blocked.`;
}
const modeName = (facts: Facts | null) =>
  facts?.network === "unrestricted" ? "unrestricted" : facts?.network === "open" ? "open" : facts?.network === "gated" ? "gated" : "sealed";
const APPROVALS = HOST
  ? {
      ask: "ask first. Commands Groundstop flags (installs, deletes, git history, network tools, commands that act on the Mac) and writes outside your folder wait until the user approves them.",
      auto: "auto. Commands run without waiting for the user's approval. Nothing else stands between them and the Mac, so keep to the rules above.",
    }
  : {
      ask: "ask first. Commands the sandbox flags (installs, deletes, network tools) wait until the user approves them.",
      auto: "auto. Commands run without waiting for the user's approval. The network setting still decides what they can reach.",
    };

/** The standing rules of an agent on the host. */
function hostRules(facts: Facts): string {
  const ws = facts.workspace ?? {};
  const folder = ws.path || process.cwd();
  return [
    `You are running directly on the user's Mac${MACOS ? ` (macOS ${MACOS})` : ""}, not in a sandbox. The user started you this way on purpose, to use tools that only their Mac has. You act with their own permissions: whatever you run can read and change their files, use their accounts and reach any address, and Groundstop does not block or record it. Be as careful as a colleague at their keyboard.`,
    `- Your folder is ${JSON.stringify(folder)}, the user's own. Every change you make there lands at once; there is no copy and no review step. Work inside it, and look elsewhere only when the user asks you to.`,
    "- Leave the rest of the Mac alone. Do not read or change files outside your folder (dotfiles in the home folder, ~/Library, keychains, SSH keys, other projects), never use sudo, and do not install or upgrade software for the whole Mac (brew, global npm or pip packages) without asking. Install what a project needs into the project.",
    "- Do not act on the Mac itself unless asked: no changing system or app settings (defaults, launchctl), no controlling other apps or opening windows (osascript, open), no screenshots of the screen, no clipboard. Stop only processes you started.",
    "- The folder's git repository is the user's. Do not run git init, commit, stash, reset, switch branches, rewrite history or push unless the user asks. To keep states of your own work you can go back to, use `checkpoint` (save, list, diff, restore a file); it keeps its own repository outside the folder.",
    "- Delete only files you made during this task; for anything else ask first, and prefer `trash` to `rm`.",
    "- Do not download and run scripts or programs from the internet (curl | sh, unknown binaries) without asking.",
    "- If the user denies a command, accept it. Do not try to get the same effect another way; ask them instead.",
    "- This is macOS, not Linux: the BSD tools, zsh, Homebrew under /opt/homebrew. GNU flags fail here: write `sed -i ''` (not `sed -i`), `stat -f %z` (not `stat -c`), `date -v-1d` (not `date -d`), `grep -E` (no `-P`), `cat -v` (no `-A`); there is no `timeout` (use job_start and job_wait). Read the macos-tools skill before you build Apple projects (Swift, Xcode, simulators) or when a command that works on Linux fails here.",
    `- To check web work, run the checker: \`pagecheck index.html\` prints errors with file:line, WebGL and screenshot facts, and saves screenshots in .shots/ (\`--help\` for key presses, clicks and timed shots; the browser-check skill explains it). It drives the Mac's Chrome headless, with the GPU, without touching the user's windows. If you can read images, read the screenshots to look at your work.`,
    "- Images you save in your folder are shown to the user in the conversation.",
    "- Long conversations are summarised automatically when the context fills up. If you are unsure of an earlier detail after that, read the files again rather than guess.",
    '- Your settings can change while you work. The current ones arrive in messages that start with "[Groundstop]"; the latest one is in force.',
  ].join("\n");
}

function rules(facts: Facts): string {
  if (HOST || facts.place === "host") return hostRules(facts);
  const ws = facts.workspace ?? {};
  const where =
    ws.mode === "mount"
      ? `It is the user's folder${ws.folder ? ` "${ws.folder}"` : ""}, shared live: every change lands on their Mac at once.`
      : ws.folder
        ? `It holds a copy of the user's folder "${ws.folder}". What you change there is copied back to that folder on their Mac while you work and when you stop. Commits stay in the sandbox (.git never copies back), and tool or editor configuration (.claude, .pi, .vscode and the like) waits for the user to review it.`
        : "It is a new, empty folder made for this task; what you make there is copied to the user's Mac.";
  return [
    "You are working inside a Groundstop sandbox: a small Linux virtual machine (Alpine Linux, apk for packages) on the user's Mac. It is not the Mac.",
    `- Your files are in /workspace. ${where}`,
    "- Nothing else on the Mac is visible from here. The Mac itself (its localhost and its services) and private networks can never be reached, whatever the settings say.",
    "- Every network request you make outside the model is logged and shown to the user, whether it was let through or blocked.",
    '- A request refused with "Blocked by the sandbox" is the sandbox\'s policy, not a fault of the website. Do not retry it or look for a way around it; tell the user which site you need and why. Only they can change the setting.',
    "- If the user denies a command, accept it. Do not try to get the same effect another way; ask them instead.",
    "- Images you save under /workspace are shown to the user in the conversation.",
    ...(BROWSER
      ? [
          `- A headless browser is installed for checking web work. The quickest way is the checker: \`node ${LIB}/pagecheck.mjs index.html\` prints errors with file:line, WebGL and screenshot facts, and saves screenshots in .shots/ (\`--help\` for key presses, clicks and timed shots; the browser-check skill explains it). WebGL is drawn in software here, at a few frames a second. If you can read images, read the screenshots to look at your work.`,
          '- For your own browser scripts: Chromium is at /usr/bin/chromium with playwright-core (in Node: `import { chromium } from "playwright-core"`, then `chromium.launch({ executablePath: "/usr/bin/chromium" })`). Serve pages over http, not file://. Do not install other browsers: the ones Playwright and Puppeteer download cannot run on this Linux.',
        ]
      : []),
    "- Long conversations are summarised automatically when the context fills up. If you are unsure of an earlier detail after that, read the files again rather than guess.",
    '- These settings can change while you work. The current ones arrive in messages that start with "[Groundstop]"; the latest one is in force.',
  ].join("\n");
}

function settings(facts: Facts): string {
  const model = facts.model ?? {};
  const lines = [
    `- Network: ${network(facts)}`,
    `- Approvals: ${APPROVALS[facts.approvals ?? "ask"] ?? APPROVALS.ask}`,
  ];
  if (model.id) {
    const sees = model.vision === true ? "it can read images" : model.vision === false ? "text only, it cannot read images" : "";
    const room = model.contextWindow ? `a ${model.contextWindow.toLocaleString("en-US")}-token context` : "";
    lines.push(`- Model: ${model.id}${sees || room ? ` (${[sees, room].filter(Boolean).join(", ")})` : ""}.`);
  }
  const until = facts.until ? localClock(facts.until) : null;
  if (until) {
    lines.push(`- Deadline: work on the task until ${until} (the user's local time; \`date\` shows the time now). Use the whole time: when one improvement is done, start the next. Do not sleep or wait to pass time.`);
  }
  return lines.join("\n");
}

/** What changed, in words, between the settings the model last saw and the current ones. */
function changes(before: Facts | null, now: Facts): string[] {
  if (!before) return [];
  const out: string[] = [];
  if (before.network !== now.network) out.push(`the network is now ${modeName(now)} (it was ${modeName(before)})`);
  else if (network(before) !== network(now)) out.push(`what the ${modeName(now)} network lets through changed`);
  if (before.approvals !== now.approvals) out.push(`approvals are now ${now.approvals === "auto" ? "auto" : "ask first"}`);
  return out;
}

export default function (pi: any) {
  let facts: Facts | null = null; // the latest facts from the supervisor
  let told: Facts | null = null; // the facts behind the last settings message the model got
  let restate = true; // the next chance should send the full settings (first run, or after a compaction)
  let running = false;
  let timer: ReturnType<typeof setTimeout> | null = null;

  const same = (a: Facts | null, b: Facts | null) => !!a && !!b && settings(a) === settings(b);
  const message = (): string | null => {
    if (!facts) return null;
    if (!restate && same(told, facts)) return null;
    const changed = restate ? [] : changes(told, facts);
    const what = HOST ? "settings" : "sandbox settings";
    const head = changed.length ? `[Groundstop] The user changed the ${what}: ${changed.join("; ")}.` : `[Groundstop] ${HOST ? "Settings" : "Sandbox settings"}:`;
    told = facts;
    restate = false;
    return `${head}\n${settings(facts)}`;
  };
  // Mid-run, the note goes in before the model's next call. Idle, it waits for the next prompt.
  const deliverSoon = () => {
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => {
      timer = null;
      if (!running) return;
      const content = message();
      // details never reach the model; the web app shows the rules beside the settings
      if (content && facts) pi.sendMessage({ customType: TYPE, content, display: true, details: { rules: rules(facts) } }, { deliverAs: "steer" });
    }, 600);
  };

  pi.registerCommand(COMMAND, {
    description: "Sandbox facts from the Groundstop supervisor (not for people)",
    handler: async (args: string) => {
      try {
        facts = JSON.parse(String(args ?? ""));
      } catch {
        return;
      }
      if (told) deliverSoon();
    },
  });

  pi.on("before_agent_start", async (event: any) => {
    if (!facts) return;
    const result: any = {};
    const sections = event.systemPromptOptions?.sections;
    if (sections && typeof sections === "object") sections.groundstop = rules(facts);
    else result.systemPrompt = `${event.systemPrompt}\n\n<groundstop>\n${rules(facts)}\n</groundstop>`;
    const content = message();
    if (content) result.message = { customType: TYPE, content, display: true, details: { rules: rules(facts) } };
    return result;
  });
  pi.on("agent_start", () => {
    running = true;
  });
  pi.on("agent_settled", () => {
    running = false;
  });
  // A summary may drop the last settings message, so the model hears them again.
  pi.on("session_compact", () => {
    restate = true;
    if (running) deliverSoon();
  });
}
