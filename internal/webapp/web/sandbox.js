"use strict";
// One sandbox: its conversation from the event log and the live stream, the composer with images,
// the approvals dock, and the header. The details rail is in rail.js.

const MAX_ITEMS = 1500; // conversation items kept on the page
const EVENT_CHUNK = 250; // events drawn per slice while a long log is read
const MAX_STEP_REQS = 60; // requests listed on one step
const MAX_PRE = 20000;
const MAX_IMAGES = 8;
const MAX_IMAGE_BYTES = 5 * 1024 * 1024;
const IMAGE_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const IMAGE_EXT = /\.(png|jpe?g|gif|webp)$/i;
const EVENT_TYPES = ["sandbox.state", "user.message", "agent.message", "agent.thinking", "agent.tool", "agent.tool.result", "agent.approval",
  "approval.answered", "agent.turn", "agent.compaction", "agent.told", "agent.settings", "net.decision", "policy.changed",
  "workspace.changeset", "workspace.applied", "workspace.discarded", "limit.hit"];
const PKG = /(?:^|[;&|(]\s*|\bsudo\s+|\bthen\s+)(apk\s+add|apt(?:-get)?\s+install|pip3?\s+install|python3?\s+-m\s+pip\s+install|uv\s+(?:pip\s+install|add)|npm\s+(?:install|i|add|ci)|pnpm\s+(?:add|install|i)|yarn\s+(?:add|install)|cargo\s+(?:add|install|fetch)|go\s+(?:get|install|mod\s+download)|gem\s+install|bundle\s+install|poetry\s+(?:add|install)|conda\s+install|brew\s+install)\b([^;&|\n]*)/;

const stepData = new WeakMap(); // a step's <details> -> what it shows when opened
const scrollMemory = new Map(); // sandbox id -> {top, stick}, for this visit to the page
const railTabs = new Map(); // sandbox id -> the rail's tab

const clipLong = (text) => (text.length <= MAX_PRE ? text : text.slice(0, MAX_PRE) + "\n… (" + fmtInt(text.length - MAX_PRE) + " more characters not shown)");
const thoughtFor = (ms) => { const v = num(ms); return v == null ? "a while" : v < 1500 ? "a moment" : dur(v); };

function openSandbox(id) {
  const v = {
    kind: "sandbox", id: id, shown: {}, closed: false, missing: false, error: "", busy: "", sending: false,
    sb: app.byId.get(id) || null,
    es: null, retry: null, lastSeq: 0, offline: false, settled: false, queue: [], flushing: false, replaying: true,
    items: null, count: 0, talk: 0, group: null, lastStep: null, burst: null, openTools: [], asks: new Map(),
    liveAgent: "", tailKey: "", workingSince: 0,
    stick: true, unseen: false, lastTop: 0, scrollQueued: false,
    live: { es: null, usage: null, text: "", thinking: "", thinkTokens: 0, activity: "", thinkSince: 0, opened: false, failures: 0, timer: null, retry: null, textNode: null, lastLen: -1 },
    attach: [], sentImages: app.firstImages.has(id) ? [app.firstImages.get(id)] : [],
    changes: null, changesKey: "", changesLoading: false, changesetSteps: new Map(), opened: new Set(), release: new Set(), applyResult: null,
    netInfo: null, netKey: "", netLoading: false, netAt: 0,
    log: { outcome: "", host: "", model: false, before: null, stack: [], data: null, loading: false, key: "", total: 0 },
    netModel: 0, rail: railTabs.get(id) || store.get("groundstop-rail-tab") || "seal",
    search: { open: false, term: "", hits: [], at: -1 },
  };

  // header
  v.sealSlot = h("span", { class: "slot" });
  v.name = h("h1", { text: v.sb ? sandboxName(v.sb) : id });
  v.state = h("span", { class: "st" });
  v.capNet = h("button", { class: "capsule", type: "button", title: "The seal: what this sandbox can reach, and every request it made" });
  v.capFiles = h("button", { class: "capsule", type: "button", title: "Changes the agent made, waiting for you" });
  v.capCtx = h("button", { class: "capsule", type: "button", title: "How full the agent's context is" });
  v.searchBtn = h("button", { class: "icon", type: "button", "aria-label": "Search the conversation", title: "Search the conversation (F)" }, icon("search"));
  v.moreBtn = h("button", { class: "icon", type: "button", "aria-label": "More actions", "aria-haspopup": "menu", title: "More" }, icon("more"));
  const railToggle = h("button", { class: "icon", type: "button", "aria-label": "Show or hide details", title: "Details (.)" }, icon("side", "flip"));
  const bar = h("header", { class: "bar" },
    h("button", { class: "icon side-toggle", type: "button", "aria-label": "Show sandboxes", "data-side": true }, icon("side")),
    h("div", { class: "title" }, v.sealSlot, h("div", { class: "tt" }, v.name, v.state)),
    h("div", { class: "caps" }, v.capNet, v.capFiles, v.capCtx, v.searchBtn, v.moreBtn, railToggle));

  // search
  v.findInput = h("input", { type: "text", placeholder: "Search this conversation", "aria-label": "Search this conversation", autocomplete: "off", spellcheck: "false" });
  v.findCount = h("span", { class: "dim small mono" });
  const findPrev = h("button", { class: "icon", type: "button", "aria-label": "Previous match" }, icon("up"));
  const findNext = h("button", { class: "icon", type: "button", "aria-label": "Next match" }, icon("down"));
  const findClose = h("button", { class: "icon", type: "button", "aria-label": "Close search" }, icon("x"));
  v.findBar = h("div", { class: "findbar", hidden: true }, icon("search"), v.findInput, v.findCount, findPrev, findNext, findClose);

  v.warn = h("div", { class: "alerts" });
  v.notices = h("div", { class: "notices", hidden: true }, v.warn);
  // An agent on this computer is not in a sandbox. That stays in view under the header for as
  // long as the page shows it, whatever else scrolls.
  v.hostBanner = h("div", { class: "onhost", role: "note", hidden: true });

  // conversation
  v.cut = h("div", { class: "rule", hidden: true }, h("span", { text: "Earlier activity is not shown on this page" }));
  v.loading = h("div", { class: "loading-note", text: "Reading the conversation…" });
  v.items = h("div", { class: "items" });
  v.liveThink = h("div", { class: "steps live-steps" });
  v.liveText = h("div", { class: "live-text" });
  v.tail = h("div", { class: "tail" });
  v.jump = h("button", { class: "btn sm jump", type: "button", hidden: true }, icon("down"), "New activity below");
  v.thread = h("div", { class: "thread", tabindex: "0", "aria-label": "Conversation", role: "log" },
    h("div", { class: "col" }, v.cut, v.loading, v.items, v.liveThink, v.liveText, v.tail, v.jump));

  // composer
  v.dock = h("div", { class: "askdock", hidden: true, tabindex: "-1", role: "region", "aria-label": "The agent asks" });
  v.tray = h("div", { class: "attach-tray", hidden: true });
  v.input = h("textarea", { rows: "1", "aria-label": "Message", placeholder: "Loading…", disabled: true });
  v.fileInput = h("input", { type: "file", accept: IMAGE_TYPES.join(","), multiple: true, hidden: true, tabindex: "-1" });
  v.attachBtn = h("button", { class: "ctl", type: "button", "aria-label": "Attach images", title: "Attach images (or paste, or drop them here)" }, icon("clip"));
  v.thinkBtn = h("button", { class: "ctl", type: "button", "aria-haspopup": "menu", title: "How long the agent thinks before it acts" });
  v.apprBtn = h("button", { class: "ctl", type: "button", "aria-haspopup": "menu", title: "Whether what the agent asks waits for you" });
  v.hint = h("span", { class: "chint", "aria-live": "polite" });
  v.ctxBtn = h("button", { class: "ctl ctx", type: "button", title: "Context used" });
  v.send = h("button", { class: "sendbtn", type: "button", "aria-label": "Send", title: "Send (Enter)", disabled: true }, icon("up"));
  v.composer = h("div", { class: "composer" }, v.tray, v.input, v.fileInput,
    h("div", { class: "ctools" }, v.attachBtn, v.thinkBtn, v.apprBtn, h("span", { class: "spacer" }), v.hint, v.ctxBtn, v.send));
  v.offText = h("div", { class: "offtext" });
  v.start = h("button", { class: "btn primary", type: "button" }, icon("power"), "Start");
  v.remove = h("button", { class: "btn danger", type: "button" }, icon("trash"), "Remove");
  v.off = h("div", { class: "composer offcard", hidden: true }, v.offText, h("div", { class: "row" }, v.start, v.remove));
  v.drop = h("div", { class: "dropzone", hidden: true }, h("div", null, icon("image"), h("span", { text: "Drop images to attach them" })));

  v.amain = h("div", { class: "amain" }, bar, v.hostBanner, v.findBar, v.notices, v.thread, h("div", { class: "cwrap" }, v.dock, v.composer, v.off), v.drop);
  v.rail = buildRail(v);
  v.root = h("section", { class: "view" }, v.amain, v.rail);

  // behaviour
  v.thread.addEventListener("scroll", () => {
    const top = v.thread.scrollTop;
    const near = v.thread.scrollHeight - top - v.thread.clientHeight < 120;
    if (top + 2 < v.lastTop) v.stick = near; else if (near) v.stick = true;
    v.lastTop = top;
    if (v.stick) { v.unseen = false; v.jump.hidden = true; }
  }, { passive: true });
  v.jump.addEventListener("click", () => { v.stick = true; scheduleScroll(v); });
  v.input.value = store.get("groundstop-draft-" + id) || "";
  let draftTimer = null;
  v.input.addEventListener("input", () => {
    grow(v.input);
    syncComposer(v);
    clearTimeout(draftTimer);
    draftTimer = setTimeout(() => store.set("groundstop-draft-" + id, v.input.value.slice(0, 20000)), 400);
  });
  onEnter(v.input, () => submit(v));
  v.input.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && v.sb && v.sb.state === "working" && !v.input.value) { event.preventDefault(); abortTurn(v); }
  });
  v.input.addEventListener("paste", (event) => {
    const files = event.clipboardData ? Array.from(event.clipboardData.files || []) : [];
    const images = files.filter((file) => /^image\//.test(file.type));
    if (images.length) { event.preventDefault(); addImages(v, images); }
  });
  v.send.addEventListener("click", () => submit(v));
  v.attachBtn.addEventListener("click", () => v.fileInput.click());
  v.fileInput.addEventListener("change", () => { addImages(v, Array.from(v.fileInput.files || [])); v.fileInput.value = ""; });
  v.thinkBtn.addEventListener("click", () => thinkMenu(v, v.thinkBtn));
  v.apprBtn.addEventListener("click", () => approvalMenu(v, v.apprBtn));
  v.ctxBtn.addEventListener("click", () => showRail(v, "agent"));
  v.capNet.addEventListener("click", () => showRail(v, "seal", true));
  v.capFiles.addEventListener("click", () => showRail(v, "files", true));
  v.capCtx.addEventListener("click", () => showRail(v, "agent", true));
  v.searchBtn.addEventListener("click", () => openSearch(v));
  v.name.addEventListener("dblclick", () => renameSandbox(v));
  v.moreBtn.addEventListener("click", () => moreMenu(v));
  railToggle.addEventListener("click", () => toggleRail());
  v.start.addEventListener("click", () => sandboxAction(v, "start"));
  v.remove.addEventListener("click", () => sandboxAction(v, "remove"));
  v.findInput.addEventListener("input", () => runSearch(v));
  v.findInput.addEventListener("keydown", (event) => {
    if (event.key === "Enter") { event.preventDefault(); stepSearch(v, event.shiftKey ? -1 : 1); }
    else if (event.key === "Escape") { event.preventDefault(); closeSearch(v); }
  });
  findPrev.addEventListener("click", () => stepSearch(v, -1));
  findNext.addEventListener("click", () => stepSearch(v, 1));
  findClose.addEventListener("click", () => closeSearch(v));
  // An answer to the agent is a click on Approve or Deny (or Enter on the focused button). Esc is
  // what closes things everywhere else on the page, so it never answers a question.
  let dragDepth = 0;
  const hasFiles = (event) => event.dataTransfer && Array.from(event.dataTransfer.types || []).includes("Files");
  v.amain.addEventListener("dragenter", (event) => { if (!hasFiles(event) || !canTalk(v)) return; dragDepth++; v.drop.hidden = false; });
  v.amain.addEventListener("dragleave", () => { dragDepth = Math.max(0, dragDepth - 1); if (!dragDepth) v.drop.hidden = true; });
  v.amain.addEventListener("dragover", (event) => { if (hasFiles(event)) event.preventDefault(); });
  v.amain.addEventListener("drop", (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    dragDepth = 0;
    v.drop.hidden = true;
    if (canTalk(v)) addImages(v, Array.from(event.dataTransfer.files || []));
  });
  v.items.addEventListener("click", (event) => onThreadClick(v, event));
  v.liveText.addEventListener("click", (event) => onThreadClick(v, event));

  $("stage").replaceChildren(v.root);
  grow(v.input);
  connect(v);
  return v;
}

