"use strict";
// The Groundstop web app: the frame around the views. Polling, routing, the sidebar, the model
// sheet, settings with the doctor's checks and leftovers, the command palette, keyboard
// shortcuts, notifications, and the start of it all. Loaded last.

const SANDBOX_PATH = /^\/sandboxes\/([0-9a-f]{12})$/;
const POLL_VISIBLE_MS = 2000;
const POLL_HIDDEN_MS = 10000;
const MAX_SAMPLES = 900;

// ---------- polling ----------
let renderQueued = false;
/** Draw again on the next frame; many calls in one frame draw once. */
function renderSoon() {
  if (renderQueued) return;
  renderQueued = true;
  requestAnimationFrame(() => { renderQueued = false; render(); });
}
function schedulePoll() {
  if (app.timer) clearTimeout(app.timer);
  if (app.signedOut) return;
  app.timer = setTimeout(async () => { await tick(); schedulePoll(); }, document.hidden ? POLL_HIDDEN_MS : POLL_VISIBLE_MS);
}
async function tick() {
  if (app.signedOut || app.ticking) return;
  app.ticking = true;
  try { await refresh(); } catch (error) { if (window.console) console.error(error); }
  app.ticking = false;
  if (app.again) { app.again = false; tick(); }
}
/** Refresh now; when a refresh is already under way, run one more after it. */
function tickNow() {
  if (app.ticking) app.again = true; else tick();
}
function setProviders(list) {
  app.providers = arr(list).filter((p) => p && typeof p === "object" && typeof p.name === "string" && p.name !== "");
  app.providersError = "";
  app.providersLoaded = true;
}
async function refresh() {
  const view = app.view;
  const n = app.tickCount++;
  const onOverview = view && view.kind === "overview";
  const modelsOpen = Boolean(modelSheet && !modelSheet.closed);
  const downloading = app.providers.some((p) => obj(p.download).state === "running");
  const jobs = [
    api("GET", "/api/v1/sandboxes").then((data) => {
      takeSandboxes(arr(data.sandboxes).filter(isSandbox));
      app.listError = "";
      app.loaded = true;
    }, (error) => { app.listError = error.message; }),
  ];
  const wantOverview = onOverview || modelsOpen || downloading || n % 3 === 0;
  if (has("overview") && wantOverview) {
    jobs.push(api("GET", "/api/v1/overview", undefined, "overview").then((data) => {
      app.overview = data;
      app.overviewAt = Date.now();
      if (Array.isArray(data.providers)) setProviders(data.providers);
      sample(data);
    }, (error) => {
      if (error.missing) app.overview = null;
      return loadProviders();
    }));
  } else if (!has("overview") && (wantOverview || !app.providersLoaded)) {
    jobs.push(loadProviders());
  }
  // The new-sandbox page asks too, since the seal menu offers agents on this computer only while
  // the version answer says the setting is on.
  if (!app.version || ((onOverview || (view && view.kind === "new")) && n % 15 === 0)) jobs.push(api("GET", "/api/version").then((data) => { app.version = data; }, () => {}));
  if (has("doctor") && (onOverview || (view && view.kind === "settings")) && Date.now() - app.doctorAt > 60000) jobs.push(loadDoctor());
  if (view && view.kind === "sandbox" && !view.missing) {
    jobs.push(api("GET", sbPath(view.id)).then((data) => {
      if (isSandbox(data) && !view.closed) { view.sb = data; view.error = ""; }
    }, (error) => {
      if (error.status === 404) markMissing(view); else view.error = error.message;
    }));
  }
  await Promise.all(jobs);
  render();
}
function loadProviders() {
  return api("GET", "/api/v1/providers").then((data) => setProviders(data.providers), (error) => { app.providersError = error.message; });
}
function loadDoctor() {
  app.doctorAt = Date.now();
  return api("GET", "/api/v1/doctor", undefined, "doctor").then((data) => { app.doctor = data; }, () => {});
}
/** Keep what the overview says, so the charts can draw what happened since the page loaded. */
function sample(data) {
  const totals = obj(data.totals);
  const host = obj(data.host);
  const ready = arr(data.providers).find((p) => p && (p.state === "ready" || p.state === "external")) || null;
  const m = ready ? obj(ready.metrics) : {};
  const mem = num(host.memory_bytes), avail = num(host.memory_available_bytes);
  const prev = app.samples[app.samples.length - 1] || null;
  const next = {
    t: Date.now(), out: num(totals.output_tokens), in: num(totals.input_tokens), calls: num(totals.model_calls),
    blocked: num(totals.requests_blocked), reached: num(totals.requests_reached),
    server: ready ? ready.name : "", gen: num(m.tokens_generated), genSec: num(m.generation_seconds), read: num(m.tokens_prompt), readSec: num(m.prompt_seconds),
    memUsed: mem && avail != null ? 1 - avail / mem : null,
  };
  // The server's speeds since the sample before: tokens over the seconds it spent on them. Null
  // when it did nothing in between, so a chart shows when it worked.
  const rate = (tokens, seconds) => {
    if (!prev || prev.server !== next.server || next[tokens] == null || prev[tokens] == null || next[seconds] == null || prev[seconds] == null) return null;
    const dt = next[seconds] - prev[seconds], dn = next[tokens] - prev[tokens];
    return dt > 0.05 && dn > 0 ? dn / dt : null;
  };
  next.tps = rate("gen", "genSec");
  next.pps = rate("read", "readSec");
  app.samples.push(next);
  if (app.samples.length > MAX_SAMPLES) app.samples.splice(0, app.samples.length - MAX_SAMPLES);
}
/** Take the new list and notice what changed: someone finished, someone asks, something is new. */
function takeSandboxes(list) {
  const first = !app.loaded;
  const viewing = app.view && app.view.kind === "sandbox" ? app.view.id : "";
  for (const sb of list) {
    const before = app.lastStates.get(sb.id);
    const now = { state: str(sb.state), asks: approvalsOf(sb).length, seq: int(sb.last_seq), alive: alive(sb) };
    app.lastStates.set(sb.id, now);
    if (first || !before) { app.seen.set(sb.id, now.seq); continue; }
    const looking = viewing === sb.id && !document.hidden;
    if (now.seq > (app.seen.get(sb.id) || 0) && !looking) app.unread.add(sb.id);
    if (now.asks > before.asks || (now.state === "waiting" && before.state !== "waiting")) notify(sb, "asks", approvalsOf(sb)[0]);
    else if (before.state === "working" && now.state === "idle") notify(sb, "done");
    else if (now.state === "failed" && before.state !== "failed") notify(sb, "failed");
  }
  const ids = new Set(list.map((sb) => sb.id));
  for (const id of Array.from(app.lastStates.keys())) if (!ids.has(id)) { app.lastStates.delete(id); app.unread.delete(id); }
  app.sandboxes = list;
  app.byId = new Map(list.map((sb) => [sb.id, sb]));
}

