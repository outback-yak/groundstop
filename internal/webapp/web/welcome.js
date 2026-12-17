"use strict";
// The welcome page: where this computer stands before its first sandbox, as the steps of
// "groundstop setup" (GET /api/v1/onboarding), each with the command that does it; what the parts
// of Groundstop are; and how to make it yours. It changes nothing by itself: a step is done in a
// terminal, in the models sheet or on the New sandbox page, and this page sees it.

const WELCOME_PARTS = [
  ["The command", "groundstop, in a terminal. Everything this page does is also a command."],
  ["The daemon", "One per user, started at login. It keeps the list of sandboxes and answers over a socket only you can open. It listens on no network port."],
  ["A sandbox", "A virtual machine with a copy of one folder and an agent in it. Sandboxes keep running when the daemon stops."],
  ["The gateway", "Every request a sandbox makes leaves through it and is recorded. Sealed, the default: the model and nothing else. Gated: the hosts you list. Open: any public host, never this computer or your network."],
  ["The model", "A model server on this computer. Groundstop downloads and starts one from a recipe, or talks to one you run yourself."],
  ["The web app", "This page, on 127.0.0.1. It shows what the commands show."],
];
const WELCOME_EXTEND = [
  ["A sandbox file", "groundstop.toml in a project says which folder is copied in, what the network may reach, how large the machine is, and the task. Anything wider than the sealed default needs your yes.", "groundstop help extend"],
  ["Your own model", "A recipe from a GGUF repository on Hugging Face, sized to this computer.", "groundstop model add <owner/repo>"],
  ["A model server you run", "Ollama, LM Studio or llama-server on this computer.", "groundstop provider add mine --url http://127.0.0.1:11434 --model <its name>"],
  ["Instructions and skills", "AGENTS.md in the project is read by the agent. Skills are folders with a SKILL.md in the project's .agents/skills.", ""],
  ["The base disk", "Add a package to what every sandbox starts from.", "groundstop image build --package <name>"],
];