function closeSandbox(v) {
  v.closed = true;
  if (v.es) v.es.close();
  v.es = null;
  if (v.retry) clearTimeout(v.retry);
  v.retry = null;
  closeLive(v);
  for (const entry of v.attach) URL.revokeObjectURL(entry.url);
  for (const entry of v.sentImages) for (const url of entry.urls) URL.revokeObjectURL(url);
  if (!v.missing) {
    store.set("groundstop-draft-" + v.id, v.input.value.slice(0, 20000));
    scrollMemory.set(v.id, { top: v.thread.scrollTop, stick: v.stick });
  }
  railTabs.set(v.id, v.rail.tab);
}
function markMissing(v) {
  v.missing = true;
  if (v.es) v.es.close();
  v.es = null;
  if (v.retry) clearTimeout(v.retry);
  v.retry = null;
  closeLive(v);
}

// ---------- the event log ----------
/** The event stream: the whole log first, then whatever happens. The browser reconnects by itself. */
function connect(v) {
  if (v.closed || v.missing || app.signedOut || typeof EventSource !== "function") return;
  let es;
  try { es = new EventSource(sbPath(v.id, "events?after=" + v.lastSeq + "&follow=true")); } catch (error) { return; }
  v.es = es;
  const onEvent = (message) => {
    if (v.closed || v.es !== es) return;
    let ev;
    try { ev = JSON.parse(message.data); } catch (error) { return; }
    if (!ev || typeof ev !== "object") return;
    if (!ev.type && message.type !== "message") ev.type = message.type;
    v.queue.push(ev);
    scheduleFlush(v);
  };
  for (const type of EVENT_TYPES) es.addEventListener(type, onEvent);
  es.onmessage = onEvent;
  es.onopen = () => {
    if (v.closed || v.es !== es) return;
    if (v.offline) { v.offline = false; renderTail(v); }
    if (!v.settled) setTimeout(() => settle(v), 600);
  };
  es.onerror = () => {
    if (v.closed || v.es !== es) return;
    if (!v.settled) settle(v);
    if (!v.offline) { v.offline = true; renderTail(v); }
    if (es.readyState !== 2) return;
    es.close();
    v.es = null;
    const again = (ms) => { if (!v.closed && !v.missing && !app.signedOut) v.retry = setTimeout(() => connect(v), ms); };
    api("GET", "/api/session").then(() => again(3000), () => again(6000));
  };
}
/** The log has been read up to now: what arrives from here on is news. */
function settle(v) {
  if (v.settled || v.closed) return;
  if (v.queue.length) { setTimeout(() => settle(v), 200); return; }
  v.settled = true;
  v.replaying = false;
  v.loading.hidden = true;
  const memory = scrollMemory.get(v.id);
  if (memory && !memory.stick) {
    v.stick = false;
    requestAnimationFrame(() => { v.thread.scrollTop = memory.top; v.lastTop = memory.top; });
  } else {
    v.stick = true;
    scheduleScroll(v);
  }
  renderTail(v);
  syncLive(v);
  if (v.search.open && v.search.term) runSearch(v);
}
function scheduleFlush(v) {
  if (v.flushing) return;
  v.flushing = true;
  setTimeout(() => flushEvents(v), 0);
}
/** Draws queued events a slice at a time, so a long log does not freeze the page. */
function flushEvents(v) {
  v.flushing = false;
  if (v.closed) return;
  const batch = v.queue.splice(0, EVENT_CHUNK);
  for (const ev of batch) {
    try { handleEvent(v, ev); } catch (error) { if (window.console) console.error(error); }
  }
  if (v.queue.length) scheduleFlush(v);
  else renderTail(v);
}

function scheduleScroll(v) {
  if (v.scrollQueued) return;
  v.scrollQueued = true;
  requestAnimationFrame(() => {
    v.scrollQueued = false;
    if (v.closed) return;
    if (v.stick) {
      v.thread.scrollTop = v.thread.scrollHeight;
      v.lastTop = v.thread.scrollTop;
      v.unseen = false;
    }
    v.jump.hidden = !v.unseen;
  });
}
/** Put one item at the end of the conversation. Steps gather into one timeline between messages. */
function addItem(v, node, inGroup) {
  if (inGroup) {
    if (!v.group || !v.group.isConnected) {
      v.group = h("div", { class: "steps" });
      v.items.append(v.group);
    }
    v.group.append(node);
  } else {
    v.group = null;
    v.lastStep = null;
    v.burst = null;
    v.items.append(node);
  }
  v.count++;
  while (v.count > MAX_ITEMS) {
    const first = v.items.firstElementChild;
    if (!first) break;
    if (first.classList.contains("steps") && first.childElementCount > 1) {
      first.firstElementChild.remove();
    } else {
      if (first === v.group) { v.group = null; v.lastStep = null; v.burst = null; }
      first.remove();
    }
    v.count--;
    v.cut.hidden = false;
    v.lastTop = -1;
  }
  if (!v.stick && v.settled) { v.unseen = true; }
  scheduleScroll(v);
}
function ruleNode(text, t, tone) {
  const time = hhmm(t);
  return h("div", { class: "rule" + (tone ? " " + tone : "") }, h("span", { text: time ? text + " · " + time : text }));
}
function noteStep(glyph, tone, parts, t, extra) {
  return h("div", { class: "step" + (tone ? " " + tone : "") },
    h("div", { class: "sline" }, h("span", { class: "ic" }, glyph instanceof Node ? glyph : icon(glyph)), h("span", { class: "tx" }, parts),
      h("span", { class: "mt" }, extra || null, hhmm(t))));
}
function makeStep(rec, glyph, verb, object, t, tone) {
  rec.chips = h("span", { class: "chips" });
  rec.meta = h("span", { class: "meta" });
  rec.icon = h("span", { class: "ic" }, glyph instanceof Node ? glyph : icon(glyph));
  rec.verb = h("b", { text: verb });
  rec.t = t;
  const step = h("details", { class: "step" + (tone ? " " + tone : "") },
    h("summary", null, rec.icon,
      h("span", { class: "tx" }, rec.verb, object ? " " : null, object ? h("code", { text: object }) : null),
      h("span", { class: "mt" }, rec.chips, rec.meta, h("span", { class: "tm", text: clock(t) }), icon("chev", "chev"))));
  rec.step = step;
  stepData.set(step, rec);
  step.addEventListener("toggle", () => { if (step.open) fillStep(step); });
  return step;
}
/** A step's detail is built when it is opened, so a long log of closed steps stays light. */
function fillStep(step) {
  const rec = stepData.get(step);
  if (!rec) return;
  const out = h("div", { class: "out" });
  const section = (title, text, tone) => out.append(h("div", { class: "cap micro", text: clip(title, 80) }), h("pre", { class: tone || null, text: clipLong(text) }));
  if (rec.kind === "tool") {
    for (const part of toolSections(rec.input)) section(part[0], part[1]);
    if (rec.output != null) section(rec.ok === false ? "Output · failed" : "Output", rec.output || "(no output)", rec.ok === false ? "bad" : "");
    else if (rec.ok == null) out.append(h("div", { class: "cap dim", text: "Running…" }));
  } else if (rec.kind === "think") {
    out.className = "thought";
    out.textContent = rec.text || "(the agent kept its thinking to itself)";
  } else if (rec.kind === "told") {
    section("What the agent was told", rec.text);
  } else if (rec.kind === "cmp") {
    section("The summary the agent now works from", rec.text || "(empty)");
  }
  if (rec.reached || rec.blocked) {
    const total = rec.reached + rec.blocked;
    out.append(h("div", { class: "cap micro sep", text: "Network · " + plural(total, "request") + (total > rec.reqs.length ? ", latest " + rec.reqs.length + " below" : "") }));
    const hosts = Array.from(rec.hosts.entries()).sort((a, b) => b[1][0] + b[1][1] - a[1][0] - a[1][1]);
    out.append(h("div", { class: "hostline" }, hosts.slice(0, 10).map((entry) => h("button", { class: "hn", type: "button", "data-rail": "seal", "data-log-host": entry[0], title: "Every request to " + clip(entry[0], 200) + " in the network log" },
      clip(entry[0], 120), entry[1][0] ? h("b", { text: " " + entry[1][0] }) : null, entry[1][1] ? h("span", { class: "x", text: " " + entry[1][1] + " blocked" }) : null)),
      hosts.length > 10 ? h("span", { class: "hn", text: "+" + (hosts.length - 10) + " more" }) : null));
    out.append(h("div", { class: "reqs" }, rec.reqs.map((entry) => h("div", { class: "rq" + (entry.d === "deny" ? " deny" : "") }, icon(entry.d === "deny" ? "block" : "check"),
      h("span", null, (entry.m ? entry.m + " " : "") + entry.u, entry.why ? h("span", { class: "why", text: " · " + entry.why }) : null)))));
    const foot = h("div", { class: "foot" });
    if (rec.blocked) foot.append(h("button", { class: "btn sm ghost", type: "button", "data-rail": "seal", text: "Change the seal" }));
    foot.append(h("button", { class: "btn sm ghost", type: "button", "data-rail": "seal", "data-log-host": hosts.length === 1 ? hosts[0][0] : "", text: "Open in the network log" }));
    out.append(foot);
  }
  if (rec.body) rec.body.replaceWith(out); else step.append(out);
  rec.body = out;
}
function setChips(rec) {
  rec.chips.replaceChildren(
    rec.reached ? h("span", { class: "nc", title: plural(rec.reached, "request") + " reached" }, icon("globe"), fmtInt(rec.reached)) : null,
    rec.blocked ? h("span", { class: "nc bad", title: plural(rec.blocked, "request") + " blocked at the seal" }, icon("block"), fmtInt(rec.blocked)) : null);
}
/** What an answered question was about, on one line: "Approve command? npm test" is "npm test". */
function answeredWhat(prompt) {
  return clip(oneLine(str(prompt).replace(/^\s*approve\s+[^?\n]{0,40}\?\s*/i, "")), 300);
}
/** A request outside the model counts on the tool step that made it, or on a burst of its own. */
function noteRequest(v, entry, t) {
  let rec = null;
  const running = v.openTools.length ? v.openTools[v.openTools.length - 1] : null;
  if (running && running.step.isConnected) rec = running;
  else if (v.burst && v.burst.step.isConnected && v.lastStep === v.burst.step) rec = v.burst;
  if (!rec) {
    rec = { kind: "net", reached: 0, blocked: 0, reqs: [], hosts: new Map(), body: null };
    const step = makeStep(rec, entry.d === "deny" ? "block" : "globe", entry.d === "deny" ? "Blocked at the seal" : "Reached", clip((entry.m ? entry.m + " " : "") + entry.u, 300), t, entry.d === "deny" ? "s-block" : "");
    addItem(v, step, true);
    v.lastStep = step;
    v.burst = rec;
  }
  if (entry.d === "deny") rec.blocked++; else rec.reached++;
  rec.reqs.push(entry);
  if (rec.reqs.length > MAX_STEP_REQS) rec.reqs.shift();
  const counts = rec.hosts.get(entry.host) || [0, 0];
  counts[entry.d === "deny" ? 1 : 0]++;
  rec.hosts.set(entry.host, counts);
  if (rec.kind === "net" && rec.reached + rec.blocked > 1) {
    const hosts = Array.from(rec.hosts.keys());
    const total = rec.reached + rec.blocked;
    setText(rec.verb, !rec.reached ? "Blocked " + plural(total, "request") + " at the seal" : !rec.blocked ? plural(total, "request") : plural(total, "request") + ", some blocked");
    const code = rec.verb.nextElementSibling;
    if (code) setText(code, hosts.slice(0, 3).map((host) => clip(host, 60)).join(", ") + (hosts.length > 3 ? " +" + (hosts.length - 3) : ""));
    rec.step.classList.toggle("s-block", !rec.reached);
  }
  setChips(rec);
  if (rec.step.open) fillStep(rec.step);
}