// ---------- notifications and the tab title ----------
const notifyOn = () => store.get("groundstop-notify") === "on" && typeof Notification === "function" && Notification.permission === "granted";
function notify(sb, what, ask) {
  const viewing = app.view && app.view.kind === "sandbox" && app.view.id === sb.id;
  if (!viewing || document.hidden) app.unread.add(sb.id);
  if (!notifyOn() || (viewing && !document.hidden)) return;
  const name = clip(sandboxName(sb), 80);
  const body = what === "asks" ? (ask ? "asks: " + clip(oneLine(str(ask.prompt)), 140) : "is waiting for you") : what === "done" ? "finished its turn" : "failed";
  try {
    const note = new Notification(name, { body: body, tag: "groundstop-" + sb.id, silent: what === "done" });
    note.onclick = () => { window.focus(); go("/sandboxes/" + sb.id); note.close(); };
  } catch (error) { /* some browsers refuse; the title badge still says it */ }
}
function updateTitle() {
  const waiting = app.sandboxes.filter(needsYou).length;
  const view = app.view;
  let name = "";
  if (view && view.kind === "sandbox" && !view.missing && view.sb) name = clip(sandboxName(view.sb), 60) + " · ";
  else if (view && view.kind === "settings") name = "Settings · ";
  else if (view && view.kind === "new") name = "New sandbox · ";
  else if (view && view.kind === "welcome") name = "Welcome · ";
  const unread = Array.from(app.unread).some((id) => !(view && view.kind === "sandbox" && view.id === id));
  const title = (waiting ? "(" + waiting + ") " : unread ? "• " : "") + name + "Groundstop";
  if (document.title !== title) document.title = title;
}

// ---------- drawing ----------
function render() {
  if (app.signedOut || !app.view) return;
  renderSide();
  const view = app.view;
  if (view.kind === "overview") renderOverview(view);
  else if (view.kind === "new") renderNewSandbox(view);
  else if (view.kind === "settings") renderSettings(view);
  else if (view.kind === "welcome") renderWelcome(view);
  else renderSandbox(view);
  if (modelSheet && !modelSheet.closed) renderModels();
  updateTitle();
}
const GROUPS = [["Needs you", (sb) => needsYou(sb)], ["Working", (sb) => alive(sb) && (sb.state === "working" || sb.state === "starting")], ["Idle", (sb) => alive(sb)], ["Ended", () => true]];
function sideOrder() {
  const newest = app.sandboxes.slice().reverse();
  const placed = new Set();
  const groups = [];
  for (const entry of GROUPS) {
    const items = newest.filter((sb) => !placed.has(sb) && entry[1](sb));
    for (const sb of items) placed.add(sb);
    if (items.length) groups.push([entry[0], items]);
  }
  return groups;
}
function sideRow(sb, current) {
  const need = needsYou(sb);
  const act = doing(sb);
  const sub = act || (sb.project ? baseName(str(sb.project)) : "");
  const meta = need ? (approvalsOf(sb).length ? "asks" : "waiting") : sb.state === "starting" ? "starting" : sb.state === "failed" ? "failed" : ago(sb.created);
  return h("a", { class: "arow" + (sb.id === current ? " on" : "") + (need ? " need" : "") + (app.unread.has(sb.id) && sb.id !== current ? " unread" : ""), href: "/sandboxes/" + sb.id,
    title: sandboxName(sb) + "\n" + stateText(sb) + (isHostAgent(sb) ? "\n" + HOST_MARK : "") + (sb.project ? "\n" + clip(str(sb.project), 300) : "") + (sb.created ? "\nStarted " + dateTime(sb.created) : "") },
    seal(netMode(sb), sb.state),
    h("span", { class: "nm", text: sandboxName(sb) }),
    h("span", { class: "mt" }, app.unread.has(sb.id) && sb.id !== current ? h("span", { class: "udot", "aria-label": "new activity" }) : null, meta),
    sub ? h("span", { class: "sn" + (sb.state === "failed" ? " bad" : ""), text: clip(sub, 160) }) : null);
}
function renderSide() {
  const view = app.view;
  const current = view && view.kind === "sandbox" ? view.id : "";
  $("nav-overview").classList.toggle("on", Boolean(view && view.kind === "overview"));
  $("nav-new").classList.toggle("on", Boolean(view && view.kind === "new"));
  $("nav-settings").classList.toggle("on", Boolean(view && view.kind === "settings"));
  $("nav-welcome").classList.toggle("on", Boolean(view && view.kind === "welcome"));
  const rows = app.sandboxes.map((sb) => [sb.id, str(sb.name), str(sb.state), str(sb.state_source), str(sb.machine), netMode(sb), str(sb.driver), str(sb.project), doing(sb), app.unread.has(sb.id), str(sb.created)]);
  if (changed(app, "sideShown", [current, app.loaded, app.listError, rows, Math.floor(Date.now() / 60000)])) {
    const nodes = [];
    if (!app.sandboxes.length) {
      nodes.push(h("div", { class: "side-empty", text: app.loaded ? "Sandboxes you start appear here, grouped by what their agents need from you." : app.listError ? "The daemon is not answering." : "Loading…" }));
    } else {
      for (const group of sideOrder()) {
        nodes.push(h("div", { class: "micro" }, group[0], h("span", { class: "dim", text: String(group[1].length) })));
        for (const sb of group[1].slice(0, 200)) nodes.push(sideRow(sb, current));
      }
    }
    $("side-list").replaceChildren(...nodes);
  }
  renderModelCard();
}
function pickProvider() {
  const list = app.providers;
  return list.find((p) => p.state === "ready" || p.state === "external") || list.find((p) => p.state === "starting") || list.find((p) => obj(p.download).state === "running") || list.find((p) => p.installed === true) || list[0] || null;
}
/**
 * How fast a model server writes (gen) and reads prompts (read), in tokens a second: over the
 * latest stretch it worked in the last minute (recent), or else its own average since it started.
 */
function serverSpeed(provider) {
  const out = { gen: null, read: null, recent: false };
  if (!provider) return out;
  const m = obj(provider.metrics);
  const since = Date.now() - 60000;
  for (let i = app.samples.length - 1; i >= 0 && app.samples[i].t >= since; i--) {
    const sample = app.samples[i];
    if (sample.server !== provider.name) break;
    if (out.gen == null && sample.tps != null) { out.gen = sample.tps; out.recent = true; }
    if (out.read == null && sample.pps != null) out.read = sample.pps;
    if (out.gen != null && out.read != null) break;
  }
  if (out.gen == null) out.gen = num(m.tokens_per_second);
  if (out.read == null) out.read = num(m.prompt_tokens_per_second);
  return out;
}
function renderModelCard() {
  const pick = pickProvider();
  const dl = pick ? obj(pick.download) : {};
  const series = app.samples.slice(-24).map((entry) => entry.tps);
  const speed = serverSpeed(pick);
  const data = [app.listError, app.providersError, app.providersLoaded, app.providers.length, pick ? [pick.name, str(pick.model), str(pick.state), dl.state, int(dl.bytes_done), speed.gen] : null, series];
  if (!changed(app, "modelShown", data)) return;
  let tone = "", glyph = "chip", first = "Model providers", second = app.providersLoaded ? "none configured" : "loading…";
  if (app.listError && app.providersError) { tone = " bad"; glyph = "warn"; first = "Not reachable"; second = "trying again…"; }
  else if (pick) {
    tone = pick.state === "ready" || pick.state === "external" || pick.state === "remote" ? " ok" : pick.state === "starting" ? " busy" : "";
    first = clip(str(pick.label) || str(pick.model) || pick.name, 80);
    second = dl.state === "running" ? "downloading · " + (int(dl.bytes_total) ? Math.floor((100 * int(dl.bytes_done)) / int(dl.bytes_total)) + "%" : bytes(dl.bytes_done))
      : clip(pick.name, 40) + " · " + (speed.gen != null && (pick.state === "ready" || pick.state === "external") ? Math.round(speed.gen) + " tok/s" : providerState(pick)) + (app.providers.length > 1 ? " · " + (app.providers.length - 1) + " more" : "");
  }
  const mini = s("svg", { class: "mini", viewBox: "0 0 48 20", "aria-hidden": "true" });
  const max = Math.max(1e-9, ...series.map((value) => value || 0));
  series.forEach((value, index) => {
    if (value == null) return;
    const height = Math.max(2, (value / max) * 20);
    mini.append(s("rect", { class: index === series.length - 1 ? "now" : "hist", x: (index * 2).toFixed(1), y: (20 - height).toFixed(1), width: 1.3, height: height.toFixed(1), rx: 0.6 }));
  });
  $("model-card").replaceChildren(h("span", { class: "tile" + tone }, icon(glyph)), h("span", { class: "m1", text: first }), h("span", { class: "m2", text: second }), series.some((value) => value != null) ? mini : null);
}
/** "Signed in until 18:42": when this browser's session ends, or "" when that is not known. */
function sessionEnds() {
  const ends = app.session ? when(app.session.expires) : null;
  if (!ends) return "";
  return "Signed in until " + (ends.toDateString() === new Date().toDateString() ? hhmm(ends) : dateTime(ends));
}
async function signOut() {
  if (app.signedOut) return;
  try {
    const response = await fetch("/signout", { method: "POST", credentials: "same-origin", cache: "no-store" });
    if (response.ok || response.status === 401) showSignedOut();
    else toast("Could not sign out (HTTP " + response.status + ").", "error");
  } catch (error) {
    toast("Could not sign out: the web app is not answering.", "error");
  }
}
function showSignedOut() {
  if (app.signedOut) return;
  app.signedOut = true;
  if (app.timer) clearTimeout(app.timer);
  app.timer = null;
  if (app.view) closeView(app.view);
  for (const sheet of sheets.slice()) sheet.close();
  closeMenu();
  document.body.classList.remove("show-side", "rail-open");
  $("app").hidden = true;
  $("gate").hidden = false;
  document.title = "Groundstop";
}

