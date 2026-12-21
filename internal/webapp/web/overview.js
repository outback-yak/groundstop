"use strict";
// The overview: what waits for the user, the telemetry band with small charts drawn from what this
// page has seen since it loaded, the sandboxes table and the live activity feed. And the New
// sandbox page: the welcome line and the composer that starts a sandbox.

const WELCOME = [
  { text: "Agents hold short." },
  { text: "What should the agent do?" },
  { text: "Cleared for nothing yet. What's the task?" },
  { text: "Name a folder. Hand over a task." },
  { text: "Nothing leaves the ground without you." },
  { text: "The runway is quiet." },
  { text: "Give it a task. Keep the keys." },
  { text: "Holding short of runway one." },
  { text: "A sealed box, waiting for a job." },
  { text: "Tell it once. Watch every step." },
  { text: "The model, and nothing else. Unless you say so." },
  { text: "Every request is logged. Even the boring ones." },
  { text: "Flight plan, please." },
  { text: "Mistakes stay in the box." },
  { text: "Ground crew standing by." },
  { text: "Draft it, run it, read the diff." },
  { text: "Nothing is applied until you read it." },
  { text: "What's been taxiing all week?" },
  { text: "Somewhere a test is failing. Point at it." },
  { text: "Chocks in. Engines optional." },
  { text: "Pick a folder. Any folder." },
  { text: "A careful intern, on a short leash." },
  { text: "The tower is listening." },
  { text: "Grounded, on purpose." },
  { text: "Type the thing you keep putting off." },
  { text: "Small task? Large task? Both stay sealed." },
  { text: "No boarding pass required." },
  { text: "What would you like off your plate?" },
  { text: "Seal checked. Ready when you are." },
  { text: "Clearance is yours to give." },
  { text: "Good morning. The runway is clear.", when: (c) => c.hour >= 5 && c.hour < 11 },
  { text: "Morning. Coffee first, or the task?", when: (c) => c.hour >= 5 && c.hour < 11 },
  { text: "Afternoon. Something to hand off?", when: (c) => c.hour >= 12 && c.hour < 17 },
  { text: "Evening. Let the agent take the late shift.", when: (c) => c.hour >= 17 && c.hour < 22 },
  { text: "Late. The agents don't mind.", when: (c) => c.hour >= 22 || c.hour < 5 },
  { text: "Night shift. Quiet skies.", when: (c) => c.hour >= 22 || c.hour < 5 },
  { text: "One agent is out. Another one?", when: (c) => c.working === 1 },
  { text: "Agents at work. Room for one more.", when: (c) => c.working > 1 },
  { text: "Someone is holding short for you.", when: (c) => c.waiting > 0 },
  { text: "A question waits below. Then the next task.", when: (c) => c.waiting > 0 },
  { text: "All quiet on the apron.", when: (c) => c.total > 0 && c.working === 0 && c.waiting === 0 },
  { text: "First flight. Where to?", when: (c) => c.total === 0 },
];
let welcomeLast = -1;
/** A welcome line that fits the hour and what is going on, never the same one twice in a row. */
function pickWelcome() {
  const list = app.sandboxes;
  const context = {
    hour: new Date().getHours(),
    total: list.length,
    working: list.filter((sb) => alive(sb) && (sb.state === "working" || sb.state === "starting")).length,
    waiting: list.filter(needsYou).length,
  };
  if (welcomeLast < 0) { try { welcomeLast = Number(window.sessionStorage.getItem("groundstop-welcome") || -1); } catch (error) { welcomeLast = -1; } }
  const fitting = WELCOME.map((line, index) => index).filter((index) => index !== welcomeLast && (!WELCOME[index].when || WELCOME[index].when(context)));
  // a line written for this moment is twice as likely as a general one
  const weighted = fitting.flatMap((index) => (WELCOME[index].when ? [index, index] : [index]));
  const pick = weighted.length ? weighted[Math.floor(Math.random() * weighted.length)] : 0;
  welcomeLast = pick;
  try { window.sessionStorage.setItem("groundstop-welcome", String(pick)); } catch (error) { /* optional */ }
  return WELCOME[pick].text;
}

function recentFolders() {
  const kept = store.json("groundstop-folders", []);
  const used = app.sandboxes.slice().reverse().map((sb) => str(sb.project)).filter(Boolean);
  return Array.from(new Set((Array.isArray(kept) ? kept.filter((entry) => typeof entry === "string") : []).concat(used))).slice(0, 8);
}
function rememberFolder(dir) {
  store.set("groundstop-folders", JSON.stringify([dir].concat(recentFolders().filter((entry) => entry !== dir)).slice(0, 8)));
}

// ---------- the New sandbox page ----------
/** The page that starts a sandbox: a welcome line, the task, the first settings and, from the attachments menu, a folder and images. */
/** "39.4 / 103 GB": a part of a whole in one unit, short enough for a narrow card. */
function usedOf(part, whole) {
  const a = bytes(part), b = bytes(whole);
  const unit = (text) => text.replace(/^[\d.,]+\s*/, "");
  return unit(a) === unit(b) ? a.slice(0, a.length - unit(a).length).trim() + " / " + b : a + " / " + b;
}

/**
 * The seals a sandbox can be started with, besides sealed. policy is the create request's network
 * (docs/API.md): the whole policy, used in place of the sandbox file's. ask is what the user
 * confirms first, as in the sidebar: the title, the text and the button.
 */
const START_NET = {
  registries: { label: "Gated: package registries", short: "Gated", policy: { mode: "gated", registries: true },
    desc: "The model and package downloads.",
    ask: ["Let the package registries through?", "For downloads only, from the first moment of this sandbox. Hosts of your own are added in its sidebar once it runs. " + REGISTRY_WARNING, "Allow registries"] },
  open: { label: "Open", short: "Open", policy: { mode: "open" }, desc: NET.open.desc,
    ask: ["Start with the seal open?", "The agent will reach any public host from its first moment, so anything it reads can leave. Every request is logged, and this computer and private networks stay out of reach.", "Use Open"] },
};