function parseInput(raw) {
  if (!raw) return null;
  try {
    const value = JSON.parse(raw);
    return value && typeof value === "object" && !Array.isArray(value) ? value : null;
  } catch (error) {
    return null;
  }
}
/** A cut-off input still begins like JSON: read one string field out of it by hand. */
function rawField(raw, key) {
  const at = raw.indexOf('"' + key + '"');
  if (at < 0) return "";
  let i = at + key.length + 2;
  while (raw[i] === " ") i++;
  if (raw[i] !== ":") return "";
  i++;
  while (raw[i] === " ") i++;
  if (raw[i] !== '"') return "";
  let out = "";
  for (i++; i < raw.length && out.length < 400; i++) {
    const ch = raw[i];
    if (ch === '"') break;
    if (ch !== "\\") { out += ch; continue; }
    const next = raw[++i];
    if (next === undefined) break;
    if (next === "n") out += "\n";
    else if (next === "t") out += "\t";
    else if (next === "r" || next === "b" || next === "f") out += " ";
    else if (next === "u") {
      const code = parseInt(raw.slice(i + 1, i + 5), 16);
      if (!Number.isNaN(code)) out += String.fromCharCode(code);
      i += 4;
    } else out += next;
  }
  return out;
}
/** What a tool call was, in words: an icon, a verb and the one thing it was about. */
function describeTool(name, raw) {
  const args = parseInput(raw);
  const get = (...keys) => {
    for (const key of keys) {
      if (args) {
        if (typeof args[key] === "string" && args[key]) return args[key];
      } else {
        const found = rawField(raw, key);
        if (found) return found;
      }
    }
    return "";
  };
  const firstLine = (text) => {
    const lines = text.split("\n").map((line) => line.trim()).filter(Boolean);
    return lines.length ? clip(lines[0].replace(/^cd \/workspace\s*&&\s*/, ""), 300) + (lines.length > 1 ? " …" : "") : "";
  };
  const short = (path) => clip(path.replace(/^\/workspace\/?/, "") || ".", 300);
  const rest = () => clip(oneLine(raw), 300);
  switch (name.toLowerCase()) {
    case "bash": {
      const command = get("command", "cmd");
      const pkg = PKG.exec(command);
      if (pkg) {
        const manager = pkg[1].split(/\s+/)[0].replace(/^python3?$/, "pip");
        const names = pkg[2].trim().split(/\s+/).filter((word) => word && !word.startsWith("-") && !/[<>]/.test(word)).slice(0, 8);
        return { icon: "pkg", verb: "Installing", done: "Installed", failed: "Install failed", object: manager + (names.length ? " · " + names.join(" ") : ""), pkg: true };
      }
      return { icon: "term", verb: "Running", done: "Ran", failed: "Failed", object: firstLine(command) || rest() };
    }
    case "write": return { icon: "pen", verb: "Writing", done: "Wrote", failed: "Could not write", object: short(get("path", "file_path", "file")) };
    case "edit": return { icon: "pen", verb: "Editing", done: "Edited", failed: "Could not edit", object: short(get("path", "file_path", "file")) };
    case "read": return { icon: "doc", verb: "Reading", done: "Read", failed: "Could not read", object: short(get("path", "file_path", "file")) };
    case "grep": return { icon: "search", verb: "Searching for", done: "Searched for", failed: "Search failed", object: clip(get("pattern", "query"), 300) || rest() };
    case "find": return { icon: "search", verb: "Looking for files", done: "Looked for files", failed: "Look-up failed", object: clip(get("pattern", "path"), 300) || rest() };
    case "ls": return { icon: "folder", verb: "Listing", done: "Listed", failed: "Could not list", object: short(get("path")) };
    default: {
      const label = clip(oneLine(name), 60) || "tool";
      return { icon: "term", verb: label, done: label, failed: label + " failed", object: rest() };
    }
  }
}
/** The full input of a tool call, one titled block per argument. */
function toolSections(raw) {
  const args = parseInput(raw);
  if (!args) return [[raw ? "Input, as received (not complete JSON)" : "Input", raw || "(none)"]];
  const keys = Object.keys(args);
  if (!keys.length) return [["Input", "{}"]];
  return keys.slice(0, 40).map((key) => {
    const value = args[key];
    let text = "";
    if (typeof value === "string") text = value;
    else { try { text = JSON.stringify(value, null, 2); } catch (error) { text = ""; } }
    return [key, text || "(empty)"];
  });
}

const SETTING_WORDS = {
  thinking: (value) => "Thinking set to " + thinkLabel(str(value)),
  approval_mode: (value) => (value === "ask" ? "Approvals: ask first" : value === "auto" ? "Approvals: automatic" : "Approvals: " + clip(str(value), 20)),
  auto_compaction: (value) => "Automatic compaction " + (value === true ? "on" : value === false ? "off" : clip(str(value), 20)),
};