// ---------- models ----------
let modelSheet = null;
function openModels() {
  if (modelSheet && !modelSheet.closed) return;
  const sheet = openSheet({ title: "Models", icon: icon("chip"), wide: true, onClose: () => { clearInterval(sheet.logTimer); modelSheet = null; } });
  modelSheet = sheet;
  sheet.list = h("div", { class: "targets" });
  sheet.body.append(h("p", { class: "dim small", text: "The models and providers this daemon knows. Each model on this computer has an address of its own; one that does not fit beside those running asks to stop them. Providers at one address take turns: starting one switches from the one that runs. A sandbox that names no provider uses the one that runs, or the default when none or several run, and reaches it through the seal and nothing else." }), sheet.list);
  sheet.shown = {};
  sheet.logs = new Set();
  sheet.logData = {};
  // An open log follows the server: what it printed since is read every two seconds.
  sheet.logTimer = setInterval(() => { sheet.logs.forEach((name) => loadServerLog(sheet, name)); }, 2000);
  loadRecipes(sheet);
  renderModels();
  tickNow();
}
/** Reads the model recipes (groundstop model ls): their last checks, and the ones not downloaded yet. */
async function loadRecipes(sheet) {
  try {
    const answer = obj(await api("GET", "/api/v1/models"));
    sheet.recipes = arr(answer.models).filter((m) => m && m.recipe && typeof m.recipe.id === "string");
  } catch (error) {
    sheet.recipes = [];
  }
  if (!sheet.closed) { sheet.shown = {}; renderModels(); }
}
/** Starts the download of a model that is not a provider yet. */
async function pullModel(id) {
  if (app.providerBusy[id]) return;
  app.providerBusy[id] = "download";
  renderSoon();
  try {
    await api("POST", "/api/v1/models/" + encodeURIComponent(id) + "/pull", undefined, "download");
  } catch (error) {
    fail(error);
  }
  delete app.providerBusy[id];
  if (modelSheet) loadRecipes(modelSheet);
  tickNow();
}
/** The last check of a model (groundstop model check), as a chip. */
function checkChip(m) {
  const ms = m && m.recipe ? obj(m.recipe.measured) : {};
  if (!Object.keys(ms).length) return null;
  const speed = num(obj(ms.speeds).decode_tok_s);
  const failed = arr(ms.checks).filter((c) => c && c.passed !== true).map((c) => str(c.name));
  return h("span", { class: "chip " + (ms.passed === true ? "have" : "no"), title: "Checked " + str(ms.when) + " on " + str(ms.runtime) + (failed.length ? "; failed: " + failed.join(", ") : ""),
    text: (ms.passed === true ? "checked" : "check failed") + (speed ? " · " + Math.round(speed) + " tok/s" : "") });
}
/** Reads the end of a model server's output into the sheet. */
async function loadServerLog(sheet, name) {
  if (sheet.closed || sheet.logLoading === name) return;
  sheet.logLoading = name;
  let data;
  try {
    const answer = obj(await api("GET", "/api/v1/providers/" + encodeURIComponent(name) + "/log?max=65536"));
    data = { text: str(answer.text), path: str(answer.path), running: answer.running === true, size: int(answer.size) };
  } catch (error) {
    data = { error: error.code === "not_found" ? str(error.message) : "Could not read the log: " + str(error.message) };
  }
  if (sheet.logLoading === name) sheet.logLoading = null;
  if (sheet.closed) return;
  sheet.logData[name] = data;
  renderModels();
}
/** Starts a provider; when another one's server runs at its address, asks before switching. */
async function startProvider(p) {
  if (p.served_by) {
    const yes = await confirmBox("Switch models?", "The model server of " + p.served_by + " runs at " + clip(str(p.base_url), 200) + ". Switching stops it and starts " + (str(p.label) || p.name) + " there. Agents that are working lose their model until it has loaded.", "Switch");
    if (!yes) return;
    return providerAction(p.name, "start?switch=true");
  }
  return providerAction(p.name, "start");
}
/** Whether a model fits this computer's memory: the GPU can wire about three quarters of it. */
function fitChip(need) {
  const host = app.overview ? obj(app.overview.host) : {};
  const mem = num(host.memory_bytes);
  const want = num(need);
  if (!mem || !want) return null;
  const budget = mem * (mem > 36e9 ? 0.75 : 0.67);
  const word = want <= budget * 0.85 ? ["ok", "fits"] : want <= budget ? ["tight", "tight"] : ["no", "too big"];
  return h("span", { class: "chip " + word[0], title: "Needs about " + bytes(want) + " of memory; this computer has " + bytes(mem) + ".", text: word[1] });
}
function renderModels() {
  const sheet = modelSheet;
  if (!sheet || sheet.closed) return;
  const list = app.providers;
  const recipes = arr(sheet.recipes);
  if (!changed(sheet.shown, "list", [list, recipes, app.providerBusy, Array.from(sheet.logs), sheet.logData, Boolean(app.overview), has("download")])) return;
  const recipeOf = (p) => recipes.find((m) => m.recipe.id === str(p.recipe)) || null;
  // Models with no files here yet are not providers; they are offered for download.
  const absent = recipes.filter((m) => !list.some((p) => p.name === m.recipe.id)).map((m) => {
    const busy = app.providerBusy[m.recipe.id] || "";
    const r = m.recipe;
    const button = h("button", { class: "btn sm primary", type: "button", disabled: Boolean(busy) }, icon("down"), "Download · " + bytes(m.bytes));
    button.addEventListener("click", () => pullModel(r.id));
    return h("div", { class: "target" },
      h("span", { class: "tile" }, icon("chip")),
      h("div", { class: "tmain" },
        h("div", { class: "tname" }, h("b", { text: clip(str(r.label) || r.id, 120) }), h("span", { class: "dim mono small", text: " " + r.id + " · " + str(r.runtime) }),
          h("span", { class: "chip", text: "not downloaded" }), fitChip(m.memory_bytes)),
        str(r.note) ? h("div", { class: "d", text: clip(str(r.note), 400) }) : null,
        h("div", { class: "d", text: "Files are checked against their checksums as they arrive; its runtime is installed with it. Or: groundstop model pull " + r.id })),
      h("div", { class: "go" }, has("download") ? button : null));
  });
  if (!list.length && absent.length) {
    sheet.list.replaceChildren(...absent);
    return;
  }
  if (!list.length) {
    sheet.list.replaceChildren(h("div", { class: "nothing", text: app.providersLoaded ? "No model providers are configured. Add one in the host configuration, or with: groundstop provider add" : app.providersError || "Loading…" }));
    return;
  }
  sheet.list.replaceChildren(...list.map((p) => {
    const busy = app.providerBusy[p.name] || "";
    const ours = Array.isArray(p.command) && p.command.length > 0;
    const dl = obj(p.download);
    // Whether the files are there means something only for a provider that names them.
    const named = Object.keys(dl).length > 0;
    const missingFiles = named && p.installed !== true;
    const metrics = obj(p.metrics);
    const active = p.state === "ready" || p.state === "starting" || p.state === "external";
    const tone = p.state === "ready" || p.state === "external" || p.state === "remote" ? "ok" : p.state === "starting" ? "busy" : "";
    const buttons = [];
    const running = dl.state === "running";
    if (p.downloadable === true && has("download")) {
      if (running) buttons.push(h("button", { class: "btn sm", type: "button", disabled: Boolean(busy), text: "Stop download", on: { click: () => providerAction(p.name, "download/cancel") } }));
      else if (p.installed !== true) {
        const resume = int(dl.bytes_done) > 0 && dl.state !== "done";
        buttons.push(h("button", { class: "btn sm primary", type: "button", disabled: Boolean(busy) }, icon("down"), (resume ? "Resume" : "Download") + (int(dl.bytes_total) ? " · " + bytes(dl.bytes_total) : "")));
        buttons[buttons.length - 1].addEventListener("click", () => providerAction(p.name, "download"));
      }
    }
    if (ours && p.state === "stopped") buttons.push(h("button", { class: "btn sm" + (missingFiles || p.served_by ? "" : " primary"), type: "button", disabled: Boolean(busy) || missingFiles || running, title: missingFiles ? "Its files are not all there yet" : p.served_by ? "Stops " + p.served_by + " and starts this one at the same address" : "", text: busy.startsWith("start") ? (p.served_by ? "Switching…" : "Starting…") : p.served_by ? "Switch to this" : "Start", on: { click: () => startProvider(p) } }));
    else if (ours && (p.state === "ready" || p.state === "starting")) buttons.push(h("button", { class: "btn sm", type: "button", disabled: Boolean(busy), text: busy === "stop" ? "Stopping…" : "Stop", on: { click: () => providerAction(p.name, "stop") } }));
    const facts = [p.remote ? "remote" : "", clip(str(p.base_url), 200), p.pid ? "pid " + p.pid : "", p.started && active ? "up " + ago(p.started) : ""].filter(Boolean);
    const title = str(p.label) || str(p.model) || p.name;
    const sub = [p.name, str(p.label) ? str(p.model) : ""].filter(Boolean).join(" · ");
    const state = p.served_by ? "Stopped · " + clip(str(p.served_by), 60) + " runs at this address" : providerState(p);
    const node = h("div", { class: "target" + (active ? " active" : "") },
      h("span", { class: "tile " + tone }, icon("chip")),
      h("div", { class: "tmain" },
        h("div", { class: "tname" }, h("b", { text: clip(title, 120) }), h("span", { class: "dim mono small", text: " " + clip(sub, 120) }),
          p.default === true ? h("span", { class: "chip", title: "A sandbox that names no model uses this one when none, or several, run ([models] default in config.toml)", text: "default" }) : null,
          named && p.installed === true ? h("span", { class: "chip have", text: "installed" }) : named ? h("span", { class: "chip", text: "not installed" }) : null,
          fitChip(p.memory_bytes), checkChip(recipeOf(p))),
        str(p.note) ? h("div", { class: "d", text: clip(str(p.note), 400) }) : null,
        str(p.problem) && p.installed === true ? h("div", { class: "d crit", text: "Can't start: " + clip(str(p.problem), 300) }) : null,
        h("div", { class: "d", text: state + (facts.length ? " · " + facts.join(" · ") : "") + (num(p.memory_bytes) ? " · needs about " + bytes(p.memory_bytes) : "") })),
      h("div", { class: "go" }, buttons));
    if (Object.keys(metrics).length) {
      const parts = [
        num(metrics.tokens_per_second) != null ? "writes " + metrics.tokens_per_second.toFixed(1) + " tok/s" : "",
        num(metrics.prompt_tokens_per_second) != null ? "reads prompts at " + Math.round(metrics.prompt_tokens_per_second) + " tok/s" : "",
        compact(metrics.tokens_generated) + " generated", compact(metrics.tokens_prompt) + " prompt", num(metrics.tokens_cached) != null ? compact(metrics.tokens_cached) + " cached" : "",
        num(metrics.requests_processing) != null ? metrics.requests_processing + " running" : "", num(metrics.requests_deferred) ? metrics.requests_deferred + " waiting" : "",
      ].filter(Boolean);
      node.append(h("div", { class: "metrics mono small", text: parts.join(" · ") }));
    }
    if (dl.state && dl.state !== "idle") {
      const total = int(dl.bytes_total), done = int(dl.bytes_done);
      const pct = total ? Math.min(1, done / total) : 0;
      const eta = num(dl.eta_seconds);
      const words = dl.state === "running" ? [bytes(done) + (total ? " of " + bytes(total) : ""), total ? Math.floor(pct * 100) + "%" : "", num(dl.bytes_per_second) ? bytes(dl.bytes_per_second) + "/s" : "", eta != null ? dur(eta * 1000) + " left" : ""]
        : dl.state === "done" ? ["Downloaded" + (total ? " · " + bytes(total) : "")]
        : dl.state === "failed" ? ["Failed" + (dl.error ? ": " + clip(str(dl.error), 400) : "") + (done ? " · " + bytes(done) + " kept; Resume picks up from there" : "")] : [];
      node.append(h("div", { class: "dl" }, dl.state === "running" || (dl.state === "failed" && total) ? meter(pct, dl.state === "failed" ? "crit" : "ion") : null,
        h("div", { class: "row small" + (dl.state === "failed" ? " crit" : "") }, words.filter(Boolean).join(" · "))));
    }
    if (p.log) {
      const open = sheet.logs.has(p.name);
      const toggle = h("button", { class: "textbtn", type: "button", text: open ? "Hide the log" : "Show the log", on: { click: () => {
        if (open) { sheet.logs.delete(p.name); delete sheet.logData[p.name]; } else { sheet.logs.add(p.name); loadServerLog(sheet, p.name); }
        renderModels();
      } } });
      const data = sheet.logData[p.name];
      const old = data && !data.error && !data.running ? h("div", { class: "dim small", text: "Not running: this is the output of its last run." }) : null;
      const pre = open ? h("pre", { class: "term", text: !data ? "Loading…" : data.error ? data.error : clip(data.text, 70000) || "No output yet." }) : null;
      node.append(h("div", { class: "logwrap" }, toggle, h("span", { class: "dim small mono", text: " " + clip(str(p.log), 300) }), open ? old : null, pre));
      // The end of a log is what matters: keep it in view, unless it was scrolled up to read.
      if (pre) {
        const was = sheet.logScroll && sheet.logScroll[p.name];
        requestAnimationFrame(() => { pre.scrollTop = was && !was.atEnd ? was.top : pre.scrollHeight; });
        pre.addEventListener("scroll", () => {
          sheet.logScroll = sheet.logScroll || {};
          sheet.logScroll[p.name] = { top: pre.scrollTop, atEnd: pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 8 };
        });
      }
    }
    return node;
  }), ...absent);
}
async function providerAction(name, action) {
  if (!name || app.providerBusy[name]) return;
  app.providerBusy[name] = action;
  renderSoon();
  try {
    const answer = await api("POST", "/api/v1/providers/" + encodeURIComponent(name) + "/" + action, undefined, action.startsWith("download") ? "download" : undefined);
    if (answer && typeof answer.name === "string") app.providers = app.providers.map((p) => (p.name === answer.name ? answer : p));
  } catch (error) {
    if (error.code === "not_downloadable") toast("This provider has no download command in the host configuration.", "error");
    else fail(error);
  }
  delete app.providerBusy[name];
  if (modelSheet) { modelSheet.shown = {}; loadRecipes(modelSheet); }
  tickNow();
}