function openWelcome() {
  const v = { kind: "welcome", shown: {}, closed: false, report: null, error: "", loading: false };
  v.lead = h("p", { class: "wl-lead" });
  v.steps = h("ol", { class: "wl-steps" });
  v.advice = h("div");
  const parts = h("dl", { class: "wl-parts" });
  for (const [name, text] of WELCOME_PARTS) parts.append(h("dt", { text: name }), h("dd", { text: text }));
  const extend = h("div", { class: "wl-extend" });
  for (const [name, text, command] of WELCOME_EXTEND) {
    extend.append(h("div", { class: "wl-row" }, h("b", { text: name }), h("span", { text: text }), command ? welcomeCommand(command) : null));
  }
  v.root = h("section", { class: "view" }, h("div", { class: "ov" }, h("div", { class: "ov-inner narrow" },
    h("div", { class: "ov-top" }, h("button", { class: "icon side-toggle", type: "button", "aria-label": "Show sandboxes", "data-side": true }, icon("side")), h("h1", { class: "page-h", text: "Welcome" })),
    v.lead,
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("list"), "Setting up", h("span", { class: "aside" }, h("button", { class: "btn sm ghost", type: "button", text: "Check again", on: { click: () => loadWelcome(v) } }))),
      v.steps,
      h("p", { class: "wl-note" }, "One command does every step that is left, and asks first: ", welcomeCommand("groundstop setup"))),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("chip"), "A model for this computer"), v.advice),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("shield"), "What Groundstop is"),
      h("p", { class: "wl-text", text: "A coding agent is most useful when it may run commands, install packages and edit files without asking each time. On your own computer that also lets it read your keys, reach your network and change any file you can. Groundstop gives the agent a computer of its own instead, and decides what crosses the line." }),
      parts,
      h("p", { class: "wl-text", text: "In goes a copy of the folder you name, your messages and the model's answers. Out comes a change set: the files the agent changed, which you read and apply yourself. .git is never written, and files that run code on your computer, such as git hooks and editor settings, are held until you release them." })),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("sliders"), "Making it yours"), extend),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("warn"), "When something does not work"),
      h("p", { class: "wl-text" }, "The doctor checks the installation and says how to fix what is wrong. It works when the daemon does not: ", welcomeCommand("groundstop doctor")),
      h("p", { class: "wl-text" }, "The same checks are under Health in ", h("a", { href: "/settings", text: "Settings" }), ".")))));
  $("stage").replaceChildren(v.root);
  loadWelcome(v);
  // While a step is still to do, look again every few seconds: a download ends, a model starts.
  const timer = setInterval(() => {
    if (v.closed) { clearInterval(timer); return; }
    if (!document.hidden && !(v.report && v.report.ready && welcomeStep(v.report, "sandbox").state === "done")) loadWelcome(v);
  }, 6000);
  return v;
}
function welcomeCommand(text) {
  return h("span", { class: "wl-cmd" }, h("code", { text: text }), copyButton(() => text, "Command"));
}
function welcomeStep(report, id) {
  return (report.steps || []).find((step) => step.id === id) || { state: "" };
}
async function loadWelcome(v) {
  if (v.loading) return;
  v.loading = true;
  try { v.report = await api("GET", "/api/v1/onboarding", undefined, "onboarding"); v.error = ""; }
  catch (error) { v.error = error.missing ? "This daemon is older than the web app and has no setup report. Move it onto the new build with: groundstop start" : error.message; }
  v.loading = false;
  if (!v.closed) renderSoon();
}
/** Whether a first visit should land on the welcome page: something is still to do before a first sandbox. */
async function welcomeWanted() {
  try {
    const report = await api("GET", "/api/v1/onboarding", undefined, "onboarding");
    return !report.ready || welcomeStep(report, "sandbox").state !== "done";
  } catch (error) { return false; }
}
function renderWelcome(v) {
  const r = v.report;
  if (!changed(v.shown, "report", [r, v.error])) return;
  if (!r) {
    v.lead.textContent = v.error || "Looking at this computer…";
    v.steps.replaceChildren();
    v.advice.replaceChildren();
    return;
  }
  const left = r.steps.filter((step) => step.state !== "done").length;
  v.lead.textContent = left === 0 ? "Everything is set up. Start a sandbox whenever you like."
    : r.ready ? "This computer is ready. A first sandbox is what is left."
      : left === 1 ? "One step is left before a first sandbox." : left + " steps are left before a first sandbox.";
  const STATE = { done: ["ok", "done"], todo: ["tight", "to do"], blocked: ["have", "waits"] };
  v.steps.replaceChildren(...r.steps.map((step) => {
    const state = STATE[step.state] || ["have", step.state];
    const row = h("li", { class: "wl-step " + step.state },
      h("div", { class: "wl-head" }, h("b", { text: step.title }), h("span", { class: "chip " + state[0], text: state[1] })),
      h("div", { class: "wl-sum", text: step.summary }));
    if (step.state === "done") return row;
    for (const check of step.checks || []) {
      if (check.ok) continue;
      row.append(h("div", { class: "wl-check" }, h("span", { text: check.name + ": " + check.detail }), check.fix ? h("span", { class: "wl-fix", text: "Fix: " + check.fix }) : null));
    }
    const actions = h("div", { class: "wl-actions" });
    if (step.do) actions.append(welcomeCommand(step.do));
    if (step.id === "model") actions.append(h("button", { class: "btn sm", type: "button", text: "Open models", on: { click: openModels } }));
    if (step.id === "sandbox" && step.state === "todo") actions.append(h("a", { class: "btn sm primary", href: "/new", text: "New sandbox" }));
    if (actions.childNodes.length) row.append(actions);
    return row;
  }));
  const a = r.advice;
  if (!a) { v.advice.replaceChildren(h("p", { class: "wl-text", text: "The models could not be read." })); return; }
  const gb = (n) => (n >= 9.95e9 ? Math.round(n / 1e9) : Math.round(n / 1e8) / 10) + " GB";
  const rows = (a.fits || []).map((fit) => h("div", { class: "wl-fit" + (fit.id === a.pick ? " pick" : "") },
    h("b", { text: fit.id }), fit.id === a.pick ? h("span", { class: "chip ok", text: a.have ? "in use" : "suggested" }) : null,
    h("span", { class: "wl-why", text: fit.why.replace(/^[^:]+: /, "") })));
  v.advice.replaceChildren(
    h("p", { class: "wl-text", text: "This computer has " + Math.round(a.memory_bytes / 1073741824) + " GB of memory, which is " + gb(a.memory_bytes) + " in the units models are measured in. Models may use " + gb(a.share_bytes) + " of it; the rest is the system's. Sandboxes share what a model leaves: about 0.4 GB each when idle, 1.6 GB with the browser open, 2.6 GB at the most with the default setting. " + gb(a.disk_free_bytes) + " of disk is free." }),
    ...rows,
    a.pick ? null : h("p", { class: "wl-text", text: a.reason + "." }));
}