function handleEvent(v, ev) {
  if (typeof ev.seq === "number") {
    if (ev.seq <= v.lastSeq) return; // seen already: a reconnect may replay
    v.lastSeq = ev.seq;
  }
  const data = obj(ev.data);
  const guest = obj(data.guest);
  const t = ev.t;
  switch (str(ev.type)) {
    case "user.message": {
      const text = str(data.text);
      const images = Math.max(0, Math.min(99, int(data.images)));
      if (!text && !images) break;
      v.talk++;
      const bubble = h("div", { class: "bub" });
      plainOrClipped(bubble, text);
      const node = h("div", { class: "you" });
      if (images) {
        const local = v.sentImages.findIndex((entry) => entry.text === text && entry.urls.length === images);
        if (local >= 0) {
          const entry = v.sentImages.splice(local, 1)[0];
          node.append(h("div", { class: "you-imgs" }, entry.urls.map((url) => { const img = h("img", { alt: "", "data-zoom": "1" }); img.src = url; return img; })));
        }
      }
      node.append(bubble, h("div", { class: "ft" }, images ? h("span", { class: "imgcount" }, icon("image"), plural(images, "image")) : null, h("span", { text: hhmm(t) })));
      addItem(v, node, false);
      if (v.sb && (v.sb.state === "working" || v.liveAgent === "working")) v.workingSince = v.workingSince || Date.now();
      else v.workingSince = when(t) ? when(t).getTime() : Date.now();
      break;
    }
    case "agent.message": {
      const text = str(guest.text);
      if (!text && !data.truncated) break;
      v.talk++;
      v.live.text = "";
      renderLiveText(v, true);
      const body = markdown(text, { image: (path) => imageAddress(v, path) });
      const node = h("div", { class: "say" }, body,
        data.truncated ? h("div", { class: "cutnote", text: "This message was cut short." }) : null,
        h("div", { class: "say-ft" }, h("span", { text: hhmm(t) }), copyButton(() => text, "Message")));
      addItem(v, node, false);
      break;
    }
    case "agent.thinking": {
      const text = str(guest.text);
      v.live.thinking = "";
      v.live.thinkTokens = 0;
      v.live.thinkSince = 0;
      renderLiveThinking(v);
      const rec = { kind: "think", text: text, body: null, reached: 0, blocked: 0, reqs: [], hosts: new Map() };
      const step = makeStep(rec, "spark", "Thought", "", t, "think");
      const tokens = num(guest.tokens);
      setText(rec.verb, "Thought for " + thoughtFor(data.ms) + (tokens ? " · " + tokenWords(tokens) : ""));
      if (tokens && num(data.ms) >= 500) rec.verb.title = Math.round(tokens / (data.ms / 1000)) + " tokens a second";
      const preview = oneLine(text).slice(0, 140);
      if (preview) rec.verb.after(h("span", { class: "pv", text: preview }));
      addItem(v, step, true);
      v.lastStep = step;
      break;
    }
    case "agent.tool": {
      const name = str(guest.name) || "tool";
      const input = str(guest.input);
      const words = describeTool(name, input);
      const rec = { kind: "tool", name: name, input: input, output: null, ok: null, ms: null, words: words, reached: 0, blocked: 0, reqs: [], hosts: new Map(), body: null };
      const step = makeStep(rec, v.replaying ? icon(words.icon) : seal("sealed", "working", 16), words.verb, words.object, t, words.pkg ? "pkg s-run" : "s-run");
      rec.glyph = words.icon;
      v.openTools.push(rec);
      if (v.openTools.length > 50) settleTool(v.openTools.shift(), null);
      v.talk++;
      addItem(v, step, true);
      v.lastStep = step;
      v.burst = null;
      break;
    }
    case "agent.tool.result": {
      const name = str(guest.name);
      let at = v.openTools.findIndex((rec) => rec.name === name);
      if (at < 0 && v.openTools.length) at = v.openTools.length - 1;
      const output = clip(str(guest.output), 8192);
      if (at < 0) {
        addItem(v, noteStep(data.ok === false ? "x" : "check", data.ok === false ? "s-error" : "", [h("b", { text: (name || "A tool") + (data.ok === false ? " failed" : " finished") }), num(data.ms) != null ? " · " + dur(data.ms) : null], t), true);
        break;
      }
      const rec = v.openTools.splice(at, 1)[0];
      rec.output = output;
      settleTool(rec, data.ok !== false, num(data.ms));
      break;
    }
    case "agent.approval": {
      const id = str(guest.id);
      const prompt = clip(str(guest.prompt), 2000);
      const text = h("span", { class: "tx" }, h("b", { text: "Asked" }), prompt ? " " : null, prompt ? h("code", { text: prompt }) : null);
      const node = h("div", { class: "step s-warn" }, h("div", { class: "sline" }, h("span", { class: "ic" }, icon("shield")), text, h("span", { class: "mt", text: hhmm(t) })));
      v.asks.set(id, { node: node, prompt: prompt });
      addItem(v, node, true);
      break;
    }
    case "approval.answered": {
      const id = str(guest.id);
      const approve = data.approve === true;
      const by = str(data.by) === "auto" ? "auto" : "user";
      const words = approve ? (by === "auto" ? "Approved automatically" : "You approved") : (by === "auto" ? "Denied automatically" : "You denied");
      const ask = v.asks.get(id);
      if (ask && ask.node.isConnected) {
        // Answered, the question shrinks to one line; the whole of it is in the tooltip and on the step that ran it.
        ask.node.className = "step " + (approve ? "s-good" : "s-error");
        const line = ask.node.firstElementChild;
        const what = answeredWhat(ask.prompt);
        line.classList.add("one");
        line.title = ask.prompt;
        line.replaceChildren(h("span", { class: "ic" }, icon(approve ? "check" : "x")),
          h("span", { class: "tx" }, h("b", { text: words }), what ? " " : null, what ? h("code", { text: what }) : null),
          h("span", { class: "mt", text: hhmm(t) }));
        v.asks.delete(id);
      } else {
        addItem(v, noteStep(approve ? "check" : "x", approve ? "s-good" : "s-error", [h("b", { text: words })], t), true);
      }
      break;
    }
    case "agent.turn": {
      for (const rec of v.openTools.splice(0)) settleTool(rec, null);
      const ms = num(data.ms);
      const out = num(guest.output_tokens), input = num(guest.input_tokens), cached = num(guest.cached_tokens);
      const reasoning = num(guest.reasoning_tokens);
      const writes = num(guest.output_per_second), thinks = num(guest.reasoning_per_second), reads = num(guest.prompt_per_second);
      const pct = contextPercent(guest);
      const parts = [];
      if (input != null) parts.push(compact(input) + " in");
      if (out != null) parts.push(compact(out) + " out" + (reasoning ? " (" + compact(reasoning) + " thinking)" : ""));
      if (cached) parts.push(compact(cached) + " cached");
      if (writes) parts.push(speedWords(writes) + " writing");
      if (thinks) parts.push(speedWords(thinks) + " thinking");
      if (reads) parts.push(speedWords(reads) + " reading");
      if (pct != null) parts.push("context " + Math.round(pct) + "%");
      const node = h("div", { class: "turn-foot" + (data.aborted ? " aborted" : ""), title: "What the agent reports. Writing is output tokens over the time the model spent writing them, thinking the same for its thinking, and reading the prompt tokens the server had not cached over the time to the first token." },
        icon(data.aborted ? "stop" : "clock"),
        h("span", { text: (data.aborted ? "Stopped by you after " : "Turn took ") + dur(ms) }),
        parts.length ? h("span", { class: "dim", text: parts.join(" · ") }) : null);
      addItem(v, node, false);
      v.workingSince = 0;
      if (v.settled) requestChanges(v);
      break;
    }
    case "agent.compaction": {
      const ok = data.ok !== false;
      const why = str(data.reason) === "user" ? "you asked" : str(data.reason) === "auto" ? "context nearly full" : clip(str(data.reason), 40);
      const before = num(guest.tokens_before), after = num(guest.tokens_after);
      if (!ok) {
        addItem(v, noteStep("x", "s-error", [h("b", { text: "Compaction failed" }), why ? " · " + why : null], t), true);
        break;
      }
      const rec = { kind: "cmp", text: str(guest.summary), body: null, reached: 0, blocked: 0, reqs: [], hosts: new Map() };
      const step = makeStep(rec, "fold", "Compacted the conversation", "", t, "s-good");
      rec.verb.after(h("span", { class: "dim", text: " · " + why }));
      if (before != null) setText(rec.meta, compact(before) + " → ~" + compact(after) + " tokens");
      addItem(v, step, true);
      v.lastStep = step;
      break;
    }
    case "agent.told": {
      const text = str(data.text);
      const rec = { kind: "told", text: text, body: null, reached: 0, blocked: 0, reqs: [], hosts: new Map() };
      const first = oneLine(text.split("\n").find((line) => line.trim()) || "");
      const step = makeStep(rec, "info", "Told the agent", clip(first, 160), t, "told");
      addItem(v, step, true);
      v.lastStep = step;
      break;
    }
    case "agent.settings": {
      const words = Object.keys(SETTING_WORDS).filter((key) => data[key] !== undefined).map((key) => SETTING_WORDS[key](data[key]));
      if (words.length) addItem(v, noteStep("sliders", "quiet", [h("b", { text: words.join(" · ") })], t), true);
      break;
    }
    case "net.decision": {
      if (data.model === true) { v.netModel++; break; }
      const decision = str(data.decision);
      if (decision !== "allow" && decision !== "deny") break;
      const url = clip(str(guest.url), 2000) || "(no address)";
      let host = "";
      try { host = new URL(url).hostname; } catch (error) { host = clip(url.replace(/^[a-z]+:\/\//i, "").split(/[/:?#]/)[0], 200); }
      noteRequest(v, { d: decision, m: clip(str(guest.method), 16), u: url, host: host || "(unknown)", why: clip(str(data.reason), 300) }, t);
      break;
    }
    case "policy.changed": {
      const mode = str(data.mode);
      const allow = arr(data.allow).map(str);
      const parts = [netLabel(mode)];
      if (mode === "gated") {
        if (allow.length) parts.push(plural(allow.length, "host"));
        if (data.registries === true) parts.push("package registries");
      }
      addItem(v, noteStep(netIcon(mode, 14), "", [h("b", { text: "Seal changed: " }), parts.join(" · ")], t), true);
      break;
    }
    case "workspace.changeset": {
      const n = int(data.n);
      const counts = [["added", "added"], ["modified", "modified"], ["deleted", "deleted"]].filter((pair) => int(data[pair[0]])).map((pair) => fmtInt(data[pair[0]]) + " " + pair[1]);
      const extras = [];
      if (int(data.held)) extras.push(plural(int(data.held), "file") + " held");
      if (int(data.conflicts)) extras.push(plural(int(data.conflicts), "conflict"));
      const why = str(data.reason) === "stopped" ? " when it stopped" : str(data.reason) === "user" ? " when you asked" : "";
      const button = h("button", { class: "btn sm ghost", type: "button", "data-rail": "files", text: "Review" });
      const node = noteStep("sync", extras.length ? "s-warn" : "", [h("b", { text: "Collected its changes" + why }), counts.length ? ": " + counts.join(", ") : ": nothing changed", extras.length ? " · " + extras.join(", ") : null], t, button);
      const shots = h("div", { class: "shots", hidden: true });
      node.append(shots);
      v.changesetSteps.set(n, shots);
      addItem(v, node, true);
      if (v.settled) requestChanges(v);
      else fillShots(v);
      break;
    }
    case "workspace.applied": {
      const applied = int(data.applied), held = int(data.held), conflicts = int(data.conflicts);
      const by = str(data.by) === "auto" ? " by itself" : "";
      const rest = [held ? plural(held, "file") + " held" : "", conflicts ? plural(conflicts, "conflict") + " left as they were" : ""].filter(Boolean);
      addItem(v, noteStep("check", "s-good", [h("b", { text: "Applied " + plural(applied, "file") + " to the project folder" + by }), rest.length ? " · " + rest.join(", ") : null], t), true);
      if (v.settled) requestChanges(v);
      break;
    }
    case "workspace.discarded": {
      addItem(v, noteStep("trash", "quiet", [h("b", { text: "Discarded the change set" }), " #" + int(data.n)], t), true);
      if (v.settled) requestChanges(v);
      break;
    }
    case "limit.hit": {
      const parts = [data.bound != null ? clip(str(data.bound), 80) : "", data.count != null ? "count " + clip(str(data.count), 20) : "", data.limit != null ? "limit " + clip(str(data.limit), 20) : ""].filter(Boolean);
      addItem(v, noteStep("warn", "s-warn", [h("b", { text: "A limit was reached; some output was dropped" }), parts.length ? " · " + parts.join(" · ") : null], t), true);
      break;
    }
    case "sandbox.state": {
      if (str(data.source) === "agent" || (data.guest && data.state === undefined)) {
        v.liveAgent = str(guest.state);
        if (v.liveAgent === "working" && !v.workingSince) v.workingSince = when(t) ? when(t).getTime() : Date.now();
        if (v.liveAgent !== "working" && v.liveAgent !== "waiting") v.workingSince = 0;
        break;
      }
      const state = str(data.state);
      v.liveAgent = "";
      const reason = clip(str(data.reason), 300);
      const error = clip(str(data.error), 1000);
      if (state === "starting") addItem(v, ruleNode("Started", t), false);
      else if (state === "stopped") { addItem(v, ruleNode("Stopped" + (reason ? " · " + reason : ""), t), false); v.workingSince = 0; }
      else if (state === "failed") { addItem(v, ruleNode("Failed" + (error ? ": " + error : reason ? ": " + reason : ""), t, "bad"), false); v.workingSince = 0; }
      if (v.settled) tickNow();
      break;
    }
    default:
      break; // a type this page does not know
  }
  if (!v.replaying) renderTail(v);
}
/** A tool step is done: its glyph, verb and time say how it went. */
function settleTool(rec, ok, ms) {
  rec.ok = ok;
  rec.ms = ms == null ? null : ms;
  const words = rec.words;
  rec.step.classList.remove("s-run");
  rec.step.classList.toggle("s-error", ok === false);
  rec.icon.replaceChildren(icon(ok === false ? "x" : rec.glyph));
  setText(rec.verb, ok === false ? words.failed : ok == null ? words.done : words.done);
  setText(rec.meta, ms != null ? dur(ms) : "");
  if (rec.step.open) fillStep(rec.step);
}
function plainOrClipped(node, text) {
  if (text.length <= MAX_SHOWN) { node.textContent = text; return; }
  node.textContent = text.slice(0, MAX_SHOWN);
  const more = h("button", { class: "btn sm more-btn", type: "button", text: "Show all " + fmtInt(text.length) + " characters" });
  more.addEventListener("click", () => { node.textContent = text; });
  node.append(h("br"), more);
}
function onThreadClick(v, event) {
  const target = event.target instanceof Element ? event.target : null;
  if (!target) return;
  const railButton = target.closest("[data-rail]");
  if (railButton) {
    event.preventDefault();
    const filter = railButton.hasAttribute("data-log-host");
    if (filter) setLogFilter(v, { host: railButton.getAttribute("data-log-host") || "", outcome: "" });
    showRail(v, railButton.getAttribute("data-rail"));
    if (filter) revealLog(v);
    return;
  }
  const zoom = target.closest("[data-zoom]");
  if (zoom) {
    const img = zoom.tagName === "IMG" ? zoom : zoom.querySelector("img");
    if (img && img.src) zoomImage(img.src, zoom.getAttribute("title") || "");
  }
}
function zoomImage(src, caption) {
  const sheet = openSheet({ title: caption ? baseName(caption) : "Image", wide: true });
  const img = h("img", { class: "zoomed", alt: caption });
  img.src = src;
  sheet.body.append(img, caption ? h("div", { class: "dim small mono wrap", text: caption }) : null);
}

/** An image of this sandbox's pending change set, by the path the agent named, or "". */
function imageAddress(v, path) {
  if (!v.changes || !int(v.changes.n)) return "";
  let rel = str(path).trim();
  if (/^[a-z][a-z0-9+.-]*:|^\/\//i.test(rel)) return "";
  rel = rel.replace(/^\/workspace\//, "").replace(/^\.\//, "");
  if (!rel || rel.startsWith("/") || rel.split("/").includes("..") || !IMAGE_EXT.test(rel)) return "";
  const file = arr(v.changes.files).find((entry) => entry && entry.path === rel && entry.status !== "deleted");
  return file ? changeFileAddress(v, file.path, "new") : "";
}
const changeFileAddress = (v, path, side) => sbPath(v.id, "changes/" + int(v.changes.n) + "/file?path=" + encodeURIComponent(path) + "&side=" + side);
/** Under the step that collected the pending change set: the images it holds. */
function fillShots(v) {
  if (!v.changes) return;
  const n = int(v.changes.n);
  for (const [key, holder] of v.changesetSteps) {
    if (key !== n || !holder.isConnected) { if (key !== n) holder.replaceChildren(); holder.hidden = true; continue; }
    const images = arr(v.changes.files).filter((file) => file && typeof file.path === "string" && file.status !== "deleted" && IMAGE_EXT.test(file.path)).slice(0, 8);
    if (changed(v.shown, "shots", [n, images.map((file) => file.path + ":" + int(file.size))])) {
      holder.replaceChildren(...images.map((file) => {
        const img = h("img", { alt: file.path, loading: "lazy" });
        img.src = changeFileAddress(v, file.path, "new");
        img.addEventListener("error", () => { const shot = img.closest(".shot"); if (shot) shot.remove(); }, { once: true });
        return h("button", { class: "shot", type: "button", "data-zoom": "1", title: file.path }, img, h("span", { class: "nm", text: clip(file.path, 120) }));
      }));
    }
    holder.hidden = images.length === 0;
  }
}

// ---------- what the agent is writing now ----------
function syncLive(v) {
  const sb = v.sb;
  const want = Boolean(sb) && alive(sb) && v.settled && !v.closed && !v.missing && has("live") && typeof EventSource === "function";
  if (want && !v.live.es && !v.live.retry) openLive(v);
  else if (!want && v.live.es) closeLive(v);
}
function openLive(v) {
  let es;
  try { es = new EventSource(sbPath(v.id, "live")); } catch (error) { return; }
  const live = v.live;
  live.es = es;
  live.opened = false;
  const read = (message) => { try { return obj(JSON.parse(message.data)); } catch (error) { return {}; } };
  es.addEventListener("snapshot", (message) => {
    const data = read(message);
    takeUsage(v, data.usage);
    live.text = str(data.text);
    live.thinking = str(data.thinking);
    live.thinkTokens = int(data.thinking_tokens);
    live.activity = str(data.activity);
    live.thinkSince = live.thinking ? live.thinkSince || Date.now() : 0;
    scheduleLive(v, true);
  });
  es.addEventListener("text", (message) => { live.text += str(read(message).delta); scheduleLive(v); });
  es.addEventListener("thinking", (message) => {
    const data = read(message);
    live.thinking += str(data.delta);
    if (int(data.tokens)) live.thinkTokens = int(data.tokens);
    if (!live.thinkSince) live.thinkSince = Date.now();
    scheduleLive(v);
  });
  es.addEventListener("activity", (message) => { live.activity = str(read(message).text); scheduleLive(v); });
  es.addEventListener("usage", (message) => takeUsage(v, read(message)));
  es.addEventListener("reset", () => { live.text = ""; live.thinking = ""; live.thinkTokens = 0; live.thinkSince = 0; scheduleLive(v, true); });
  es.onopen = () => { live.opened = true; live.failures = 0; };
  es.onerror = () => {
    if (live.es !== es) return;
    if (live.opened && es.readyState !== 2) return; // the browser reconnects by itself
    live.failures++;
    es.close();
    live.es = null;
    if (live.failures >= 2) probeLive(v);
    else live.retry = setTimeout(() => { live.retry = null; syncLive(v); }, 3000);
  };
}
/** The live stream keeps failing: ask once whether the route is there at all. */
function probeLive(v) {
  const live = v.live;
  if (typeof AbortController !== "function") { lacks("live"); return; }
  const abort = new AbortController();
  fetch(sbPath(v.id, "live"), { credentials: "same-origin", cache: "no-store", signal: abort.signal, headers: { accept: "text/event-stream" } }).then((response) => {
    abort.abort();
    if (response.status === 404 || response.status === 405 || response.status === 501) lacks("live");
    else if (response.status === 401) showSignedOut();
    else live.retry = setTimeout(() => { live.retry = null; live.failures = 0; syncLive(v); }, 15000);
  }, () => { live.retry = setTimeout(() => { live.retry = null; syncLive(v); }, 15000); });
}
/** The usage the live view reports, which wins over the sandbox's while the view is open. */
function takeUsage(v, data) {
  const usage = data && typeof data === "object" && !Array.isArray(data) && (num(data.context_tokens) != null || num(data.output_tokens) != null) ? data : null;
  v.live.usage = usage;
  renderUsage(v);
}
function closeLive(v) {
  const live = v.live;
  if (live.es) live.es.close();
  live.es = null;
  if (live.retry) clearTimeout(live.retry);
  live.retry = null;
  if (live.usage) {
    live.usage = null;
    if (!v.closed) renderUsage(v);
  }
  if (live.text || live.thinking || live.activity) {
    live.text = live.thinking = live.activity = "";
    live.thinkSince = 0;
    if (!v.closed) scheduleLive(v, true);
  }
}
function scheduleLive(v, now) {
  if (v.closed) return;
  if (now) {
    if (v.live.timer) clearTimeout(v.live.timer);
    v.live.timer = null;
    renderLive(v);
    return;
  }
  if (v.live.timer) return;
  v.live.timer = setTimeout(() => { v.live.timer = null; if (!v.closed) renderLive(v); }, 120);
}
function renderLive(v) {
  renderLiveThinking(v);
  renderLiveText(v, false);
  renderTail(v);
  if (v.stick) scheduleScroll(v); else if (v.live.text || v.live.thinking) { v.unseen = true; v.jump.hidden = false; }
}
/**
 * The reasoning as it streams. The node is built once and only its text changes, so it stays
 * unfolded, and scrolled where the reader left it, while more arrives.
 */
function renderLiveThinking(v) {
  const text = v.live.thinking;
  if (!text) { if (v.liveThink.firstChild) v.liveThink.replaceChildren(); return; }
  let node = v.liveThink.firstElementChild;
  if (!node) {
    node = h("details", { class: "step think s-run", open: store.get("groundstop-think-open") === "1" },
      h("summary", null, h("span", { class: "ic" }, seal("sealed", "working", 16)),
        h("span", { class: "tx" }, h("span", { class: "shimmer", text: "Thinking" }), h("span", { class: "pv" })),
        h("span", { class: "mt" }, h("span", { class: "n elapsed", "data-since": String(v.live.thinkSince || Date.now()) }), h("span", { class: "n tok" }), icon("chev", "chev"))),
      h("div", { class: "thought live" }));
    node.addEventListener("toggle", () => {
      store.set("groundstop-think-open", node.open ? "1" : null);
      const body = node.querySelector(".thought");
      body.scrollTop = body.scrollHeight;
      renderLiveThinking(v);
    });
    v.liveThink.append(node);
  }
  setText(node.querySelector(".tok"), v.live.thinkTokens ? " · " + tokenWords(v.live.thinkTokens) : "");
  const body = node.querySelector(".thought");
  const pinned = body.scrollHeight - body.scrollTop - body.clientHeight < 28;
  const shown = text.length > 60000 ? "…" + text.slice(-60000) : text;
  setText(body, shown.trimStart());
  body.classList.toggle("over", body.scrollHeight > body.clientHeight + 4);
  if (pinned) body.scrollTop = body.scrollHeight;
  // Folded, the line shows the last finished line of thought, so it changes at reading pace.
  const lines = text.slice(-4000).split("\n").map((entry) => entry.trim()).filter(Boolean);
  setText(node.querySelector(".pv"), node.open ? "" : clip(oneLine(lines.length > 1 ? lines[lines.length - 2] : lines[0] || ""), 160));
}
function renderLiveText(v, force) {
  const text = v.live.text;
  if (!text) { if (v.liveText.firstChild) v.liveText.replaceChildren(); v.live.lastLen = -1; return; }
  if (!force && text.length === v.live.lastLen) return;
  v.live.lastLen = text.length;
  // A short answer is drawn as Markdown again as it grows; a long one as text, so it stays fast.
  const body = text.length < 40000 ? markdown(text, { image: (path) => imageAddress(v, path) }) : h("div", { class: "md" }, h("pre", { class: "plain", text: text.length > MAX_SHOWN ? "…" + text.slice(-MAX_SHOWN) : text }));
  const target = body.lastElementChild && /^(P|LI|H3|H4|H5)$/.test(body.lastElementChild.tagName) ? body.lastElementChild : body;
  target.append(h("span", { class: "caret", "aria-hidden": "true" }));
  v.liveText.replaceChildren(h("div", { class: "say live" }, body));
}

/** What follows the last item: the working line with its clock, the greeting, a lost connection. */
function renderTail(v) {
  if (v.closed) return;
  const sb = v.sb;
  const mode = sb ? netMode(sb) : "";
  const running = sb ? alive(sb) : true;
  const starting = sb ? !running && sb.state === "starting" : false;
  let state = sb ? str(sb.state) : "";
  if (sb && !running) state = starting ? "starting" : "";
  else if (v.liveAgent) state = v.liveAgent;
  const kind = state === "working" || state === "starting" || state === "waiting" ? state : "";
  if (kind === "working" && !v.workingSince) v.workingSince = Date.now();
  const activity = clip(oneLine(v.live.activity || (sb ? str(sb.activity) : "")), 160);
  const ready = Boolean(sb) && running && !kind && v.talk === 0 && v.settled;
  const busyLive = Boolean(v.live.text || v.live.thinking);
  const key = JSON.stringify([kind, mode, v.offline, ready, ready ? sandboxName(sb) : "", activity, busyLive, v.workingSince, v.settled]);
  if (key === v.tailKey) return;
  v.tailKey = key;
  const nodes = [];
  if (kind === "working" && v.settled) {
    nodes.push(h("div", { class: "thinking" }, seal(mode, "working", 18),
      h("span", { class: busyLive ? "act" : "shimmer act", text: activity && activity !== "thinking" ? activity : busyLive ? "Writing" : "Working" }),
      h("span", { class: "elapsed mono dim", "data-since": String(v.workingSince) }),
      h("button", { class: "btn sm ghost", type: "button", text: "Stop turn", title: "End the agent's turn where it is (Esc in an empty composer)", on: { click: () => abortTurn(v) } })));
  } else if (kind === "starting") {
    nodes.push(h("div", { class: "thinking" }, seal(mode, "starting", 18), h("span", { class: "shimmer", text: "Starting the sandbox" })));
  } else if (kind === "waiting") {
    nodes.push(h("div", { class: "thinking" }, seal(mode, "waiting", 18), h("span", { text: approvalsOf(sb || {}).length ? "Waiting for your answer" : "Waiting (agent says)" })));
  }
  if (ready) {
    nodes.push(h("div", { class: "opening" }, seal(mode, str(sb.state), 44),
      h("div", { class: "serif", text: sandboxName(sb) + " is ready" }),
      h("p", { text: isHostAgent(sb) ? "It runs on this computer with your rights, not in a sandbox, and works in its folder itself. Say what it should do below."
        : (own(NET, mode) ? "It can reach " + NET[mode].desc.charAt(0).toLowerCase() + NET[mode].desc.slice(1) + " " : "") + "Every request outside the model is logged. Say what it should do below." })));
  }
  if (v.offline) nodes.push(h("div", { class: "lost", text: "The live connection dropped. Reconnecting…" }));
  v.tail.replaceChildren(...nodes);
  updateClocks(v.tail);
  scheduleScroll(v);
}

// ---------- the composer ----------
const canTalk = (v) => Boolean(v.sb) && alive(v.sb) && has("messages");
function syncComposer(v) {
  const sb = v.sb;
  const running = Boolean(sb) && alive(sb);
  const working = running && (sb.state === "working" || v.liveAgent === "working");
  const has_ = Boolean(v.input.value.trim()) || v.attach.length > 0;
  const stopMode = working && !has_ && has("abort");
  v.send.replaceChildren(icon(stopMode ? "stop" : "up"));
  v.send.classList.toggle("stopping", stopMode);
  v.send.setAttribute("aria-label", stopMode ? "Stop the turn" : "Send");
  v.send.title = stopMode ? "Stop the turn (Esc)" : "Send (Enter)";
  v.send.disabled = stopMode ? v.busy === "abort" : !running || v.sending || !has_ || !has("messages");
  v.input.disabled = !running;
  v.attachBtn.disabled = !running || v.attach.length >= MAX_IMAGES;
  setText(v.hint, v.sending ? "Sending…" : v.busy === "abort" ? "Stopping…" : working && has_ ? "Enter queues it after the current step" : working ? "Working · Esc stops the turn" : "");
}
function addImages(v, files) {
  for (const file of files) {
    if (v.attach.length >= MAX_IMAGES) { toast("At most " + MAX_IMAGES + " images go with one message.", "error"); break; }
    if (!IMAGE_TYPES.includes(file.type)) { toast(clip(file.name || "That file", 80) + " is not a PNG, JPEG, GIF or WebP image.", "error"); continue; }
    if (file.size > MAX_IMAGE_BYTES) { toast(clip(file.name || "That image", 80) + " is larger than 5 MiB.", "error"); continue; }
    v.attach.push({ file: file, url: URL.createObjectURL(file), mime: file.type, size: file.size, name: str(file.name) });
  }
  renderTray(v);
  syncComposer(v);
  v.input.focus();
}
function renderTray(v) {
  v.tray.hidden = v.attach.length === 0;
  v.tray.replaceChildren(...v.attach.map((entry, index) => {
    const img = h("img", { alt: entry.name });
    img.src = entry.url;
    const remove = h("button", { class: "rm", type: "button", "aria-label": "Remove " + (entry.name || "image") }, icon("x"));
    remove.addEventListener("click", () => {
      URL.revokeObjectURL(entry.url);
      v.attach.splice(index, 1);
      renderTray(v);
      syncComposer(v);
    });
    return h("div", { class: "thumb", title: entry.name + " · " + bytes(entry.size) }, img, remove);
  }), v.attach.length ? h("span", { class: "dim small", text: plural(v.attach.length, "image") + " · " + bytes(v.attach.reduce((sum, entry) => sum + entry.size, 0)) }) : null);
}
function readBase64(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => { const text = String(reader.result || ""); resolve(text.slice(text.indexOf(",") + 1)); };
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}
async function submit(v) {
  const sb = v.sb;
  if (!sb) return;
  const working = sb.state === "working" || v.liveAgent === "working";
  const text = v.input.value;
  if (!text.trim() && !v.attach.length) { if (working) abortTurn(v); return; }
  if (v.sending || !alive(sb)) return;
  v.sending = true;
  syncComposer(v);
  const attached = v.attach.slice();
  try {
    const body = { text: text };
    if (attached.length) body.images = await Promise.all(attached.map(async (entry) => ({ mime: entry.mime, data: await readBase64(entry.file) })));
    await api("POST", sbPath(v.id, "messages"), body, "messages");
    if (v.input.value === text) { v.input.value = ""; grow(v.input); }
    store.set("groundstop-draft-" + v.id, null);
    if (attached.length) {
      v.sentImages.push({ text: text, urls: attached.map((entry) => entry.url) });
      if (v.sentImages.length > 10) for (const url of v.sentImages.shift().urls) URL.revokeObjectURL(url);
      v.attach = v.attach.filter((entry) => !attached.includes(entry));
      renderTray(v);
    }
    if (working) toast("Queued: the agent reads it after its current step.");
    v.stick = true;
    scheduleScroll(v);
  } catch (error) {
    if (error.code === "too_large") toast("Too large: at most 8 images of 5 MiB each go with one message.", "error");
    else fail(error, "Not sent");
  }
  v.sending = false;
  if (app.signedOut || v.closed) return;
  syncComposer(v);
  tickNow();
}
async function abortTurn(v) {
  if (v.busy === "abort" || !v.sb || !alive(v.sb)) return;
  v.busy = "abort";
  syncComposer(v);
  try {
    await api("POST", sbPath(v.id, "abort"), undefined, "abort");
    toast("Stopped the turn.");
  } catch (error) { fail(error, "Could not stop the turn"); }
  v.busy = "";
  if (!v.closed) syncComposer(v);
  tickNow();
}
function thinkMenu(v, anchor) {
  const sb = v.sb;
  if (!sb) return;
  const current = str(sb.thinking);
  menu(anchor, [{ heading: "Thinking" }].concat(THINK_LEVELS.map((level) => ({
    label: THINK[level].label, hint: THINK[level].desc, checked: level === current,
    run: () => setThinking(v, level),
  }))), { up: true, alignLeft: true });
}
function approvalMenu(v, anchor) {
  const sb = v.sb;
  if (!sb) return;
  const current = str(sb.approval_mode) || "auto";
  menu(anchor, [{ heading: "What the agent asks" }].concat(["ask", "auto"].map((mode) => ({
    label: APPROVE[mode].label, hint: APPROVE[mode].desc, checked: mode === current, icon: mode === "ask" ? "shield" : "check",
    run: () => setApprovalMode(v, mode),
  }))), { up: true, alignLeft: true });
}
async function setThinking(v, level) {
  if (!v.sb || str(v.sb.thinking) === level) return;
  try {
    const sb = await api("POST", sbPath(v.id, "thinking"), { level: level }, "thinking");
    if (isSandbox(sb)) v.sb = sb;
    store.set("groundstop-thinking", level);
  } catch (error) { fail(error, "Thinking level not changed"); }
  renderSoon();
}
async function setApprovalMode(v, mode) {
  if (!v.sb || (str(v.sb.approval_mode) || "auto") === mode) return;
  if (mode === "auto" && approvalsOf(v.sb).length) {
    const yes = await confirmBox("Answer yes to what waits?", "Switching to automatic approves the " + plural(approvalsOf(v.sb).length, "question") + " waiting now, and everything the agent asks from here on.", "Switch to automatic");
    if (!yes) return;
  }
  try {
    const sb = await api("POST", sbPath(v.id, "approval-mode"), { mode: mode }, "approval-mode");
    if (isSandbox(sb)) v.sb = sb;
    store.set("groundstop-approvals", mode);
  } catch (error) { fail(error, "Approvals not changed"); }
  renderSoon();
}

// ---------- the approvals dock ----------
function renderDock(v) {
  const sb = v.sb;
  const asks = sb && alive(sb) && str(sb.approval_mode) === "ask" ? approvalsOf(sb) : [];
  const first = asks[0];
  const key = first ? [str(first.id), asks.length, v.busy === "answer"] : null;
  if (!changed(v.shown, "dock", key)) return;
  v.composer.classList.toggle("asking", Boolean(first));
  if (!first) { v.dock.hidden = true; v.dock.replaceChildren(); return; }
  const wasHidden = v.dock.hidden;
  const yes = h("button", { class: "btn primary sm", type: "button", disabled: v.busy === "answer" }, icon("check"), "Approve");
  const no = h("button", { class: "btn sm", type: "button", disabled: v.busy === "answer" }, icon("x"), "Deny");
  yes.addEventListener("click", () => answer(v, first, true));
  no.addEventListener("click", () => answer(v, first, false));
  const prompt = str(first.prompt);
  v.dock.replaceChildren(
    h("div", { class: "row" }, icon("shield"), h("b", { text: sandboxName(sb) + " asks" }), h("span", { class: "spacer" }), first.asked ? rel(first.asked, "asked ") : null),
    h("pre", { class: "askprompt", text: clip(prompt, 8000) || "(no words given)" }),
    h("div", { class: "row" }, yes, no,
      h("span", { class: "dim small", text: (asks.length > 1 ? " " + (asks.length - 1) + " more waiting." : "") }),
      h("span", { class: "spacer" }),
      h("button", { class: "textbtn", type: "button", text: "Approve everything from now on", on: { click: () => setApprovalMode(v, "auto") } })));
  v.dock.hidden = false;
  if (wasHidden && (document.activeElement === document.body || document.activeElement === v.thread || !document.activeElement)) yes.focus();
}
function answerFirst(v, approve) {
  const asks = v.sb ? approvalsOf(v.sb) : [];
  if (asks.length) answer(v, asks[0], approve);
}
async function answer(v, ask, approve) {
  if (v.busy === "answer") return;
  v.busy = "answer";
  renderDock(v);
  try {
    const sb = await api("POST", sbPath(v.id, "approvals/" + encodeURIComponent(str(ask.id))), { approve: approve });
    if (isSandbox(sb)) v.sb = sb;
  } catch (error) {
    if (error.status === 404) toast("That question no longer waits.");
    else fail(error, approve ? "Not approved" : "Not denied");
  }
  v.busy = "";
  v.shown.dock = null;
  if (!v.closed) { renderDock(v); if (!v.dock.hidden) { const button = v.dock.querySelector(".btn.primary"); if (button) button.focus(); } else v.input.focus(); }
  tickNow();
}

// ---------- search in the conversation ----------
function openSearch(v) {
  v.search.open = true;
  v.findBar.hidden = false;
  v.findInput.focus();
  v.findInput.select();
  if (v.findInput.value) runSearch(v);
}
function closeSearch(v) {
  v.search.open = false;
  v.findBar.hidden = true;
  for (const node of v.search.hits) node.classList.remove("hit", "hit-on");
  v.search.hits = [];
  v.search.at = -1;
  v.thread.focus();
}
function runSearch(v) {
  for (const node of v.search.hits) node.classList.remove("hit", "hit-on");
  const term = v.findInput.value.trim().toLowerCase();
  v.search.term = term;
  v.search.hits = [];
  v.search.at = -1;
  if (term.length < 2) { setText(v.findCount, ""); return; }
  const candidates = v.items.querySelectorAll(".you, .say, .steps > .step, .turn-foot, .rule");
  for (const node of Array.from(candidates)) {
    let text = node.textContent.toLowerCase();
    const rec = stepData.get(node);
    if (rec) text += "\n" + str(rec.input).toLowerCase() + "\n" + str(rec.output).toLowerCase() + "\n" + str(rec.text).toLowerCase();
    if (text.includes(term)) { node.classList.add("hit"); v.search.hits.push(node); }
  }
  setText(v.findCount, v.search.hits.length ? "" : "No matches");
  if (v.search.hits.length) stepSearch(v, 0, true);
}
function stepSearch(v, by, last) {
  const hits = v.search.hits;
  if (!hits.length) return;
  if (v.search.at >= 0 && hits[v.search.at]) hits[v.search.at].classList.remove("hit-on");
  v.search.at = last && by === 0 ? hits.length - 1 : (v.search.at + by + hits.length) % hits.length;
  const node = hits[v.search.at];
  node.classList.add("hit-on");
  const rec = stepData.get(node);
  if (rec && node.tagName === "DETAILS" && !node.open && !node.textContent.toLowerCase().includes(v.search.term)) node.open = true;
  v.stick = false;
  node.scrollIntoView({ block: "center", behavior: reducedMotion() ? "auto" : "smooth" });
  setText(v.findCount, (v.search.at + 1) + " of " + hits.length);
}

// ---------- actions ----------
function moreMenu(v) {
  const sb = v.sb;
  if (!sb) return;
  const running = alive(sb);
  // An agent on this computer works in the folder itself: there is nothing to collect.
  const collect = isHostAgent(sb) ? [] : [{ icon: "sync", label: "Collect changes now", disabled: !running || !has("collect"), run: () => collectNow(v) }];
  menu(v.moreBtn, [
    { icon: "stop", label: "Stop the turn", disabled: !running || sb.state !== "working" || !has("abort"), run: () => abortTurn(v) },
    ...collect,
    { icon: "search", label: "Search the conversation", hint: "F", run: () => openSearch(v) },
    { icon: "copy", label: "Copy the sandbox ID", run: () => copyText(sb.id, "ID") },
    { icon: "pen", label: "Rename…", disabled: !has("name"), run: () => renameSandbox(v) },
    "-",
    running ? { icon: "power", label: "Stop the sandbox", run: () => sandboxAction(v, "stop") } : { icon: "power", label: "Start the sandbox", run: () => sandboxAction(v, "start") },
    { icon: "trash", label: "Remove…", danger: true, disabled: running, hint: running ? "Stop it first" : "", run: () => sandboxAction(v, "remove") },
  ]);
}
/**
 * Start, stop or remove the sandbox. confirmHost is the token of the warning the user just
 * confirmed for a start of an agent on this computer; it goes with that one request only.
 */
async function sandboxAction(v, action, confirmHost) {
  if (v.busy || app.signedOut) return;
  const name = clip(v.sb ? sandboxName(v.sb) : v.id, 60);
  const onHost = isHostAgent(v.sb);
  if (action === "remove") {
    const yes = await confirmBox("Remove " + name + "?", onHost ? "Its event log and conversation are deleted for good. The folder it worked in stays as it is, with what the agent changed in it." : "Its disk, its event log and any changes not applied to the project folder are deleted for good.", "Remove", true);
    if (!yes) return;
  }
  if (action === "stop" && v.sb && v.sb.state === "working") {
    const yes = await confirmBox("Stop " + name + "?", onHost ? "The agent is in the middle of a turn. What it changed so far stays in the folder, and the conversation stays here." : "The agent is in the middle of a turn. Its changes are collected as it stops, and the conversation stays here.", "Stop the sandbox");
    if (!yes) return;
  }
  v.busy = action;
  renderSandbox(v);
  let done = false;
  let ask = null; // what the daemon wants confirmed before an agent runs on this computer again
  try {
    if (action === "remove") await api("DELETE", sbPath(v.id));
    else await api("POST", sbPath(v.id, action), action === "start" && confirmHost ? { confirm_host: confirmHost } : undefined);
    done = true;
  } catch (error) {
    const host = obj(obj(error.detail).host);
    if (action === "start" && !confirmHost && error.code === "host_confirmation_required" && str(host.token)) ask = host;
    else fail(error);
  }
  v.busy = "";
  if (app.signedOut) return;
  if (ask) {
    if (!v.closed) { v.shown.sandbox = null; renderSandbox(v); }
    // Every start of an agent on this computer asks again, the first and every later one, with the
    // daemon's warning and folder: an earlier yes counts for nothing.
    if ((await confirmHostRun(ask)) && !app.signedOut) sandboxAction(v, "start", str(ask.token));
    return;
  }
  if (done && action === "remove") {
    store.set("groundstop-draft-" + v.id, null);
    toast("Sandbox removed");
    if (app.view === v) { go("/", true); return; }
  } else if (!v.closed) {
    v.shown.sandbox = null;
    renderSandbox(v);
  }
  tickNow();
}

// A name the command line can take as a <sandbox> (internal/cli, refShape).
const COMMAND_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

/** Give the sandbox a name of the user's own, which Groundstop then never replaces (SPEC 8.1). */
function renameSandbox(v) {
  if (!v.sb || app.signedOut) return;
  if (!has("name")) { toast("Renaming: the daemon does not offer this yet.", "error"); return; }
  const current = str(v.sb.name);
  const sheet = openSheet({ title: "Rename this sandbox", small: true });
  const input = h("input", { type: "text", value: current, maxlength: "128", "aria-label": "Name", autocomplete: "off", spellcheck: "false" });
  const note = h("p", { class: "soft small prose" });
  const error = h("div", { class: "alerts", role: "alert" });
  const save = h("button", { class: "btn primary", type: "button", text: "Rename" });
  const cancel = h("button", { class: "btn", type: "button", text: "Cancel" });
  const explain = () => {
    const name = input.value.trim();
    setText(note, name && !COMMAND_NAME.test(name)
      ? "Commands cannot take a name with spaces or other characters; use the ID there: " + v.id + "."
      : "Groundstop keeps a name you give and never replaces it with one of its own.");
  };
  let busy = false;
  const submit = async () => {
    if (busy) return;
    const name = input.value.trim();
    error.replaceChildren();
    if (!name) { error.append(alertBox("warn", "A name cannot be empty.")); input.focus(); return; }
    if (name === current && str(v.sb.name_source) === "user") { sheet.close(); return; }
    busy = true;
    save.disabled = true;
    try {
      const sb = await api("POST", sbPath(v.id, "name"), { name: name }, "name");
      if (isSandbox(sb)) v.sb = sb;
      sheet.close();
      toast("Renamed to " + clip(name, 60));
      v.shown.sandbox = null;
      renderSoon();
      tickNow();
    } catch (err) {
      busy = false;
      save.disabled = false;
      if (err && err.status === 400) {
        const why = clip(str(err.message), 300);
        error.append(alertBox("warn", why.charAt(0).toUpperCase() + why.slice(1) + (/[.!?]$/.test(why) ? "" : ".")));
        input.focus();
        return;
      }
      sheet.close();
      fail(err, "Not renamed");
    }
  };
  input.addEventListener("input", () => { error.replaceChildren(); explain(); });
  onEnter(input, submit);
  save.addEventListener("click", submit);
  cancel.addEventListener("click", () => sheet.close());
  explain();
  sheet.body.append(input, note, error, h("div", { class: "row end" }, cancel, save));
  setTimeout(() => { input.focus(); input.select(); }, 0);
}

// ---------- drawing the view from the latest data ----------
function renderSandbox(v) {
  if (v.missing) {
    if (!v.missingShown) {
      v.missingShown = true;
      $("stage").replaceChildren(h("div", { class: "opening" },
        h("div", { class: "serif", text: "This sandbox no longer exists" }),
        h("p", { text: "It was removed, here or from the command line." }),
        h("a", { class: "btn", href: "/", text: "Back to the overview" })));
      updateTitle();
    }
    return;
  }
  const sb = v.sb || app.byId.get(v.id) || null;
  if (!sb) {
    setText(v.state, v.error ? "Not reachable, trying again" : "Loading…");
    return;
  }
  v.sb = sb;
  if (alive(sb)) app.seen.set(sb.id, int(sb.last_seq));
  app.unread.delete(sb.id);
  const versionWarnings = app.version && Array.isArray(app.version.warnings) ? app.version.warnings.map(str) : [];
  const changes = obj(sb.changes), network = obj(sb.network);
  const data = [
    str(sb.name), str(sb.state), str(sb.state_source), str(sb.error), str(sb.machine), str(sb.supervisor), str(sb.driver), str(sb.isolation),
    str(sb.project), netMode(sb), int(network.blocked), int(changes.pending), int(changes.held), int(changes.conflicts), str(sb.created), str(sb.file),
    Array.isArray(sb.warnings) ? sb.warnings.map(str) : [], versionWarnings, v.error, v.busy, str(sb.thinking), str(sb.approval_mode),
    has("thinking"), has("approval-mode"), has("messages"),
  ];
  if (changed(v.shown, "sandbox", data)) updateSandbox(v, sb, versionWarnings);
  renderUsage(v);
  setText(v.state, (v.error ? "Not reachable, trying again" : stateText(sb)));
  renderDock(v);
  syncComposer(v);
  syncLive(v);
  renderTail(v);
  renderRail(v);
  requestChanges(v);
}
function updateSandbox(v, sb, versionWarnings) {
  const running = alive(sb);
  const starting = !running && sb.state === "starting";
  const off = !running && !starting;
  const mode = netMode(sb);
  const name = sandboxName(sb);
  const network = obj(sb.network), changes = obj(sb.changes);
  const pending = int(changes.pending) || int(sb.pending_changes);
  const held = int(changes.held), conflicts = int(changes.conflicts);
  const busy = Boolean(v.busy);

  v.sealSlot.replaceChildren(seal(mode, sb.state, 22));
  setText(v.name, name);
  const source = str(sb.name_source), NAMED_BY = { generated: "Named by the model", user: "Named by you", file: "Named by its sandbox file" };
  const named = own(NAMED_BY, source) ? NAMED_BY[source] : "";
  v.name.title = name + (named ? " · " + named : "") + (sb.project ? "\n" + str(sb.project) : "") + "\nDouble-click to rename";
  v.capNet.replaceChildren(netIcon(mode, 15), h("span", { class: "lbl", text: netLabel(mode) }),
    int(network.blocked) ? h("span", { class: "badge", title: plural(int(network.blocked), "request") + " blocked", text: compact(int(network.blocked)) }) : null);
  const onHost = isHostAgent(sb);
  v.capNet.title = onHost ? NET.unrestricted.desc : "The seal: what this sandbox can reach, and every request it made";
  v.hostBanner.hidden = !onHost;
  v.hostBanner.replaceChildren(...(onHost ? [icon("warn"), h("div", null, h("b", { text: "Runs on this computer, not in a sandbox." }), " ",
    h("span", { class: "soft" }, "Changes land in ", sb.project ? h("code", { class: "wrap", text: clip(str(sb.project), 600) }) : "its folder", " at once."))] : []));
  v.capFiles.hidden = !pending && !held && !conflicts;
  v.capFiles.replaceChildren(icon("folder"), h("span", { class: "lbl", text: pending ? plural(pending, "change") : "Files" }),
    held || conflicts ? h("span", { class: "badge warn", title: [held ? held + " held" : "", conflicts ? conflicts + " conflicts" : ""].filter(Boolean).join(", "), text: String(held + conflicts) }) : null);

  const notes = [];
  // The daemon's own warnings are about its sandbox driver, which an agent on this computer does not use.
  for (const text of (Array.isArray(sb.warnings) ? sb.warnings.map(str) : []).concat(onHost ? [] : versionWarnings)) if (text && !notes.includes(text)) notes.push(text);
  v.warn.replaceChildren(...notes.map((text) => alertBox("warn", clip(text, 600))));
  v.notices.hidden = notes.length === 0;

  v.composer.hidden = off;
  v.off.hidden = !off;
  v.input.placeholder = starting ? "Starting…" : !has("messages") ? "This daemon does not take messages yet" : sb.state === "working" ? "Add a follow-up; it reads it after the current step" : "Message the agent";
  const level = str(sb.thinking);
  v.thinkBtn.hidden = !has("thinking") && !level;
  v.thinkBtn.disabled = !running || !has("thinking");
  v.thinkBtn.replaceChildren(icon("spark"), h("span", { class: "t", text: level ? thinkLabel(level) : "Thinking" }));
  const ask = str(sb.approval_mode) || "auto";
  v.apprBtn.hidden = !has("approval-mode") && !sb.approval_mode;
  v.apprBtn.disabled = !running || !has("approval-mode");
  v.apprBtn.replaceChildren(icon(ask === "ask" ? "shield" : "check"), h("span", { class: "t", text: ask === "ask" ? "Ask first" : "Auto-approve" }));
  v.start.disabled = busy;
  v.remove.disabled = busy;
  const failed = sb.state === "failed";
  v.offText.replaceChildren(
    h("b", { text: v.busy === "start" ? "Starting…" : v.busy === "remove" ? "Removing…" : failed ? "This sandbox failed" : "This sandbox is stopped" }),
    failed && sb.error ? clip(str(sb.error), 1000) : onHost ? "Start it to keep talking: you confirm each start, since it runs on this computer. Its conversation is kept until you remove it."
      : "Start it to keep talking. Its disk, its conversation and any changes waiting are kept until you remove it.");
  updateTitle();
}
/**
 * The usage as it stands: the live view's while it is open, which grows as the model writes and
 * reads, else the sandbox's, which the agent counts after each model call.
 */
function usageOf(v) {
  return (v.live && v.live.usage) || obj(v.sb && v.sb.usage);
}
/** The context gauges of the header and the composer, and the agent panel. Cheap: it runs on every live report. */
function renderUsage(v) {
  if (v.closed || !v.sb) return;
  const usage = usageOf(v);
  const pct = contextPercent(usage);
  const used = num(usage.context_tokens), window_ = num(usage.context_window);
  const about = usage.estimated === true;
  const writes = num(usage.output_per_second);
  if (changed(v.shown, "usage", [pct == null ? null : Math.round(pct), used, window_, about, writes])) {
    const title = pct == null ? "" : "Context: " + (about ? "about " : "") + fmtInt(used) + " of " + fmtInt(window_) + " tokens" +
      (about ? ". The model server counts it after each model call; until then this adds an estimate of what was read and written since." : "");
    v.capCtx.hidden = pct == null;
    v.capCtx.title = title || "How full the agent's context is";
    v.capCtx.replaceChildren(ring(pct, 15), h("span", { class: "n", text: pct == null ? "" : Math.round(pct) + "%" }),
      writes ? h("span", { class: "lbl n dim", title: "How fast the model writes: its latest turn's output over the time it spent writing", text: speedWords(writes) }) : null);
    v.ctxBtn.hidden = pct == null;
    v.ctxBtn.title = title || "Context used";
    v.ctxBtn.replaceChildren(ring(pct, 15), h("span", { class: "mono", text: pct == null ? "" : Math.round(pct) + "%" }));
  }
  if (v.rail.tab === "agent" && railOpen()) renderAgentPanel(v);
}
/** Clocks of things under way: the turn, the thinking. */
function updateClocks(root) {
  for (const node of Array.from((root || document).querySelectorAll(".elapsed[data-since]"))) {
    const since = Number(node.getAttribute("data-since"));
    setText(node, since > 0 ? elapsed(Date.now() - since) : "");
  }
}