// ---------- settings: appearance, notifications, health, leftovers ----------
function openSettings() {
  const v = { kind: "settings", shown: {}, closed: false, removing: new Set() };
  v.appearance = h("div", { class: "setgrid" });
  v.notify = h("div");
  v.naming = h("div");
  v.hostAgents = h("div");
  v.health = h("div");
  v.left = h("div");
  v.about = h("dl", { class: "kv" });
  v.signin = h("div");
  v.keys = h("div", { class: "keys" });
  v.root = h("section", { class: "view" }, h("div", { class: "ov" }, h("div", { class: "ov-inner narrow" },
    h("div", { class: "ov-top" }, h("button", { class: "icon side-toggle", type: "button", "aria-label": "Show sandboxes", "data-side": true }, icon("side")), h("h1", { class: "page-h", text: "Settings" })),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("sun"), "Appearance"), v.appearance),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("bell"), "Notifications"), v.notify),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("pen"), "Naming"), v.naming),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("warn"), "Agents on this computer"), v.hostAgents),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("shield"), "Health", h("span", { class: "aside" }, h("button", { class: "btn sm ghost", type: "button", text: "Check again", on: { click: () => { app.doctorAt = 0; loadDoctor().then(renderSoon); } } }))), v.health),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("disk"), "Left behind"), v.left),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("chip"), "Models", h("span", { class: "aside" }, h("button", { class: "btn sm", type: "button", text: "Open models", on: { click: openModels } })))),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("key"), "Keyboard"), v.keys),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("lock"), "Signed in"), v.signin),
    h("section", { class: "card" }, h("h2", { class: "isec" }, icon("info"), "About"), v.about))));
  $("stage").replaceChildren(v.root);
  v.keys.append(shortcutList());
  if (has("doctor")) { app.doctorAt = 0; loadDoctor().then(renderSoon); }
  loadHostSettings(v);
  return v;
}
const NAMING = {
  model: { label: "Model", desc: "Each new sandbox's own model gives it a short title from its task or your first message. A model that is not running is not started for it." },
  task: { label: "First words", desc: "Each new sandbox is named after the first words of its task or your first message, with no model call." },
  folder: { label: "Folder", desc: "Each new sandbox keeps its project folder's name." },
};
async function loadHostSettings(v) {
  try { v.settings = await api("GET", "/api/v1/host/settings", undefined, "settings"); v.settingsError = ""; }
  catch (error) { v.settings = null; v.settingsError = error.missing ? "" : error.message; }
  renderSoon();
}
async function setNaming(v, mode) {
  if (v.savingNaming || !v.settings || v.settings.naming === mode) return;
  v.savingNaming = mode;
  renderSoon();
  try {
    v.settings = await api("PUT", "/api/v1/host/settings", { naming: mode }, "settings");
    toast(mode === "model" ? "New sandboxes are named by their model." : mode === "task" ? "New sandboxes are named after their first words." : "New sandboxes keep their folder's name.", "good");
  } catch (error) { fail(error, "Not changed"); }
  v.savingNaming = "";
  renderSoon();
}
/**
 * Turns agents on this computer on or off ([host_agents] in config.toml, SPEC 14.1). On asks
 * first, with the daemon's warning; off asks nothing.
 */