function openNewSandbox() {
  const v = { kind: "new", shown: {}, busy: false, closed: false, thinking: store.get("groundstop-thinking") || "", approvals: store.get("groundstop-approvals") || "" };
  if (!own(THINK, v.thinking)) v.thinking = "";
  if (v.approvals !== "ask" && v.approvals !== "auto") v.approvals = "";
  v.headline = h("h1", { class: "welcome", text: pickWelcome() });
  // Without a folder, a sandbox starts in a new, empty one: the folder field shows only once it is
  // asked for in the attachments menu, and closing it starts the sandbox without one again. Images
  // go with the first message, as they do in a sandbox's own composer.
  v.attached = false;
  v.images = [];
  // The seal the sandbox starts with: "" is sealed (or what the folder's sandbox file asks, once
  // accepted), else a key of START_NET, or "host": no sandbox at all, the agent on this computer
  // (SPEC 14.1). It is chosen for each sandbox and never remembered: a seal that was opened once
  // must not open the next sandbox too, and an agent let out once must not be let out again.
  v.net = "";
  v.fileInput = h("input", { type: "file", accept: IMAGE_TYPES.join(","), multiple: true, hidden: true, tabindex: "-1" });
  v.imageTray = h("div", { class: "attach-tray", hidden: true });
  v.path = h("input", { type: "text", class: "mono", placeholder: "/path/to/a/project", "aria-label": "Project folder", autocomplete: "off", autocapitalize: "off", spellcheck: "false" });
  v.choose = h("button", { class: "btn sm ghost", type: "button", hidden: !has("choose-folder"), title: "Pick the folder in this computer's folder dialog" }, "Choose…");
  v.recentBtn = h("button", { class: "icon", type: "button", "aria-label": "Recent folders", "aria-haspopup": "menu", title: "Recent folders" }, icon("clock"));
  v.detach = h("button", { class: "icon", type: "button", "aria-label": "Remove the folder", title: "Start in a new, empty folder instead (Esc)" }, icon("x"));
  v.attach = h("button", { class: "ctl", type: "button", "aria-label": "Attachments", "aria-haspopup": "menu", title: "Attach a folder or images" }, icon("clip"), h("span", { class: "t", text: "Attach" }));
  v.sealBtn = h("button", { class: "ctl", type: "button", "aria-haspopup": "menu", title: "What the sandbox can reach from its first moment. You can change it later, in the sandbox's sidebar." });
  v.task = h("textarea", { rows: "3", "aria-label": "Task", placeholder: "Describe the task (optional). You can keep talking to the agent afterwards." });
  v.thinkBtn = h("button", { class: "ctl", type: "button", "aria-haspopup": "menu", title: "How long the agent thinks before it acts" });
  v.apprBtn = h("button", { class: "ctl", type: "button", "aria-haspopup": "menu", title: "Whether what the agent asks waits for you" });
  v.hint = h("span", { class: "chint" });
  v.send = h("button", { class: "sendbtn", type: "button", "aria-label": "Start sandbox", title: "Start sandbox (Enter)" }, icon("up"));
  v.tray = h("div", { class: "tray", hidden: true });
  v.problem = h("div", { class: "problem", role: "alert", hidden: true });
  v.recent = h("div", { class: "recent-folders", hidden: true });
  v.footnote = h("p", { class: "dim small center" });
  v.lede = h("p", { class: "lede" });
  v.field = h("div", { class: "field", hidden: true, title: "The folder the agent works on, copied into its sandbox." }, icon("folder"), v.path, v.choose, v.recentBtn, v.detach);
  const composer = h("div", { class: "composer hero-composer" }, v.tray, v.field, v.imageTray,
    v.task, v.fileInput,
    h("div", { class: "ctools" }, v.attach,
      v.sealBtn, v.thinkBtn, v.apprBtn, h("span", { class: "spacer" }), v.hint, v.send));
  v.root = h("section", { class: "view" }, h("div", { class: "ov new-page" }, h("div", { class: "ov-inner narrow" },
    h("div", { class: "ov-top" }, h("button", { class: "icon side-toggle", type: "button", "aria-label": "Show sandboxes", "data-side": true }, icon("side")), heroMark()),
    h("div", { class: "hero" }, v.headline, v.lede),
    composer, v.problem, v.recent, v.footnote)));

  const start = () => {
    const path = v.attached ? v.path.value.trim() : "";
    if (v.busy) return;
    // Without a folder, the daemon makes a new, empty one for the sandbox.
    const request = path ? { path: path } : { scratch: true };
    // A task with images is the first message rather than the task, since only a message carries
    // images; the sandbox is then named after it all the same (SPEC 8.1).
    v.first = null;
    if (v.images.length) {
      if (!v.task.value.trim()) { showProblem(v, "Say what the agent should do with the images."); v.task.focus(); return; }
      v.first = { text: v.task.value, images: v.images.slice() };
    } else if (v.task.value.trim()) request.task = v.task.value;
    if (v.thinking) request.thinking = v.thinking;
    if (v.approvals) request.approval_mode = v.approvals;
    // An agent on this computer has no seal, so it never carries a network policy: the daemon
    // refuses one. It asks for the host driver, and the start asks the user to confirm.
    if (v.net === "host") request.driver = "host";
    else if (own(START_NET, v.net)) request.network = START_NET[v.net].policy;
    startSandbox(v, request, "");
  };
  const usePath = (dir) => { setAttached(v, true); v.path.value = dir; clearAcceptance(v); syncStart(v); v.task.focus(); };
  v.send.addEventListener("click", start);
  v.attach.addEventListener("click", () => {
    const folders = recentFolders().filter((dir) => dir !== (v.attached ? v.path.value.trim() : "")).slice(0, 5);
    menu(v.attach, [{ heading: "Attach" },
      { icon: "folder", label: v.attached ? "Change the sandbox folder" : "Sandbox folder", hint: v.net === "host" ? "A folder of yours, which the agent works in itself" : "A folder of yours, copied into the sandbox", run: () => { setAttached(v, true); v.path.select(); } },
      { icon: "image", label: "Images", hint: "PNG, JPEG, GIF or WebP, up to " + MAX_IMAGES + " of 5 MiB each", disabled: v.images.length >= MAX_IMAGES, run: () => v.fileInput.click() }]
      .concat(v.attached ? [{ icon: "x", label: "Remove the folder", hint: "Start in a new, empty folder", run: () => { setAttached(v, false); v.task.focus(); } }] : [])
      .concat(folders.length ? [{ heading: "Recent folders" }].concat(folders.map((dir) => ({ icon: "folder", label: baseName(dir), hint: dir, run: () => usePath(dir) }))) : []),
      { alignLeft: true });
  });
  v.fileInput.addEventListener("change", () => { addStartImages(v, Array.from(v.fileInput.files || [])); v.fileInput.value = ""; });
  v.task.addEventListener("paste", (event) => {
    const images = Array.from((event.clipboardData && event.clipboardData.files) || []).filter((file) => /^image\//.test(file.type));
    if (images.length) { event.preventDefault(); addStartImages(v, images); }
  });
  const hasFiles = (event) => event.dataTransfer && Array.from(event.dataTransfer.types || []).includes("Files");
  composer.addEventListener("dragover", (event) => { if (hasFiles(event)) { event.preventDefault(); composer.classList.add("dropping"); } });
  composer.addEventListener("dragleave", (event) => { if (!composer.contains(event.relatedTarget)) composer.classList.remove("dropping"); });
  composer.addEventListener("drop", (event) => {
    composer.classList.remove("dropping");
    if (!hasFiles(event)) return;
    event.preventDefault();
    addStartImages(v, Array.from(event.dataTransfer.files || []));
  });
  v.detach.addEventListener("click", () => { setAttached(v, false); v.task.focus(); });
  onEnter(v.path, () => v.task.focus());
  v.path.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !v.path.value.trim()) { event.preventDefault(); event.stopPropagation(); setAttached(v, false); v.task.focus(); }
  });
  onEnter(v.task, start);
  v.path.addEventListener("input", () => { clearAcceptance(v); syncStart(v); });
  v.task.value = store.get("groundstop-draft-new") || "";
  v.task.addEventListener("input", () => { grow(v.task, 320); syncStart(v); store.set("groundstop-draft-new", v.task.value.slice(0, 20000)); });
  v.choose.addEventListener("click", () => chooseFolder(v));
  v.recentBtn.addEventListener("click", () => {
    const folders = recentFolders();
    menu(v.recentBtn, folders.length ? [{ heading: "Recent folders" }].concat(folders.map((dir) => ({ icon: "folder", label: baseName(dir), hint: dir, run: () => usePath(dir) })))
      : [{ heading: "No recent folders yet" }]);
  });
  v.recent.addEventListener("click", (event) => {
    const chip = event.target instanceof Element ? event.target.closest("[data-dir]") : null;
    if (chip) usePath(chip.getAttribute("data-dir"));
  });
  v.thinkBtn.addEventListener("click", () => menu(v.thinkBtn, [{ heading: "Thinking at the start" }, { label: "The default", hint: "Medium, unless its sandbox file says", checked: !v.thinking, run: () => { v.thinking = ""; store.set("groundstop-thinking", null); syncStart(v); } }]
    .concat(THINK_LEVELS.map((level) => ({ label: THINK[level].label, hint: THINK[level].desc, checked: v.thinking === level, run: () => { v.thinking = level; store.set("groundstop-thinking", level); syncStart(v); } }))), { alignLeft: true }));
  v.sealBtn.addEventListener("click", () => {
    const folder = v.attached && Boolean(v.path.value.trim());
    const choose = async (key) => {
      if (key === v.net) return;
      const ask = own(START_NET, key) ? START_NET[key].ask : null;
      if (ask && !(await confirmBox(ask[0], ask[1], ask[2]))) return;
      if (v.closed) return;
      v.net = key;
      clearAcceptance(v);
      syncStart(v);
    };
    const entries = [{ heading: "The seal at the start" },
      { icon: netIcon("sealed", 16), label: "Sealed", hint: folder ? "The model and nothing else, unless the folder's sandbox file asks for more: you are asked first." : NET.sealed.desc, checked: !v.net, run: () => choose("") }]
      .concat(Object.keys(START_NET).map((key) => ({ icon: netIcon(START_NET[key].policy.mode, 16), label: START_NET[key].label, hint: START_NET[key].desc + (folder ? " Used in place of what the folder's sandbox file asks." : ""), checked: v.net === key, run: () => choose(key) })));
    // No seal at all, set apart at the end: offered only while the daemon says the setting is on.
    // Choosing it asks nothing yet; the start does, every time, with the daemon's warning.
    const host = hostAgentsInfo();
    if (host && host.allowed) {
      entries.push("-", { icon: "warn", warn: true, label: "On this computer — not a sandbox", checked: v.net === "host", disabled: !host.ready,
        hint: host.ready ? "Runs on this Mac with your rights, in the folder itself. Asks every time it starts." : (host.problem ? "Not ready yet: " + clip(host.problem, 300) : "This computer cannot run the agent yet."),
        run: () => choose("host") });
    }
    menu(v.sealBtn, entries, { alignLeft: true });
  });
  v.apprBtn.addEventListener("click", () => menu(v.apprBtn, [{ heading: "What the agent asks" }].concat(["auto", "ask"].map((mode) => ({ icon: mode === "ask" ? "shield" : "check", label: APPROVE[mode].label, hint: APPROVE[mode].desc, checked: startApprovals(v) === mode, run: () => { v.approvals = mode; store.set("groundstop-approvals", mode); syncStart(v); } }))), { alignLeft: true }));

  $("stage").replaceChildren(v.root);
  // Whether agents may run on this computer changes in Settings or on the command line: ask the
  // daemon again for this page, so the seal menu offers what it says now.
  api("GET", "/api/version").then((data) => { app.version = data; if (!v.closed) syncStart(v); }, () => {});
  grow(v.task, 320);
  syncStart(v);
  v.task.focus();
  return v;
}
/** Shows the folder field, or hides it and forgets the folder, so that the sandbox starts in a new one. */
function setAttached(v, on) {
  v.attached = on;
  v.field.hidden = !on;
  v.recent.hidden = !on;
  if (!on) { v.path.value = ""; clearAcceptance(v); }
  syncStart(v);
  if (on) v.path.focus();
}
/** Adds images for the first message, with the checks of a sandbox's own composer. */
function addStartImages(v, files) {
  for (const file of files) {
    if (v.images.length >= MAX_IMAGES) { toast("At most " + MAX_IMAGES + " images go with one message.", "error"); break; }
    if (!IMAGE_TYPES.includes(file.type)) { toast(clip(file.name || "That file", 80) + " is not a PNG, JPEG, GIF or WebP image.", "error"); continue; }
    if (file.size > MAX_IMAGE_BYTES) { toast(clip(file.name || "That image", 80) + " is larger than 5 MiB.", "error"); continue; }
    v.images.push({ file: file, url: URL.createObjectURL(file), mime: file.type, size: file.size, name: str(file.name) });
  }
  renderStartImages(v);
  syncStart(v);
  v.task.focus();
}
function renderStartImages(v) {
  v.imageTray.hidden = v.images.length === 0;
  v.imageTray.replaceChildren(...v.images.map((entry, index) => {
    const img = h("img", { alt: entry.name });
    img.src = entry.url;
    const remove = h("button", { class: "rm", type: "button", "aria-label": "Remove " + (entry.name || "image") }, icon("x"));
    remove.addEventListener("click", () => {
      URL.revokeObjectURL(entry.url);
      v.images.splice(index, 1);
      renderStartImages(v);
      syncStart(v);
    });
    return h("div", { class: "thumb", title: entry.name + " · " + bytes(entry.size) }, img, remove);
  }), v.images.length ? h("span", { class: "dim small", text: plural(v.images.length, "image") + " · " + bytes(v.images.reduce((sum, entry) => sum + entry.size, 0)) + " · sent with the task" }) : null);
}
/**
 * Hands a new sandbox its first message, with images. The machine may still be booting when the
 * start is answered, so a refusal for a sandbox that is not running yet is tried again until it
 * runs, fails or a minute and a half has passed. A message that cannot be sent is kept as the
 * sandbox's draft.
 */