async function setHostAgents(v, on) {
  if (v.savingHost || !v.settings) return;
  if (on) {
    const warning = str(obj(v.settings.host_agents_status).warning) || "An agent run this way is not in a sandbox: it acts with your rights, on any of your files and accounts.";
    if (!(await confirmBox("Allow agents on this computer?", warning + " Each such sandbox still asks you, with this warning, every time it starts.", "Allow agents on this computer", true, { cancelFirst: true }))) return;
    if (v.closed) return;
  }
  v.savingHost = on ? "on" : "off";
  renderSoon();
  try {
    v.settings = await api("PUT", "/api/v1/host/settings", { host_agents: on }, "settings");
    // The seal menu of a new sandbox reads the setting from the version answer: keep that in step
    // now rather than at its next poll.
    if (app.version && v.settings && v.settings.host_agents_status) app.version = Object.assign({}, app.version, { host_agents: v.settings.host_agents_status });
    toast(on ? "Agents on this computer are allowed. Each one still asks before it starts." : "Agents on this computer are off: none can start.", "good");
  } catch (error) { fail(error, "Not changed"); }
  v.savingHost = "";
  renderSoon();
}
function segmented(name, options, current, pick) {
  return h("div", { class: "pills", role: "radiogroup", "aria-label": name }, options.map((option) => h("button", { type: "button", role: "radio", "aria-checked": String(option[0] === current), class: option[0] === current ? "on" : "", text: option[1], on: { click: () => pick(option[0]) } })));
}
function renderSettings(v) {
  const theme = store.get("groundstop-theme") || "system";
  const density = store.get("groundstop-density") || "comfortable";
  if (changed(v.shown, "appearance", [theme, density])) {
    v.appearance.replaceChildren(
      h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "Theme" }), h("span", { text: "Graphite at night, Bone by day, or follow the system." })),
        segmented("Theme", [["system", "System"], ["dark", "Dark"], ["light", "Light"]], theme, (value) => { setTheme(value); renderSoon(); })),
      h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "Density" }), h("span", { text: "Compact fits more steps and rows on the screen." })),
        segmented("Density", [["comfortable", "Comfortable"], ["compact", "Compact"]], density, (value) => { setDensity(value); renderSoon(); })));
  }
  const supported = typeof Notification === "function";
  const permission = supported ? Notification.permission : "unsupported";
  const on = store.get("groundstop-notify") === "on";
  if (changed(v.shown, "notify", [permission, on])) {
    const button = h("button", { class: "switch", type: "button", role: "switch", "aria-checked": String(on && permission === "granted"), "aria-label": "Desktop notifications", disabled: !supported || permission === "denied" });
    button.addEventListener("click", async () => {
      if (on) { store.set("groundstop-notify", null); renderSoon(); return; }
      let answer = permission;
      if (answer !== "granted") { try { answer = await Notification.requestPermission(); } catch (error) { answer = "denied"; } }
      if (answer === "granted") { store.set("groundstop-notify", "on"); toast("Notifications on.", "good"); }
      else toast("The browser did not allow notifications.", "error");
      v.shown.notify = null;
      renderSoon();
    });
    v.notify.replaceChildren(h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "Tell me when an agent finishes or asks" }),
      h("span", { text: !supported ? "This browser has no desktop notifications. The tab title still counts what waits." : permission === "denied" ? "The browser blocks notifications for this page; allow them in its site settings." : "Only while this page is in the background or on another sandbox. The tab title always shows a count." })), button));
  }
  const naming = v.settings && own(NAMING, v.settings.naming) ? v.settings.naming : "";
  if (changed(v.shown, "naming", [naming, v.savingNaming, v.settingsError, has("settings")])) {
    if (!has("settings")) v.naming.replaceChildren(h("div", { class: "nothing", text: "The running daemon is older than this page and names sandboxes after the first words of their task. Restart it to choose." }));
    else if (v.settingsError) v.naming.replaceChildren(h("div", { class: "nothing", text: v.settingsError }));
    else if (!naming) v.naming.replaceChildren(h("div", { class: "nothing", text: "Loading…" }));
    else {
      const pills = segmented("Naming", Object.keys(NAMING).map((mode) => [mode, NAMING[mode].label]), v.savingNaming || naming, (mode) => setNaming(v, mode));
      v.naming.replaceChildren(h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "Name new sandboxes" }),
        h("span", { text: NAMING[v.savingNaming || naming].desc + " A name you give always stays." })), pills),
        h("p", { class: "dim small", text: "Kept in the host's config.toml as the [naming] table, so the CLI and every browser follow it." }));
    }
  }
  // Agents on this computer: a daemon that does not know the setting leaves it out of its answer.
  const hs = v.settings;
  const hostKnown = Boolean(hs) && typeof hs.host_agents === "boolean";
  const hostStatus = hs ? obj(hs.host_agents_status) : {};
  if (changed(v.shown, "hostAgents", [Boolean(hs), hostKnown, hostKnown && hs.host_agents, hostStatus, v.savingHost, v.settingsError, has("settings")])) {
    if (!has("settings") || (hs && !hostKnown)) v.hostAgents.replaceChildren(h("div", { class: "nothing", text: "The running daemon is older than this page and runs every agent in a sandbox. Restart it to choose." }));
    else if (v.settingsError) v.hostAgents.replaceChildren(h("div", { class: "nothing", text: v.settingsError }));
    else if (!hs) v.hostAgents.replaceChildren(h("div", { class: "nothing", text: "Loading…" }));
    else {
      const on = v.savingHost ? v.savingHost === "on" : hs.host_agents === true;
      const button = h("button", { class: "switch", type: "button", role: "switch", "aria-checked": String(on), "aria-label": "Agents on this computer", disabled: Boolean(v.savingHost) });
      button.addEventListener("click", () => setHostAgents(v, hs.host_agents !== true));
      v.hostAgents.replaceChildren(
        h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "Let a sandbox run its agent on this computer" }),
          h("span", { text: on
            ? "On: a new sandbox's seal menu offers “On this computer”. Such an agent is not in a sandbox: it has your rights and works in the folder itself, and every start asks you first."
            : "Off: every agent runs in a sandbox. Turned on, a new sandbox may instead run its agent on this computer, with your rights, in the folder itself. Each start asks you first." })), button),
        on && hostStatus.ready !== true && str(hostStatus.problem) ? alertBox("warn", "This computer cannot run one yet: " + clip(str(hostStatus.problem), 600)) : null,
        h("p", { class: "dim small", text: "Kept in the host's config.toml as the [host_agents] table, so the CLI and every browser follow it." }));
    }
  }
  const d = app.doctor;
  if (changed(v.shown, "health", [d, has("doctor")])) {
    if (!has("doctor")) v.health.replaceChildren(h("div", { class: "nothing", text: "This daemon does not report its checks here yet. Run: groundstop doctor" }));
    else if (!d) v.health.replaceChildren(h("div", { class: "nothing", text: "Checking…" }));
    else {
      const checks = arr(d.checks).filter((check) => check && typeof check === "object");
      const bad = checks.filter((check) => check.ok === false), good = checks.filter((check) => check.ok !== false);
      v.health.replaceChildren(
        bad.length ? h("div", { class: "checks" }, bad.map((check) => h("div", { class: "check-row bad" }, icon("warn"),
          h("div", null, h("b", { text: clip(str(check.name), 120) }), h("div", { class: "soft small", text: clip(str(check.detail), 1000) }),
            check.fix ? h("div", { class: "fix" }, h("span", { class: "dim small", text: "Fix: " }), h("code", { class: "wrap", text: clip(str(check.fix), 1000) }), copyButton(() => str(check.fix), "Fix")) : null))))
          : h("div", { class: "allgood" }, icon("check"), h("span", { text: "Every check passes." })),
        good.length ? h("details", { class: "fold" }, h("summary", { text: plural(good.length, "check") + " pass" }),
          h("div", { class: "checks" }, good.map((check) => h("div", { class: "check-row" }, icon("check"), h("div", null, h("b", { text: clip(str(check.name), 120) }), h("div", { class: "dim small", text: clip(str(check.detail), 600) })))))) : null);
    }
  }
  if (changed(v.shown, "left", [d ? d.leftovers : null, Array.from(v.removing)])) {
    const left = d ? arr(d.leftovers).filter((entry) => entry && typeof entry === "object" && (typeof entry.id === "string" || typeof entry.id === "number")) : [];
    const total = left.reduce((sum, entry) => sum + int(entry.bytes), 0);
    v.left.replaceChildren(
      h("p", { class: "dim small", text: left.length ? plural(left.length, "thing") + " from earlier runs that nothing uses" + (total ? ", " + bytes(total) + " in all" : "") + ". Removing one deletes it for good." : "Nothing left behind." }),
      left.length ? h("div", { class: "leftovers" }, left.slice(0, 200).map((entry) => {
        const id = str(entry.id);
        const remove = h("button", { class: "btn sm", type: "button", disabled: v.removing.has(id), text: v.removing.has(id) ? "Removing…" : "Remove" });
        remove.addEventListener("click", () => removeLeftover(v, entry));
        return h("div", { class: "left" }, h("span", { class: "lm" }, h("div", { class: "nm", text: clip(str(entry.kind), 60) + (entry.pid ? " · process " + int(entry.pid) : "") }),
          h("div", { class: "tk", text: clip(str(entry.detail), 400) }), entry.path ? h("div", { class: "tk mono", text: clip(str(entry.path), 400) }) : null),
          h("span", { class: "num", text: num(entry.bytes) ? bytes(entry.bytes) : "" }), remove);
      })) : null);
  }
  const ends = sessionEnds();
  if (changed(v.shown, "signin", [ends])) {
    v.signin.replaceChildren(h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: ends || "Signed in" }),
      h("span", { text: "Or until this browser closes. Sign out ends this browser's session only; to end every session, run: groundstop web stop" })),
      h("button", { class: "btn sm", type: "button", text: "Sign out", on: { click: signOut } })));
  }
  const ses = obj(app.session), version = obj(app.version), o = app.overview ? obj(app.overview.daemon) : {};
  if (changed(v.shown, "about", [ses, version, o])) {
    const rows = [["Daemon", str(version.daemon) || str(o.version)], ["API", str(version.api) || str(o.api)], ["Driver", str(version.driver) || str(o.driver) || "none"], ["Isolation", str(version.isolation) || str(o.isolation)],
      ["Web app", str(ses.helper)], ["State folder", str(ses.state_dir) || str(o.state_dir)], o.uptime_seconds != null ? ["Daemon up", dur(int(o.uptime_seconds) * 1000)] : null].filter((row) => row && row[1]);
    v.about.replaceChildren(...rows.flatMap((row) => [h("dt", { text: row[0] }), h("dd", { class: "mono", text: clip(row[1], 400) })]));
  }
}
async function removeLeftover(v, entry) {
  const id = str(entry.id);
  const what = clip(str(entry.kind) || "leftover", 40) + (entry.path ? " at " + clip(str(entry.path), 200) : "");
  if (!(await confirmBox("Remove this " + clip(str(entry.kind) || "leftover", 40) + "?", "The " + what + (num(entry.bytes) ? " (" + bytes(entry.bytes) + ")" : "") + " is deleted for good" + (entry.pid ? ", and the process still running on it is stopped" : "") + ". This cannot be undone.", "Remove", true))) return;
  v.removing.add(id);
  renderSoon();
  try {
    await api("DELETE", "/api/v1/leftovers/" + encodeURIComponent(id), undefined, "leftovers");
    toast("Removed.", "good");
  } catch (error) { fail(error, "Not removed"); }
  v.removing.delete(id);
  app.doctorAt = 0;
  await loadDoctor();
  renderSoon();
}

// ---------- theme and density ----------
function setTheme(value) {
  const root = document.documentElement;
  if (value === "light" || value === "dark") { root.setAttribute("data-theme", value); store.set("groundstop-theme", value); }
  else { root.removeAttribute("data-theme"); store.set("groundstop-theme", null); }
  drawThemeButton();
}
const currentTheme = () => {
  const set = document.documentElement.getAttribute("data-theme");
  if (set === "light" || set === "dark") return set;
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
};
function drawThemeButton() { $("theme").replaceChildren(icon(currentTheme() === "light" ? "moon" : "sun")); }
function setDensity(value) {
  document.body.classList.toggle("compact", value === "compact");
  store.set("groundstop-density", value === "compact" ? "compact" : null);
}

// ---------- the command palette ----------
function paletteEntries() {
  const view = app.view;
  const sb = view && view.kind === "sandbox" ? view : null;
  const entries = [
    { icon: "grid", label: "Overview", hint: "O", run: () => go("/") },
    { icon: "plus", label: "New sandbox", hint: "N", run: () => newSandbox() },
    { icon: "chip", label: "Models", hint: "M", run: () => openModels() },
    { icon: "gear", label: "Settings", hint: ",", run: () => go("/settings") },
    { icon: currentTheme() === "light" ? "moon" : "sun", label: "Switch to " + (currentTheme() === "light" ? "dark" : "light"), run: () => setTheme(currentTheme() === "light" ? "dark" : "light") },
    { icon: "list", label: document.body.classList.contains("compact") ? "Comfortable density" : "Compact density", run: () => setDensity(document.body.classList.contains("compact") ? "comfortable" : "compact") },
    { icon: "key", label: "Keyboard shortcuts", hint: "?", run: () => showHelp() },
    { icon: "lock", label: "Sign out of this browser", run: () => signOut() },
  ];
  if (sb && sb.sb) {
    const running = alive(sb.sb);
    // An agent on this computer has no seal to change and no changes to review: it works in the folder itself.
    const onHost = isHostAgent(sb.sb);
    entries.push(
      { icon: "search", label: "Search this conversation", hint: "F", run: () => openSearch(sb) },
      { icon: "side", label: "Show or hide details", hint: ".", run: () => toggleRail() },
      onHost ? { icon: "warn", label: "What this agent can reach", run: () => showRail(sb, "seal") } : { icon: "shield", label: "Seal and network log", run: () => showRail(sb, "seal") });
    if (!onHost) entries.push({ icon: "folder", label: "Files: review changes", run: () => showRail(sb, "files") });
    entries.push({ icon: "spark", label: "Agent: thinking, context, usage", run: () => showRail(sb, "agent") });
    if (has("name")) entries.push({ icon: "pen", label: "Rename this sandbox", run: () => renameSandbox(sb) });
    if (running && sb.sb.state === "working") entries.push({ icon: "stop", label: "Stop the turn", hint: "Esc", run: () => abortTurn(sb) });
    if (running && approvalsOf(sb.sb).length) {
      entries.push({ icon: "check", label: "Approve what it asks", run: () => answerFirst(sb, true) }, { icon: "x", label: "Deny what it asks", run: () => answerFirst(sb, false) });
    }
    if (running && has("collect") && !onHost) entries.push({ icon: "sync", label: "Collect changes now", run: () => collectNow(sb) });
    for (const level of THINK_LEVELS) if (running && has("thinking") && str(sb.sb.thinking) !== level) entries.push({ icon: "spark", label: "Thinking: " + THINK[level].label, run: () => setThinking(sb, level) });
    entries.push(running ? { icon: "power", label: "Stop the sandbox", run: () => sandboxAction(sb, "stop") } : { icon: "power", label: "Start the sandbox", run: () => sandboxAction(sb, "start") });
  }
  for (const group of sideOrder()) {
    for (const entry of group[1]) {
      entries.push({ icon: seal(netMode(entry), entry.state, 16), label: sandboxName(entry), hint: group[0] + (entry.project ? " · " + baseName(str(entry.project)) : ""), sandbox: true, run: () => go("/sandboxes/" + entry.id) });
    }
  }
  return entries;
}
/** Every letter of the query in order: a cheap fuzzy match, scored by how tight it is. */
function fuzzy(query, text) {
  if (!query) return 1;
  const q = query.toLowerCase(), t = text.toLowerCase();
  const at = t.indexOf(q);
  if (at >= 0) return 1000 - at;
  let i = 0, gaps = 0, last = -1;
  for (let j = 0; j < t.length && i < q.length; j++) {
    if (t[j] === q[i]) { if (last >= 0) gaps += j - last - 1; last = j; i++; }
  }
  return i === q.length ? 500 - gaps : 0;
}
function openPalette() {
  if (sheets.some((sheet) => sheet.palette)) return;
  closeMenu();
  const sheet = openSheet({ title: "Go to, or do", small: true });
  sheet.palette = true;
  sheet.root.classList.add("palette");
  const input = h("input", { type: "text", placeholder: "Type a sandbox or an action", "aria-label": "Type a sandbox or an action", autocomplete: "off", spellcheck: "false", role: "combobox", "aria-expanded": "true", "aria-controls": "pal-list" });
  const list = h("div", { class: "pal-list", id: "pal-list", role: "listbox" });
  sheet.body.append(input, list, h("div", { class: "dim small pal-foot", text: "↑↓ to move · Enter to pick · Esc to close" }));
  const all = paletteEntries();
  let shown = [];
  let at = 0;
  const draw = () => {
    const q = input.value.trim();
    shown = all.map((entry) => [entry, fuzzy(q, entry.label + " " + (entry.hint || "")) + (entry.sandbox && q ? 1 : 0)]).filter((pair) => pair[1] > 0).sort((a, b) => (q ? b[1] - a[1] : 0)).map((pair) => pair[0]).slice(0, 40);
    at = Math.min(at, Math.max(0, shown.length - 1));
    list.replaceChildren(...(shown.length ? shown.map((entry, index) => {
      const row = h("button", { type: "button", role: "option", "aria-selected": String(index === at), class: "pal-row" + (index === at ? " on" : "") },
        entry.icon instanceof Node ? entry.icon : icon(entry.icon), h("span", { class: "pl", text: entry.label }), entry.hint ? h("span", { class: "ph", text: entry.hint }) : null);
      row.addEventListener("click", () => { sheet.close(); entry.run(); });
      row.addEventListener("mousemove", () => { if (at !== index) { at = index; draw(); } });
      return row;
    }) : [h("div", { class: "nothing", text: "Nothing matches." })]));
    const on = list.querySelector(".on");
    if (on && typeof on.scrollIntoView === "function") on.scrollIntoView({ block: "nearest" });
  };
  input.addEventListener("input", () => { at = 0; draw(); });
  input.addEventListener("keydown", (event) => {
    if (event.key === "ArrowDown") { event.preventDefault(); at = Math.min(shown.length - 1, at + 1); draw(); }
    else if (event.key === "ArrowUp") { event.preventDefault(); at = Math.max(0, at - 1); draw(); }
    else if (event.key === "Enter") { event.preventDefault(); const entry = shown[at]; if (entry) { sheet.close(); entry.run(); } }
  });
  draw();
  setTimeout(() => input.focus(), 0);
}