async function sendFirst(id, first) {
  app.firstImages.set(id, { text: first.text, urls: first.images.map((entry) => entry.url) });
  try {
    const images = await Promise.all(first.images.map(async (entry) => ({ mime: entry.mime, data: await readBase64(entry.file) })));
    const until = Date.now() + 90000;
    for (;;) {
      try {
        await api("POST", sbPath(id, "messages"), { text: first.text, images: images }, "messages");
        tickNow();
        return;
      } catch (error) {
        const sb = app.byId.get(id);
        const ended = sb && (sb.state === "failed" || sb.state === "stopped");
        if (error.code !== "sandbox_stopped" || ended || Date.now() > until) throw error;
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
    }
  } catch (error) {
    app.firstImages.delete(id);
    store.set("groundstop-draft-" + id, first.text.slice(0, 20000));
    if (error.code === "too_large") toast("The first message was not sent: at most 8 images of 5 MiB each go with one message. Its text is in the composer.", "error");
    else fail(error, "The first message was not sent (its text is in the composer)");
  }
}
function renderNewSandbox(v) {
  syncStart(v);
  const folders = recentFolders().slice(0, 6);
  if (!changed(v.shown, "recent", folders)) return;
  v.recent.replaceChildren(...(folders.length ? [h("span", { class: "micro", text: "Recent folders" })].concat(folders.map((dir) =>
    h("button", { class: "fchip", type: "button", "data-dir": dir, title: dir }, icon("folder"), h("span", { text: baseName(dir) })))) : []));
}

// ---------- the overview ----------
function openOverview() {
  const v = { kind: "overview", shown: {}, closed: false, hover: {} };
  v.lede = h("p", { class: "lede" });
  v.warn = h("div", { class: "alerts" });
  v.queue = h("div", { class: "queue" });
  v.band = h("div", { class: "band", "aria-label": "Telemetry" });
  v.fleet = h("div", { class: "fleet" });
  v.fleetCount = h("span", { class: "dim small" });
  v.feed = h("div", { class: "feed" });
  v.feedCount = h("span", { class: "dim small" });
  v.doctor = h("div");
  v.foot = h("div", { class: "foot dim" });
  v.newBtn = h("a", { class: "btn primary", id: "ov-new", href: "/new", title: "Start a sandbox (N)" }, icon("plus"), h("span", { text: "New sandbox" }));
  v.root = h("section", { class: "view" }, h("div", { class: "ov" }, h("div", { class: "ov-inner" },
    h("div", { class: "ov-head" },
      h("button", { class: "icon side-toggle", type: "button", "aria-label": "Show sandboxes", "data-side": true }, icon("side")),
      h("div", { class: "ov-title" }, h("h1", { text: "Overview" }), v.lede),
      v.newBtn),
    v.warn, v.queue,
    v.band,
    h("div", { class: "split" },
      h("div", null, h("div", { class: "sec" }, h("span", { class: "micro", text: "Sandboxes" }), h("span", { class: "spacer" }), v.fleetCount), v.fleet),
      h("div", null, h("div", { class: "sec" }, h("span", { class: "micro", text: "Activity" }), h("span", { class: "spacer" }), v.feedCount), v.feed)),
    v.doctor, v.foot)));
  v.fleet.addEventListener("click", (event) => {
    const row = event.target instanceof Element ? event.target.closest("[data-open]") : null;
    if (row) go("/sandboxes/" + row.getAttribute("data-open"));
  });
  $("stage").replaceChildren(v.root);
  return v;
}
/** What the agent's questions will do: the user's choice, else the daemon's default, which is to ask for an agent on this computer. */
const startApprovals = (v) => v.approvals || (v.net === "host" ? "ask" : "auto");
function syncStart(v) {
  // The choice of this computer goes with the setting: a sandbox is started on this computer only
  // while the daemon says it may, so when it no longer does, the seal goes back to Sealed.
  const host = hostAgentsInfo();
  if (v.net === "host" && !(host && host.allowed && host.ready)) v.net = "";
  const onHost = v.net === "host";
  // An agent on this computer needs no virtual machine driver.
  const noDriver = Boolean(app.version) && !app.version.driver && !onHost;
  v.send.disabled = v.busy || noDriver;
  v.path.disabled = v.busy;
  v.task.disabled = v.busy;
  v.attach.disabled = v.busy;
  v.attach.classList.toggle("on", v.attached || v.images.length > 0);
  v.sealBtn.disabled = v.busy;
  v.detach.disabled = v.busy;
  v.choose.hidden = !has("choose-folder");
  const sealKey = (onHost ? "host" : own(START_NET, v.net) ? v.net : "") + "|" + (v.attached && v.path.value.trim() ? "folder" : "");
  if (v.sealBtn.dataset.key !== sealKey) {
    v.sealBtn.dataset.key = sealKey;
    if (onHost) v.sealBtn.replaceChildren(icon("warn"), h("span", { class: "t", text: "On this computer" }));
    else {
      v.sealBtn.replaceChildren(netIcon(own(START_NET, v.net) ? START_NET[v.net].policy.mode : "sealed", 17),
        h("span", { class: "t", text: own(START_NET, v.net) ? START_NET[v.net].short : v.attached && v.path.value.trim() ? "Sealed unless the folder asks" : "Sealed" }));
    }
    v.sealBtn.classList.toggle("onhost", onHost);
    v.sealBtn.title = onHost ? "The agent runs on this computer with your rights, not in a sandbox. Pick Sealed to start it in a sandbox." : "What the sandbox can reach from its first moment. You can change it later, in the sandbox's sidebar.";
    v.field.title = onHost ? "The folder the agent works in, itself: nothing is copied." : "The folder the agent works on, copied into its sandbox.";
    setText(v.lede, onHost ? "Say what the agent should do, in a folder of yours or a new one. It works there, with your rights."
      : "Say what the agent should do, in a folder of yours or a new one. Its work comes back as changes you review.");
    setText(v.footnote, onHost
      ? "Without a folder, the agent starts in a new, empty one. On this computer the agent works in the folder itself, so its changes land at once, with no review."
      : "Without a folder, the agent starts in a new, empty one. A folder you attach is copied into the sandbox, and nothing is written back to it until you apply the changes.");
  }
  v.thinkBtn.replaceChildren(icon("spark"), h("span", { class: "t", text: v.thinking ? "Thinking: " + THINK[v.thinking].label : "Thinking: default" }));
  const asks = startApprovals(v) === "ask";
  v.apprBtn.replaceChildren(icon(asks ? "shield" : "check"), h("span", { class: "t", text: asks ? "Ask first" : "Auto-approve" }));
  setText(v.hint, v.busy ? (onHost ? "Starting the agent…" : "Starting the sandbox…") : noDriver ? "The daemon cannot start sandboxes" : v.images.length && !v.task.value.trim() ? "Say what to do with the images" : !(v.attached && v.path.value.trim()) ? "Enter to start in a new folder" : "Enter to start");
}
async function chooseFolder(v) {
  if (v.choosing) return;
  v.choosing = true;
  v.choose.disabled = true;
  setText(v.choose, "Waiting for the dialog…");
  try {
    const picked = await api("POST", "/api/v1/host/choose-folder", v.path.value.trim() ? { start: v.path.value.trim() } : {}, "choose-folder");
    if (picked && typeof picked.path === "string" && picked.path) {
      v.path.value = picked.path;
      clearAcceptance(v);
      v.task.focus();
    }
  } catch (error) {
    if (!error.missing) fail(error, "No folder dialog");
    else v.path.focus();
  }
  v.choosing = false;
  v.choose.disabled = false;
  setText(v.choose, "Choose…");
  syncStart(v);
}
function clearAcceptance(v) {
  if (v.tray.hidden) return;
  v.tray.hidden = true;
  v.tray.replaceChildren();
}
function showProblem(v, text) {
  setText(v.problem, text);
  v.problem.hidden = !text;
}
/** The folder's sandbox file asks for more than the sealed default: show what, and ask. */
function showAcceptance(v, request, acceptance, message) {
  const fields = arr(acceptance.fields);
  const hash = str(acceptance.hash);
  const rows = fields.slice(0, 50).map((entry) => {
    const field = obj(entry);
    return h("div", { class: "wfield" }, h("code", { text: clip(str(field.field) + " = " + str(field.value), 2000) }), field.why ? h("span", { class: "why", text: clip(str(field.why), 1000) }) : null);
  });
  const yes = h("button", { class: "btn primary sm", type: "button", text: "Accept and start", disabled: !hash });
  const no = h("button", { class: "btn sm", type: "button", text: "Cancel" });
  yes.addEventListener("click", () => { clearAcceptance(v); startSandbox(v, request, hash); });
  no.addEventListener("click", () => clearAcceptance(v));
  v.tray.replaceChildren(
    h("div", { class: "row" }, icon("shield"), h("b", { text: "This folder asks for more than a sealed sandbox" })),
    message ? h("p", { class: "soft", text: message }) : null,
    acceptance.file ? h("div", { class: "path", text: clip(str(acceptance.file), 2000) }) : null,
    rows.length ? h("div", { class: "wfields" }, rows) : null,
    h("div", { class: "row" }, yes, no, h("span", { class: "dim small", text: "Nothing starts until you accept." })));
  v.tray.hidden = false;
  yes.focus();
}
/**
 * Starts the sandbox. accept is the hash of what the folder's sandbox file asks for, once the user
 * accepted it; confirmHost is the token of the warning the user just confirmed for an agent on
 * this computer. Neither is kept: a refused or later start asks again.
 */
async function startSandbox(v, request, accept, confirmHost) {
  if (v.busy) return;
  const body = Object.assign({}, request);
  if (accept) body.accept = accept;
  if (confirmHost) body.confirm_host = confirmHost;
  v.busy = true;
  showProblem(v, "");
  syncStart(v);
  let made = null;
  let ask = null; // what the daemon wants confirmed before an agent runs on this computer
  try {
    made = await api("POST", "/api/v1/sandboxes", body);
    if (request.path) rememberFolder(request.path);
  } catch (error) {
    if (error.status !== 401 && !v.closed) {
      const acceptance = error.detail ? error.detail.acceptance : null;
      const host = obj(obj(error.detail).host);
      if (error.code === "acceptance_required" && acceptance && typeof acceptance === "object") showAcceptance(v, request, acceptance, error.message);
      else if (request.driver === "host" && error.code === "host_confirmation_required" && str(host.token) && !confirmHost) ask = host;
      else if (request.driver === "host" && error.code === "host_agents_off") {
        showProblem(v, "Agents on this computer are switched off. Turn them on in Settings, or start this one in a sandbox.");
        // The seal menu stops offering it once the page knows.
        api("GET", "/api/version").then((data) => { app.version = data; if (!v.closed) syncStart(v); }, () => {});
      } else if (request.network && error.status === 400 && /unknown field "network"/.test(str(error.message))) showProblem(v, "This daemon is older than the web app and cannot start a sandbox with a seal you chose. Start it sealed and change the seal in its sidebar, or move the daemon to this version: groundstop stop, then groundstop start.");
      else showProblem(v, error.message);
    } else if (error.status !== 401) toast(error.message, "error");
  }
  v.busy = false;
  if (app.signedOut) return;
  if (!v.closed) syncStart(v);
  if (ask) {
    // Every start of an agent on this computer asks, with the daemon's warning and the folder.
    // On yes, the same request goes again with the token, once; on no, nothing was made.
    if ((await confirmHostRun(ask)) && !v.closed && app.view === v && !app.signedOut) startSandbox(v, request, accept, str(ask.token));
    else if (!v.closed) v.task.focus();
    return;
  }
  if (made && isSandbox(made)) {
    store.set("groundstop-draft-new", null);
    if (v.first) {
      sendFirst(made.id, v.first);
      v.first = null;
      v.images = [];
      renderStartImages(v);
    }
    if (!v.closed) { v.task.value = ""; grow(v.task, 260); }
    if (app.view === v) { go("/sandboxes/" + made.id); return; }
  }
  tickNow();
}

// ---------- charts ----------
/**
 * A small chart: history in a quiet tone, the latest mark in Ion. values may hold nulls (no
 * sample). kind is "line" or "bars". Hovering reads a sample out through onHover(index).
 */
function spark(values, kind, onHover) {
  const W = 240, H = 32;
  const n = Math.max(values.length, 2);
  const max = Math.max(1e-9, ...values.map((value) => (value == null ? 0 : value)));
  const step = W / n;
  const svg = s("svg", { class: "spark-svg", viewBox: "0 0 " + W + " " + H, preserveAspectRatio: "none", "aria-hidden": "true" });
  svg.append(s("line", { class: "base", x1: 0, y1: H - 0.5, x2: W, y2: H - 0.5 }));
  let last = -1;
  values.forEach((value, index) => { if (value != null && value > 0) last = index; });
  if (kind === "bars") {
    values.forEach((value, index) => {
      if (!value) return;
      const height = Math.max(1.5, (value / max) * (H - 3));
      svg.append(s("rect", { class: index === last ? "now" : "hist", x: (index * step + 0.4).toFixed(1), y: (H - height).toFixed(1), width: Math.max(1, step - 0.8).toFixed(1), height: height.toFixed(1), rx: 0.8 }));
    });
  } else {
    let d = "", pen = false, area = "", startX = 0, lastX = 0;
    values.forEach((value, index) => {
      if (value == null) { if (pen && area) area += "L" + lastX + " " + H + "Z"; pen = false; return; }
      const x = (index * step + step / 2).toFixed(1), y = (H - 3 - (value / max) * (H - 8)).toFixed(1);
      if (!pen) { startX = x; area += "M" + x + " " + H + "L" + x + " " + y; } else area += "L" + x + " " + y;
      d += (pen ? "L" : "M") + x + " " + y;
      pen = true;
      lastX = x;
    });
    if (pen && area) area += "L" + lastX + " " + H + "Z";
    if (area) svg.append(s("path", { class: "area", d: area }));
    if (d) svg.append(s("path", { class: "line", d: d }));
    if (last >= 0 && values[last] != null) svg.append(s("circle", { class: "dot", cx: (last * step + step / 2).toFixed(1), cy: (H - 3 - (values[last] / max) * (H - 8)).toFixed(1), r: 2.6 }));
    void startX;
  }
  const cross = s("line", { class: "cross", x1: 0, y1: 0, x2: 0, y2: H, visibility: "hidden" });
  svg.append(cross);
  const holder = h("div", { class: "spark" }, svg);
  if (onHover) {
    holder.addEventListener("mousemove", (event) => {
      const box = svg.getBoundingClientRect();
      if (!box.width) return;
      const index = Math.min(values.length - 1, Math.max(0, Math.floor(((event.clientX - box.left) / box.width) * values.length)));
      const x = ((index + 0.5) * step).toFixed(1);
      cross.setAttribute("x1", x); cross.setAttribute("x2", x); cross.setAttribute("visibility", "visible");
      onHover(index);
    });
    holder.addEventListener("mouseleave", () => { cross.setAttribute("visibility", "hidden"); onHover(-1); });
  }
  return holder;
}
/** Per-sample increases of a counter (null where there is no earlier sample or it went down). */
function deltas(samples, read) {
  return samples.map((sample, index) => {
    if (!index) return null;
    const a = read(samples[index - 1]), b = read(sample);
    return a == null || b == null || b < a ? null : b - a;
  });
}
const SPARK_POINTS = 90;

// ---------- drawing the overview ----------
function overviewTotals() {
  const o = app.overview;
  if (o) return obj(o.totals);
  // without the overview route: what the sandboxes list says
  const t = { requests_reached: 0, requests_blocked: 0, model_calls: 0, input_tokens: 0, output_tokens: 0, cached_tokens: 0, turns: 0, tool_calls: 0, changes_pending: 0, changes_held: 0, approvals_waiting: 0 };
  for (const sb of app.sandboxes) {
    const n = obj(sb.network), u = obj(sb.usage), c = obj(sb.changes);
    t.requests_reached += int(n.reached); t.requests_blocked += int(n.blocked); t.model_calls += int(n.model_calls);
    t.input_tokens += int(u.input_tokens); t.output_tokens += int(u.output_tokens); t.cached_tokens += int(u.cached_tokens);
    t.turns += int(u.turns); t.tool_calls += int(u.tool_calls);
    t.changes_pending += int(c.pending) || int(sb.pending_changes); t.changes_held += int(c.held);
    t.approvals_waiting += approvalsOf(sb).length;
  }
  return t;
}
function renderOverview(v) {
  const version = app.version;
  const o = app.overview;
  const list = app.sandboxes;
  const totals = overviewTotals();
  const working = list.filter((sb) => alive(sb) && (sb.state === "working" || sb.state === "starting")).length;
  const waiting = list.filter(needsYou);
  const running = list.filter(alive).length;
  setText(v.lede, !app.loaded ? (app.listError ? "The daemon is not answering. Trying again…" : "Looking around…")
    : !list.length ? "No sandboxes yet. Start one with New sandbox."
    : [plural(list.length, "sandbox", "sandboxes"), running + " running", working ? working + " working" : "", waiting.length ? waiting.length + " waiting for you" : "", int(totals.changes_pending) ? plural(int(totals.changes_pending), "change") + " to review" : ""].filter(Boolean).join(" · "));

  // what the user must know first
  const notes = [];
  const add = (tone, text) => { if (text && !notes.some((note) => note[1] === text)) notes.push([tone, text]); };
  if (app.listError && !app.loaded) add("crit", "The daemon is not answering: " + app.listError);
  if (version && !version.driver) add("crit", "This daemon has no sandbox driver, so it cannot start sandboxes.");
  for (const text of arr(version && version.warnings)) add("warn", clip(str(text), 600));
  for (const text of arr(o && o.daemon && o.daemon.warnings)) add("warn", clip(str(text), 600));
  if (changed(v.shown, "warn", notes)) v.warn.replaceChildren(...notes.map((note) => alertBox(note[0], note[1])));

  renderQueue(v, waiting);
  renderBand(v, totals);
  renderFleet(v);
  renderFeed(v);
  renderDoctorNote(v);
  const facts = [];
  if (o && o.daemon) {
    const d = obj(o.daemon);
    facts.push("Daemon " + clip(str(d.version), 40), d.driver ? "driver " + clip(str(d.driver), 40) : "no driver", d.isolation ? "isolation " + clip(str(d.isolation), 20) : "", num(d.uptime_seconds) != null ? "up " + dur(d.uptime_seconds * 1000) : "");
  } else if (version) {
    facts.push("Daemon " + str(version.daemon), version.driver ? "driver " + str(version.driver) : "no driver", version.isolation ? "isolation " + str(version.isolation) : "");
  }
  setText(v.foot, facts.filter(Boolean).join(" · "));
}
function renderQueue(v, waiting) {
  const rows = [];
  for (const sb of waiting) {
    const asks = approvalsOf(sb);
    if (!asks.length) rows.push([sb.id, "", "", ""]);
    for (const ask of asks.slice(0, 3)) rows.push([sb.id, str(ask.id), clip(str(ask.prompt), 600), str(ask.asked)]);
  }
  if (!changed(v.shown, "queue", [rows, str(v.answering)])) return;
  v.queue.replaceChildren(...rows.slice(0, 12).map((row) => {
    const sb = app.byId.get(row[0]);
    if (!sb) return null;
    const open = h("a", { class: "btn sm ghost", href: "/sandboxes/" + sb.id, text: "Open" });
    if (!row[1]) {
      return h("div", { class: "qcard" }, seal(netMode(sb), "waiting", 20), h("div", null, h("b", { text: sandboxName(sb) }), h("span", { class: "soft", text: " is waiting for you" })), h("div", { class: "acts" }, open));
    }
    const yes = h("button", { class: "btn sm primary", type: "button", text: "Approve", disabled: v.answering === row[1] });
    const no = h("button", { class: "btn sm", type: "button", text: "Deny", disabled: v.answering === row[1] });
    const answerIt = async (approve) => {
      v.answering = row[1];
      v.shown.queue = null;
      renderQueue(v, app.sandboxes.filter(needsYou));
      try { await api("POST", sbPath(sb.id, "approvals/" + encodeURIComponent(row[1])), { approve: approve }); }
      catch (error) { if (error.status === 404) toast("That question no longer waits."); else fail(error); }
      v.answering = "";
      v.shown.queue = null;
      tickNow();
    };
    yes.addEventListener("click", () => answerIt(true));
    no.addEventListener("click", () => answerIt(false));
    return h("div", { class: "qcard" }, seal(netMode(sb), "waiting", 20),
      h("div", null, h("b", { text: sandboxName(sb) }), h("span", { class: "soft", text: " asks" }), row[3] ? h("span", { class: "dim small" }, " · ", rel(row[3])) : null),
      h("div", { class: "acts" }, open, no, yes),
      h("code", { text: row[2] || "(no words given)" }));
  }));
}
/** One tile of the band: a label, a big number, a line under it, and maybe a chart. */
function tile(label, big, small, sub, chart, name) {
  return h("div", { class: "cell" }, h("span", { class: "micro", text: label }),
    h("div", { class: "big" }, big, small ? h("small", { text: small }) : null), h("div", { class: "sub", "data-sub": name || null, text: sub }), chart || null);
}
function renderBand(v, totals) {
  const o = app.overview;
  const samples = app.samples.slice(-SPARK_POINTS);
  const providers = app.providers;
  // The model a new sandbox will use: the one that runs, the default among several or none running.
  const up = (p) => p.state === "ready" || p.state === "external";
  const pick = providers.find((p) => up(p) && p.default === true) || providers.find(up) || providers.find((p) => p.state === "starting") || providers.find((p) => p.default === true) || providers.find((p) => p.installed === true) || providers[0] || null;
  const metrics = pick ? obj(pick.metrics) : {};
  const hover = {};
  const key = [samples.length ? samples[samples.length - 1].t : 0, totals, pick ? [pick.name, pick.state, str(pick.model), metrics] : null, o ? [o.host, o.sandboxes] : null, app.providerBusy];
  if (!changed(v.shown, "band", key)) return;
  const sampleAt = (index) => samples[index] || null;
  // Hovering a chart reads a sample out in the line above it; nothing else is drawn again.
  const readout = (name, index, text) => {
    const sub = v.band.querySelector('[data-sub="' + name + '"]');
    if (!sub) return;
    if (!sub.dataset.rest) sub.dataset.rest = sub.textContent;
    setText(sub, index >= 0 ? text(index) : sub.dataset.rest);
  };
  const cells = [];

  // the model
  {
    const tone = !pick ? "" : pick.state === "ready" || pick.state === "external" ? "ok" : pick.state === "starting" ? "busy" : pick.state === "remote" ? "ok" : "off";
    const speed = serverSpeed(pick);
    const live = pick && (pick.state === "ready" || pick.state === "external");
    const series = samples.map((sample) => sample.tps);
    const label = pick ? clip(str(pick.label) || str(pick.model) || pick.name, 60) : "No provider";
    const action = pick && Array.isArray(pick.command) && pick.command.length && (pick.state === "stopped" || pick.state === "ready" || pick.state === "starting")
      ? h("button", { class: "btn sm" + (pick.state === "stopped" ? " primary" : ""), type: "button", disabled: Boolean(app.providerBusy[pick.name]), text: pick.state === "stopped" ? "Start" : "Stop", on: { click: () => providerAction(pick.name, pick.state === "stopped" ? "start" : "stop") } })
      : null;
    const speeds = live && (speed.gen != null || speed.read != null)
      ? h("div", { class: "speeds", title: speed.recent ? "Over the latest stretch the server worked" : "The server's averages since it started" },
        h("span", null, h("b", { class: "num", text: speed.gen == null ? "–" : Math.round(speed.gen) }), h("small", { text: " tok/s writing" })),
        h("span", null, h("b", { class: "num", text: speed.read == null ? "–" : compact(Math.round(speed.read)) }), h("small", { text: " tok/s reading" })),
        speed.recent ? null : h("small", { class: "dim", text: "average" }))
      : null;
    cells.push(h("div", { class: "cell model" }, h("span", { class: "micro", text: "Model" }),
      h("div", { class: "mname" }, h("span", { class: "light " + tone }), h("span", { text: label })),
      speeds,
      h("div", { class: "sub", "data-sub": "tps", text: hover.tps || (pick ? clip(pick.name, 40) + " · " + providerState(pick) : "none configured") }),
      series.some((value) => value != null) ? spark(series, "line", (i) => readout("tps", i, (j) => clock(sampleAt(j).t) + " · " + (series[j] == null ? "idle" : Math.round(series[j]) + " tok/s writing" + (samples[j].pps != null ? ", " + Math.round(samples[j].pps) + " reading" : "")))) : h("div", { class: "spark empty" }),
      h("div", { class: "row tight" }, action, h("button", { class: "btn sm ghost", type: "button", text: "Models", on: { click: () => openModels() } }),
        num(metrics.requests_processing) ? h("span", { class: "dim small", text: metrics.requests_processing + " running" + (num(metrics.requests_deferred) ? ", " + metrics.requests_deferred + " waiting" : "") }) : null)));
  }
  // tokens
  {
    const out = deltas(samples, (sample) => sample.out);
    cells.push(tile("Tokens out", compact(totals.output_tokens), "", hover.out || compact(totals.input_tokens) + " in · " + compact(totals.cached_tokens) + " cached",
      out.some(Boolean) ? spark(out, "bars", (i) => readout("out", i, (j) => clock(sampleAt(j).t) + " · " + fmtInt(out[j] || 0) + " tokens")) : h("div", { class: "spark empty" }), "out"));
  }
  // model calls
  {
    const calls = deltas(samples, (sample) => sample.calls);
    cells.push(tile("Model calls", compact(totals.model_calls), "", hover.calls || fmtInt(totals.turns) + " turns · " + fmtInt(totals.tool_calls) + " tool calls",
      calls.some(Boolean) ? spark(calls, "bars", (i) => readout("calls", i, (j) => clock(sampleAt(j).t) + " · " + plural(calls[j] || 0, "call"))) : h("div", { class: "spark empty" }), "calls"));
  }
  // the network
  {
    const blocked = deltas(samples, (sample) => sample.blocked);
    cells.push(tile("Blocked at the seal", compact(totals.requests_blocked), "", hover.blocked || compact(totals.requests_reached) + " reached outside the model",
      blocked.some(Boolean) ? spark(blocked, "bars", (i) => readout("blocked", i, (j) => clock(sampleAt(j).t) + " · " + plural(blocked[j] || 0, "request") + " blocked")) : h("div", { class: "spark empty" }), "blocked"));
  }
  // waiting for the user
  {
    const big = int(totals.changes_pending);
    cells.push(tile("Waiting for you", fmtInt(int(totals.approvals_waiting)), int(totals.approvals_waiting) === 1 ? "question" : "questions",
      plural(big, "change") + " to review" + (int(totals.changes_held) ? " · " + int(totals.changes_held) + " held" : ""), null));
  }
  // the host
  if (o && o.host) {
    const host = obj(o.host);
    const mem = num(host.memory_bytes), avail = num(host.memory_available_bytes), free = num(host.disk_free_bytes), total = num(host.disk_total_bytes);
    const used = mem && avail != null ? 1 - avail / mem : null;
    const memSeries = samples.map((sample) => sample.memUsed);
    cells.push(h("div", { class: "cell" }, h("span", { class: "micro", text: "This computer" }),
      h("div", { class: "hostline2" }, h("span", { class: "k", text: "Memory" }), used != null ? meter(used, used > 0.9 ? "crit" : used > 0.75 ? "warn" : "") : h("span"), h("span", { class: "v", title: mem ? (avail != null ? bytes(mem - avail) + " of " : "") + bytes(mem) + " in use" : "", text: mem ? (avail != null ? usedOf(mem - avail, mem) : bytes(mem)) : "–" })),
      h("div", { class: "hostline2" }, h("span", { class: "k", text: "Disk" }), total ? meter(1 - (free || 0) / total, free != null && free / total < 0.08 ? "crit" : free != null && free / total < 0.2 ? "warn" : "") : h("span"), h("span", { class: "v", text: free != null ? bytes(free) + " free" : "–" })),
      h("div", { class: "sub", "data-sub": "mem", text: hover.mem || [str(host.os), str(host.arch), host.cpus ? host.cpus + " CPUs" : ""].filter(Boolean).join(" · ") }),
      memSeries.some((value) => value != null) ? spark(memSeries, "line", (i) => readout("mem", i, (j) => clock(sampleAt(j).t) + " · " + (memSeries[j] == null ? "–" : Math.round(memSeries[j] * 100) + "% of memory in use"))) : null));
  }
  v.band.replaceChildren(...cells);
  v.band.classList.toggle("with-host", Boolean(o && o.host));
}
function renderFleet(v) {
  const list = app.sandboxes;
  const rows = list.map((sb) => [sb.id, str(sb.name), str(sb.state), str(sb.state_source), str(sb.machine), netMode(sb), str(sb.driver), str(sb.project), doing(sb), contextPercent(sb.usage), int(obj(sb.usage).output_tokens), int(obj(sb.changes).pending) || int(sb.pending_changes), approvalsOf(sb).length, str(sb.created), app.unread.has(sb.id)]);
  if (!changed(v.shown, "fleet", [app.loaded, rows, Math.floor(Date.now() / 60000)])) return;
  setText(v.fleetCount, app.loaded ? plural(list.length, "sandbox", "sandboxes") : "");
  if (!list.length) {
    v.fleet.replaceChildren(app.loaded ? h("div", { class: "nothing" }, "No sandboxes yet. ", h("a", { href: "/new", text: "Start one" }), ".") : h("div", { class: "nothing", text: "Loading…" }));
    return;
  }
  const order = { waiting: 0, working: 1, starting: 1, idle: 2, failed: 3, stopped: 4 };
  const sorted = list.slice().sort((a, b) => (needsYou(b) - needsYou(a)) || ((order[a.state] == null ? 5 : order[a.state]) - (order[b.state] == null ? 5 : order[b.state])) || str(b.created).localeCompare(str(a.created)));
  const head = h("div", { class: "frow head micro" }, h("span"), h("span", { text: "Sandbox" }), h("span", { text: "Doing" }), h("span", { text: "Context" }), h("span", { text: "Out" }), h("span", { text: "Waiting" }), h("span", { text: "Age" }));
  v.fleet.replaceChildren(head, ...sorted.slice(0, 300).map((sb) => {
    const pct = contextPercent(sb.usage);
    const act = doing(sb);
    const pending = int(obj(sb.changes).pending) || int(sb.pending_changes);
    const asks = approvalsOf(sb).length;
    return h("a", { class: "frow" + (needsYou(sb) ? " need" : ""), href: "/sandboxes/" + sb.id, title: stateText(sb) + (isHostAgent(sb) ? " · " + HOST_MARK : "") },
      seal(netMode(sb), sb.state),
      h("span", { class: "who" }, h("div", { class: "nm" }, sandboxName(sb), app.unread.has(sb.id) ? h("span", { class: "udot", title: "Something new" }) : null), h("div", { class: "tk", text: clip(str(sb.project), 300) || sb.id })),
      h("span", { class: "act" + (sb.state === "failed" ? " bad" : ""), text: clip(act, 200) || stateText(sb) + (alive(sb) ? "" : "") }),
      h("span", { class: "num ctx" }, pct == null ? "–" : [ring(pct, 14), Math.round(pct) + "%"]),
      h("span", { class: "num", text: compact(obj(sb.usage).output_tokens) }),
      h("span", { class: "num" + (asks ? " warn" : "") , text: [asks ? asks + " ask" : "", pending ? pending + " files" : ""].filter(Boolean).join(" · ") || "–" }),
      h("span", { class: "num", text: ago(sb.created) || "–" }));
  }));
}
const FEED_ICON = { "user.message": "up", "agent.message": "spark", "agent.tool": "term", "agent.tool.result": "check", "agent.approval": "shield", "approval.answered": "check", "net.decision": "block", "sandbox.state": "dot", "workspace.changeset": "sync", "workspace.applied": "check", "agent.turn": "clock", "agent.compaction": "fold", "policy.changed": "globe", "limit.hit": "warn" };
function renderFeed(v) {
  const o = app.overview;
  if (!o) {
    if (changed(v.shown, "feed", has("overview") ? "loading" : "none")) {
      v.feed.replaceChildren(h("div", { class: "nothing", text: has("overview") ? "Loading…" : "The activity across sandboxes shows here once the daemon offers it." }));
      setText(v.feedCount, "");
    }
    return;
  }
  const items = arr(o.activity).filter((entry) => entry && typeof entry === "object").slice(0, 50);
  if (!changed(v.shown, "feed", [items, Math.floor(Date.now() / 30000)])) return;
  setText(v.feedCount, items.length ? "latest " + items.length : "");
  if (!items.length) { v.feed.replaceChildren(h("div", { class: "nothing", text: "Nothing has happened yet." })); return; }
  v.feed.replaceChildren(...items.map((entry) => {
    const type = str(entry.type);
    const id = SANDBOX_ID.test(str(entry.sandbox)) ? str(entry.sandbox) : "";
    const tone = type === "limit.hit" || (type === "sandbox.state" && /fail/i.test(str(entry.text))) ? " l-warn" : type === "net.decision" ? (entry.decision === "allow" ? "" : " l-net") : type.startsWith("agent.") ? " l-agent" : "";
    const who = clip(oneLine(str(entry.name)), 60) || id;
    const line = h("span", { class: "tx" }, who ? h("span", { class: "who", text: who }) : null, who ? " " : null,
      h("span", { text: clip(oneLine(str(entry.text)), 300) }),
      entry.guest_text ? h("span", { class: "gt", text: " " + clip(oneLine(str(entry.guest_text)), 200) }) : null);
    const row = id ? h("a", { class: "lrow" + tone, href: "/sandboxes/" + id }) : h("div", { class: "lrow" + tone });
    const allowed = type === "net.decision" && entry.decision === "allow";
    row.append(icon(allowed ? "globe" : own(FEED_ICON, type) ? FEED_ICON[type] : "dot"), line, h("time", { text: ago(entry.t), title: dateTime(entry.t) }));
    return row;
  }));
}
function renderDoctorNote(v) {
  const d = app.doctor;
  const bad = d ? arr(d.checks).filter((check) => check && check.ok === false) : [];
  const left = d ? arr(d.leftovers) : [];
  if (!changed(v.shown, "doctor", [bad.length, left.length])) return;
  if (!bad.length && !left.length) { v.doctor.replaceChildren(); return; }
  const words = [bad.length ? plural(bad.length, "check") + " need attention" : "", left.length ? plural(left.length, "leftover") + " to clean up" : ""].filter(Boolean).join(" · ");
  v.doctor.replaceChildren(h("a", { class: "doctor-note", href: "/settings" }, icon(bad.length ? "warn" : "info"), h("span", { text: words }), h("span", { class: "dim", text: "Settings" })));
}