// ---------- keyboard ----------
const SHORTCUTS = [
  ["⌘K / Ctrl-K", "Go to a sandbox, or run an action"], ["N", "New sandbox"], ["O", "Overview"], ["M", "Models"], [",", "Settings"],
  ["/", "Write a message"], ["[  ]", "Previous or next sandbox"], ["F", "Search the conversation"], [".", "Show or hide details"],
  ["Esc", "Stop the agent's turn, from an empty composer; close what is open"], ["?", "This list"],
];
function shortcutList() {
  return h("dl", { class: "kv keys" }, SHORTCUTS.flatMap((entry) => [h("dt", null, h("kbd", { text: entry[0] })), h("dd", { text: entry[1] })]));
}
function showHelp() {
  if (sheets.some((sheet) => sheet.help)) return;
  const sheet = openSheet({ title: "Keyboard shortcuts", icon: icon("key"), small: true });
  sheet.help = true;
  sheet.body.append(shortcutList());
}
function newSandbox() {
  if (!app.view || app.view.kind !== "new") go("/new");
  const v = app.view;
  if (v && v.kind === "new") (v.attached && !v.path.value.trim() ? v.path : v.task).focus();
}
function stepSandbox(by) {
  const order = sideOrder().flatMap((group) => group[1]);
  if (!order.length) return;
  const current = app.view && app.view.kind === "sandbox" ? order.findIndex((sb) => sb.id === app.view.id) : -1;
  const next = order[(current + by + order.length) % order.length] || order[0];
  go("/sandboxes/" + next.id);
}
document.addEventListener("keydown", (event) => {
  if (app.signedOut) return;
  if ((event.metaKey || event.ctrlKey) && !event.altKey && (event.key === "k" || event.key === "K")) { event.preventDefault(); openPalette(); return; }
  if (event.key === "Escape") {
    if (openMenu || sheets.length) return;
    document.body.classList.remove("show-side", "rail-open");
    return;
  }
  if (sheets.length || openMenu || event.metaKey || event.ctrlKey || event.altKey || event.defaultPrevented || typingIn(event.target)) return;
  const view = app.view;
  const sb = view && view.kind === "sandbox" ? view : null;
  const key = event.key;
  const run = (fn) => { event.preventDefault(); fn(); };
  if (key === "?") run(showHelp);
  else if (key === "n" || key === "N") run(newSandbox);
  else if (key === "o" || key === "O") run(() => go("/"));
  else if (key === "m" || key === "M") run(openModels);
  else if (key === ",") run(() => go("/settings"));
  else if (key === "[") run(() => stepSandbox(-1));
  else if (key === "]") run(() => stepSandbox(1));
  else if (key === "/") run(() => { if (sb && !sb.input.disabled) sb.input.focus(); else if (view && view.kind === "new") view.task.focus(); });
  else if ((key === "f" || key === "F") && sb) run(() => openSearch(sb));
  else if (key === "." && sb) run(() => toggleRail());
});

// ---------- routing ----------
function closeView(v) {
  if (!v) return;
  v.closed = true;
  if (v.kind === "sandbox") closeSandbox(v);
}
function route() {
  if (app.signedOut) return;
  if (app.view) closeView(app.view);
  closeMenu();
  document.body.classList.remove("show-side", "rail-open");
  const match = SANDBOX_PATH.exec(location.pathname);
  if (match) app.view = openSandbox(match[1]);
  else if (location.pathname === "/settings") app.view = openSettings();
  else if (location.pathname === "/new") app.view = openNewSandbox();
  else if (location.pathname === "/welcome") app.view = openWelcome();
  else app.view = openOverview();
  document.body.dataset.view = app.view.kind;
  render();
  tickNow();
}
function go(path, replace) {
  if (location.pathname !== path) {
    if (replace) history.replaceState(null, "", path); else history.pushState(null, "", path);
  }
  route();
}
const PAGE = /^\/(overview|new|settings|welcome|sandboxes\/[0-9a-f]{12})?$/;

// ---------- start ----------
(function start() {
  for (const slot of Array.from(document.querySelectorAll("[data-icon]"))) slot.replaceWith(icon(slot.getAttribute("data-icon")));
  const saved = store.get("groundstop-theme");
  if (saved === "light" || saved === "dark") document.documentElement.setAttribute("data-theme", saved);
  drawThemeButton();
  setDensity(store.get("groundstop-density"));
  if (store.get("groundstop-rail") === "closed") document.body.classList.add("rail-closed");
  if (location.pathname === "/overview") history.replaceState(null, "", "/");

  document.addEventListener("click", (event) => {
    const target = event.target instanceof Element ? event.target : null;
    if (!target) return;
    if (target.closest("[data-side]")) { document.body.classList.toggle("show-side"); return; }
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = target.closest("a[href]");
    if (!link || link.origin !== location.origin || !PAGE.test(link.pathname)) return;
    event.preventDefault();
    for (const sheet of sheets.slice()) sheet.close();
    const path = link.pathname === "/overview" ? "/" : link.pathname;
    if (path === location.pathname) document.body.classList.remove("show-side", "rail-open"); else go(path);
    if (path === "/new") newSandbox();
  });
  $("scrim").addEventListener("click", () => document.body.classList.remove("show-side", "rail-open"));
  $("theme").addEventListener("click", () => { setTheme(currentTheme() === "light" ? "dark" : "light"); renderSoon(); });
  $("model-card").addEventListener("click", openModels);
  $("palette-btn").addEventListener("click", openPalette);
  window.addEventListener("popstate", route);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      const view = app.view;
      if (view && view.kind === "sandbox") app.unread.delete(view.id);
      updateTitle();
      tickNow();
    }
    schedulePoll();
  });
  // one clock for everything that counts: turn timers every second, relative times every 30
  let beats = 0;
  setInterval(() => {
    if (app.signedOut || document.hidden) return;
    updateClocks(document);
    if (++beats % 30 === 0) { refreshTimes(document); app.sideShown = null; renderSide(); }
  }, 1000);

  api("GET", "/api/session").then((session) => { app.session = session; renderSoon(); }, () => {});
  route();
  // A first visit lands on the welcome page for as long as something is left to set up.
  if (location.pathname === "/") welcomeWanted().then((wanted) => { if (wanted && location.pathname === "/" && !app.signedOut) go("/welcome", true); });
  schedulePoll();
})();
