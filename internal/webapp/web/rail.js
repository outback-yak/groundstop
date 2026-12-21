"use strict";
// The details rail of one sandbox: the seal and its network log, the files the agent changed with
// review-then-apply, the agent's settings and usage, and the facts about the sandbox.

const RAIL_TABS = [["seal", "Seal", "shield"], ["files", "Files", "folder"], ["agent", "Agent", "spark"], ["about", "About", "info"]];
const LOG_PAGE = 50;

function buildRail(v) {
  const first = typeof v.rail === "string" && RAIL_TABS.some((tab) => tab[0] === v.rail) ? v.rail : "seal";
  const close = h("button", { class: "icon rail-close", type: "button", "aria-label": "Close details" }, icon("x"));
  const tabs = h("div", { class: "rtabs", role: "tablist", "aria-label": "Details" });
  const bodies = {};
  const buttons = {};
  const scroll = h("div", { class: "insp-scroll" });
  for (const entry of RAIL_TABS) {
    const button = h("button", { type: "button", role: "tab", id: "rt-" + entry[0], "aria-controls": "rp-" + entry[0] }, icon(entry[2]), h("span", { text: entry[1] }), h("span", { class: "tbadge", hidden: true }));
    button.addEventListener("click", () => showRail(v, entry[0]));
    button.addEventListener("keydown", (event) => {
      const at = RAIL_TABS.findIndex((tab) => tab[0] === entry[0]);
      if (event.key === "ArrowRight" || event.key === "ArrowLeft") {
        event.preventDefault();
        const next = RAIL_TABS[(at + (event.key === "ArrowRight" ? 1 : RAIL_TABS.length - 1)) % RAIL_TABS.length][0];
        showRail(v, next);
        buttons[next].focus();
      }
    });
    buttons[entry[0]] = button;
    tabs.append(button);
    bodies[entry[0]] = h("div", { class: "rpanel", role: "tabpanel", id: "rp-" + entry[0], "aria-labelledby": "rt-" + entry[0], hidden: true });
    scroll.append(bodies[entry[0]]);
  }
  const aside = h("aside", { class: "insp", "aria-label": "Sandbox details" },
    h("div", { class: "insp-head" }, tabs, close), scroll);
  aside.tab = first;
  aside.bodies = bodies;
  aside.buttons = buttons;
  aside.scroller = scroll;
  aside.scrolls = {};
  close.addEventListener("click", () => toggleRail(false));
  buildSealPanel(v, bodies.seal);
  buildFilesPanel(v, bodies.files);
  buildAgentPanel(v, bodies.agent);
  buildAboutPanel(v, bodies.about);
  selectTab(aside, first);
  return aside;
}
function selectTab(rail, tab) {
  if (rail.tab && rail.scroller) rail.scrolls[rail.tab] = rail.scroller.scrollTop;
  rail.tab = tab;
  for (const entry of RAIL_TABS) {
    const on = entry[0] === tab;
    rail.buttons[entry[0]].setAttribute("aria-selected", String(on));
    rail.buttons[entry[0]].tabIndex = on ? 0 : -1;
    rail.bodies[entry[0]].hidden = !on;
  }
  if (rail.scroller) rail.scroller.scrollTop = rail.scrolls[tab] || 0;
}
/** Open the rail at a tab. From a header capsule, pressing it again closes the rail. */
function showRail(v, tab, fromCapsule) {
  const open = railOpen();
  if (fromCapsule && open && v.rail.tab === tab && !narrow()) { toggleRail(false); return; }
  selectTab(v.rail, tab);
  store.set("groundstop-rail-tab", tab);
  railTabs.set(v.id, tab);
  if (!open) toggleRail(true);
  v.shown.rail = null;
  renderRail(v);
}
const narrow = () => typeof window.matchMedia === "function" && window.matchMedia("(max-width: 1040px)").matches;
const railOpen = () => (narrow() ? document.body.classList.contains("rail-open") : !document.body.classList.contains("rail-closed"));
function toggleRail(open) {
  const body = document.body.classList;
  if (narrow()) {
    body.toggle("rail-open", open === undefined ? !body.contains("rail-open") : open);
  } else {
    const closed = open === undefined ? !body.contains("rail-closed") : !open;
    body.toggle("rail-closed", closed);
    store.set("groundstop-rail", closed ? "closed" : null);
  }
  if (app.view && app.view.kind === "sandbox") { app.view.shown.rail = null; renderRail(app.view); }
}

function renderRail(v) {
  const sb = v.sb;
  if (!sb || v.closed) return;
  const changes = obj(sb.changes), network = obj(sb.network);
  const badges = { seal: int(network.blocked) ? compact(int(network.blocked)) : "", files: int(changes.pending) ? String(int(changes.pending)) : "", agent: approvalsOf(sb).length ? "!" : "", about: arr(sb.warnings).length || sb.error ? "!" : "" };
  for (const entry of RAIL_TABS) {
    const badge = v.rail.buttons[entry[0]].querySelector(".tbadge");
    setText(badge, badges[entry[0]]);
    badge.hidden = !badges[entry[0]];
  }
  v.rail.buttons.files.hidden = !has("changes") && !int(changes.pending) && !int(sb.pending_changes);
  if (!railOpen()) return;
  const tab = v.rail.tab;
  if (tab === "seal") renderSealPanel(v);
  else if (tab === "files") renderFilesPanel(v);
  else if (tab === "agent") renderAgentPanel(v);
  else renderAboutPanel(v);
}

// ---------- the seal ----------
function buildSealPanel(v, root) {
  const p = {};
  p.modes = h("div", { class: "seg2" });
  p.between = h("details", { class: "between" });
  p.betweenSum = h("summary");
  p.useGated = h("div", { class: "row" });
  p.reg = h("div");
  p.hosts = h("div", { class: "hosts" });
  p.hostInput = h("input", { type: "text", placeholder: "example.com", "aria-label": "Add a host", autocomplete: "off", spellcheck: "false" });
  p.between.append(p.betweenSum, h("div", { class: "body" }, p.useGated, p.reg,
    h("div", null, h("h3", { class: "micro", text: "Hosts it may reach" }), p.hosts,
      h("div", { class: "dim small hint", text: "Type a host and press Enter. *.example.com covers its subdomains, not example.com itself." }))));
  p.note = h("div", { class: "sealnote" });
  p.busy = false;
  // network log
  p.aside = h("span", { class: "aside" });
  p.tally = h("div", { class: "tally" });
  p.modelToggle = h("label", { class: "check small" }, h("input", { type: "checkbox" }), h("span", { text: "Include model calls" }));
  p.hostbars = h("div", { class: "hostbars" });
  p.hostWrap = h("div", { hidden: true }, h("h3", { class: "micro", text: "Hosts, busiest first" }), p.hostbars);
  p.filters = h("div", { class: "logtools" });
  p.fresh = h("div");
  p.tries = h("div", { class: "tries" });
  p.pager = h("div", { class: "pager" });
  p.logBody = h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("globe"), "Network log", p.aside), p.tally, p.modelToggle, p.hostWrap, p.filters, p.fresh, p.tries, p.pager);
  root.append(h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("shield"), "Seal"), p.modes, p.between, p.note), p.logBody);
  v.sealPanel = p;

  p.modes.addEventListener("click", (event) => { const b = event.target instanceof Element ? event.target.closest("[data-mode]") : null; if (b) setNetwork(v, { mode: b.getAttribute("data-mode") }); });
  p.useGated.addEventListener("click", (event) => { if (event.target instanceof Element && event.target.closest("[data-mode]")) setNetwork(v, { mode: "gated" }); });
  p.hosts.addEventListener("click", (event) => {
    const b = event.target instanceof Element ? event.target.closest("[data-remove]") : null;
    if (b) setNetwork(v, { allow: allowOf(v).filter((host) => host !== b.getAttribute("data-remove")) });
    else if (!p.hostInput.disabled) p.hostInput.focus();
  });
  p.hostInput.addEventListener("keydown", (event) => {
    const value = p.hostInput.value.trim().replace(/,$/, "");
    if ((event.key === "Enter" || event.key === ",") && value) {
      event.preventDefault();
      const add = value.split(/[\s,]+/).filter(Boolean).map((host) => host.toLowerCase());
      const bad = add.filter((host) => !/^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(host));
      if (bad.length) { toast("Not a host name: " + clip(bad[0], 80) + ". Use example.com or *.example.com.", "error"); return; }
      p.hostInput.value = "";
      setNetwork(v, { allow: Array.from(new Set(allowOf(v).concat(add))) });
    } else if (event.key === "Backspace" && !p.hostInput.value && allowOf(v).length) {
      setNetwork(v, { allow: allowOf(v).slice(0, -1) });
    }
  });
  p.reg.addEventListener("change", (event) => {
    const box = event.target;
    if (box instanceof HTMLInputElement && box.type === "checkbox") setNetwork(v, { registries: box.checked });
  });
  p.tally.addEventListener("click", (event) => { const b = event.target instanceof Element ? event.target.closest("[data-outcome]") : null; if (b) setLogFilter(v, { outcome: b.getAttribute("data-outcome") }); });
  p.modelToggle.querySelector("input").addEventListener("change", (event) => setLogFilter(v, { model: event.target.checked }));
  p.hostbars.addEventListener("click", (event) => {
    const b = event.target instanceof Element ? event.target.closest("[data-host]") : null;
    if (!b) return;
    setLogFilter(v, { host: v.log.host === b.getAttribute("data-host") ? "" : b.getAttribute("data-host") });
    revealLog(v, "nearest");
  });
  p.filters.addEventListener("click", (event) => { if (event.target instanceof Element && event.target.closest("[data-clear]")) setLogFilter(v, { host: "" }); });
  p.fresh.addEventListener("click", (event) => { if (event.target instanceof Element && event.target.closest("[data-latest]")) setLogFilter(v, {}); });
  p.pager.addEventListener("click", (event) => {
    const b = event.target instanceof Element ? event.target.closest("button") : null;
    if (!b || !v.log.data) return;
    if (b.hasAttribute("data-older") && v.log.data.next_before != null) { v.log.stack.push(v.log.before); v.log.before = v.log.data.next_before; loadRequests(v); }
    else if (b.hasAttribute("data-newer")) { v.log.before = v.log.stack.length ? v.log.stack.pop() : null; loadRequests(v); }
  });
}
const allowOf = (v) => arr(obj(v.sb && v.sb.network).allow).map(str).filter(Boolean);
/** What the sandbox file's rules narrow a listed host to, in words, or "" when it has the defaults. */
function limitsOf(v, host) {
  const rules = arr(obj(obj(v.sb && v.sb.spec).network).allow).filter((rule) => rule && typeof rule === "object" && str(rule.host).toLowerCase() === host.toLowerCase());
  return rules.map((rule) => {
    const ports = arr(rule.ports).map(Number).filter(Number.isInteger), methods = arr(rule.methods).map(str).filter(Boolean), paths = arr(rule.paths).map(str).filter((path) => path && path !== "/");
    return [ports.length && ports.join() !== "80,443" ? "port " + ports.join(", ") : "", methods.join(", "), paths.join(", "), rule.websocket === true ? "WebSocket" : ""].filter(Boolean).join(" · ");
  }).filter(Boolean).join("; ");
}
function renderSealPanel(v) {
  const p = v.sealPanel, sb = v.sb;
  if (isHostAgent(sb)) { renderHostSeal(v); return; }
  p.between.hidden = false;
  p.logBody.hidden = false;
  const network = obj(sb.network);
  const mode = netMode(sb);
  const allow = allowOf(v);
  const registries = network.registries === true;
  const canSet = has("network-set");
  const disabled = p.busy || !canSet;
  const regHosts = v.netInfo ? arr(v.netInfo.registry_hosts).map(str) : [];
  if (changed(v.shown, "seal", [mode, allow, registries, disabled, alive(sb), regHosts])) {
    p.modes.replaceChildren(...["sealed", "open"].map((key) => h("button", { class: "mode" + (mode === key ? " on" : ""), type: "button", "data-mode": key, disabled: disabled, "aria-pressed": String(mode === key) },
      netIcon(key, 22), h("b", { text: NET[key].label }), h("span", { class: "d", text: NET[key].desc }))));
    const gated = mode === "gated";
    p.between.classList.toggle("on", gated);
    if (p.between.dataset.key !== sb.id + mode) { p.between.dataset.key = sb.id + mode; p.between.open = gated; }
    p.betweenSum.replaceChildren(netIcon("gated", 18),
      h("span", null, gated ? h("b", { text: "Gated" }) : "In between: ", gated ? " · " + ([registries ? "package registries" : "", allow.length ? plural(allow.length, "host") : ""].filter(Boolean).join(" + ") || "nothing allowed yet") : h("b", { text: "Gated" }), gated ? null : ", only what you list"),
      icon("chev", "chev"));
    p.useGated.hidden = gated;
    p.useGated.replaceChildren(h("button", { class: "btn sm", type: "button", "data-mode": "gated", disabled: disabled, text: "Use Gated" }), h("span", { class: "dim small", text: "With the hosts and the registries below." }));
    const box = h("input", { type: "checkbox", checked: registries, disabled: disabled || !gated });
    p.reg.replaceChildren(h("label", { class: "regbox" + (gated ? "" : " off") }, box,
      h("b", { text: "Allow the package registries" }),
      h("span", { class: "d", text: "For downloads only (GET and HEAD)" + (regHosts.length ? ": " + regHosts.slice(0, 30).map((host) => clip(host, 60)).join(", ") + (regHosts.length > 30 ? " …" : "") : "") + "." }),
      h("span", { class: "w" }, icon("warn"), h("span", { text: REGISTRY_WARNING }))));
    p.hosts.classList.toggle("off", !gated);
    p.hosts.replaceChildren(...allow.slice(0, 200).map((host, i, list, limits = limitsOf(v, host)) => h("span", { class: "h", title: limits ? host + ", narrowed by the sandbox file to: " + limits : host }, clip(host, 120),
      limits ? h("span", { class: "lim", text: clip(limits, 80) }) : null,
      gated && !disabled ? h("button", { type: "button", "data-remove": host, "aria-label": "Remove " + host }, icon("x")) : null)), p.hostInput);
    p.hostInput.disabled = disabled || !gated;
    p.hostInput.placeholder = gated ? (allow.length ? "add a host" : "example.com") : "use Gated to list hosts";
    p.note.replaceChildren(
      h("span", { text: own(NET, mode) ? NET[mode].long : "A network mode this page does not know." }),
      alive(sb) ? null : h("span", { class: "dim", text: " Stopped: a change takes effect at its next start." }),
      canSet ? null : h("span", { class: "dim", text: " This daemon cannot change the seal from here yet." }));
  }
  // the log
  const reached = int(network.reached), blocked = int(network.blocked), calls = int(network.model_calls);
  setText(p.aside, calls ? "plus " + plural(calls, "model call") : "");
  const log = v.log;
  if (changed(v.shown, "tally", [reached, blocked, log.outcome])) {
    p.tally.replaceChildren(...[["", "All", reached + blocked, "globe", ""], ["allow", "Reached", reached, "check", ""], ["deny", "Blocked", blocked, "block", "bad"]].map((entry) =>
      h("button", { type: "button", class: entry[4] + (log.outcome === entry[0] ? " on" : ""), "data-outcome": entry[0], "aria-pressed": String(log.outcome === entry[0]) },
        h("div", { class: "v" }, icon(entry[3]), fmtInt(entry[2])), h("div", { class: "k", text: entry[1] }))));
  }
  p.modelToggle.querySelector("input").checked = log.model;
  if (!has("requests") && !has("network")) {
    if (changed(v.shown, "lognone", true)) {
      p.tries.replaceChildren(h("div", { class: "nothing", text: "This daemon does not list requests here yet. The counts above are exact; the conversation shows each request on the step that made it." }));
      p.pager.replaceChildren();
      p.hostWrap.hidden = true;
    }
    return;
  }
  // ask for fresh data when the counts move
  const netKey = [mode, allow, registries, reached, blocked].join("|");
  if (has("network") && netKey !== v.netKey && !v.netLoading && Date.now() - v.netAt > 1500) loadNetInfo(v, netKey);
  const total = reached + blocked + (log.model ? calls : 0);
  if (has("requests") && !log.loading && (!log.data || (log.before == null && total !== log.total))) loadRequests(v);
  // hosts
  const hosts = v.netInfo ? arr(v.netInfo.hosts).filter((entry) => entry && typeof entry.host === "string") : [];
  if (changed(v.shown, "hosts", [hosts.map((entry) => [entry.host, int(entry.reached), int(entry.blocked)]), log.host, Boolean(v.showAllHosts)])) {
    p.hostWrap.hidden = hosts.length === 0;
    const max = Math.max(1, ...hosts.map((entry) => int(entry.reached) + int(entry.blocked)));
    const shown = v.showAllHosts ? hosts : hosts.slice(0, 6);
    p.hostbars.replaceChildren(...shown.map((entry) => {
      const meterNode = h("span", { class: "meter2" });
      const a = h("i"); a.style.width = ((int(entry.reached) / max) * 100).toFixed(1) + "%";
      const b = h("i", { class: "x" }); b.style.width = ((int(entry.blocked) / max) * 100).toFixed(1) + "%";
      meterNode.append(a, b);
      return h("button", { class: "hostbar" + (log.host === entry.host ? " on" : ""), type: "button", "data-host": entry.host, "aria-pressed": String(log.host === entry.host),
        title: log.host === entry.host ? "Show every host again" : "Every request to " + clip(entry.host, 200) + ", newest first" },
        h("span", { class: "h", text: clip(entry.host, 200) }),
        h("span", { class: "n" }, int(entry.reached) ? fmtInt(entry.reached) : "", int(entry.reached) && int(entry.blocked) ? " · " : "", int(entry.blocked) ? h("span", { class: "x", text: fmtInt(entry.blocked) + " blocked" }) : null),
        meterNode);
    }), hosts.length > 6 ? h("button", { class: "btn sm ghost", type: "button", text: v.showAllHosts ? "Fewer hosts" : "All " + hosts.length + " hosts", on: { click: () => { v.showAllHosts = !v.showAllHosts; renderSealPanel(v); } } }) : null);
  }
  if (changed(v.shown, "filters", [log.host])) {
    p.filters.replaceChildren(log.host ? h("span", { class: "filter" }, clip(log.host, 120), h("button", { type: "button", "data-clear": "1", "aria-label": "Show every host" }, icon("x"))) : null);
  }
  const fresh = log.data && log.before != null ? total - log.total : 0;
  if (changed(v.shown, "fresh", [fresh])) {
    p.fresh.replaceChildren(fresh > 0 ? h("div", { class: "fresh" }, icon("dot"), h("span", { class: "spacer", text: plural(fresh, "newer request") + " since this page" }), h("button", { class: "btn sm", type: "button", "data-latest": "1", text: "Show latest" })) : null);
  }
  renderLogList(v);
}
/**
 * The seal tab of an agent on this computer: there is no seal to change and no network log, since
 * its requests never pass a gateway. Its routes are not asked either, so their answers for it
 * cannot put the features aside for every other sandbox.
 */
function renderHostSeal(v) {
  const p = v.sealPanel;
  if (!changed(v.shown, "seal", "host")) return;
  p.modes.replaceChildren(h("div", { class: "mode on host" }, netIcon("unrestricted", 22), h("b", { text: NET.unrestricted.label }), h("span", { class: "d", text: NET.unrestricted.desc })));
  p.between.hidden = true;
  p.logBody.hidden = true;
  p.note.replaceChildren(h("span", { text: NET.unrestricted.long }));
}
/** How many requests the log's filter matches, from the counts the host keeps, or null when they do not say. */
function logTotal(v) {
  const log = v.log, network = obj(v.sb && v.sb.network);
  if (log.host) {
    const entry = log.model || !v.netInfo ? null : arr(v.netInfo.hosts).find((item) => item && item.host === log.host);
    if (!entry) return null;
    return log.outcome === "allow" ? int(entry.reached) : log.outcome === "deny" ? int(entry.blocked) : int(entry.reached) + int(entry.blocked);
  }
  const calls = log.model ? int(network.model_calls) : 0;
  return log.outcome === "allow" ? int(network.reached) + calls : log.outcome === "deny" ? int(network.blocked) : int(network.reached) + int(network.blocked) + calls;
}
/** Bring the log's list into the rail's view. */
function revealLog(v, block) {
  requestAnimationFrame(() => {
    if (!v.closed && railOpen() && v.rail.tab === "seal") v.sealPanel.filters.scrollIntoView({ block: block || "start", behavior: "smooth" });
  });
}
function renderLogList(v) {
  const p = v.sealPanel, log = v.log;
  const data = log.data;
  const total = logTotal(v);
  if (!changed(v.shown, "log", [data ? data.requests.map((entry) => entry.seq) : null, log.loading && !data, log.before, log.stack.length, data && data.next_before, total])) return;
  if (!data) {
    p.tries.replaceChildren(h("div", { class: "nothing", text: log.loading ? "Loading…" : "Nothing yet. Every request the agent makes outside the model is listed here, reached or blocked." }));
    p.pager.replaceChildren();
    return;
  }
  const words = log.outcome === "allow" ? "requests reached" : log.outcome === "deny" ? "blocked requests" : "requests";
  p.tries.replaceChildren(...(data.requests.length ? data.requests.map((entry) => {
    const deny = entry.decision === "deny";
    const why = [entry.model ? "model call" : "", str(entry.reason)].filter(Boolean).join(" · ");
    return h("div", { class: "try " + (deny ? "deny" : "allow") }, icon(deny ? "block" : entry.model ? "chip" : "check"),
      h("span", { class: "u", text: clip((entry.method ? entry.method + " " : "") + entry.url, 2000) }),
      h("time", { text: clock(entry.t), title: dateTime(entry.t) }),
      why ? h("span", { class: "why", text: (deny ? "Blocked · " : "") + clip(why, 300) }) : deny ? h("span", { class: "why", text: "Blocked" }) : null);
  }) : [h("div", { class: "nothing", text: "No " + words + (log.host ? " to " + clip(log.host, 120) : "") + " yet." })]));
  // Pages are LOG_PAGE long, so the stack of pages gone back from says where this one starts.
  const first = log.stack.length * LOG_PAGE + 1, last = first + data.requests.length - 1;
  const range = data.requests.length ? fmtInt(first) + "–" + fmtInt(last) + (total != null && total >= last ? " of " + fmtInt(total) : "") + (log.before == null ? ", newest first" : "") : "";
  p.pager.replaceChildren(
    h("span", { text: range || (log.before == null ? "Newest first" : "Older page") }), h("span", { class: "spacer" }),
    h("button", { class: "btn sm", type: "button", "data-newer": "1", disabled: log.before == null, text: "Newer" }),
    h("button", { class: "btn sm", type: "button", "data-older": "1", disabled: data.next_before == null, text: "Older" }));
}
function setLogFilter(v, changes) {
  Object.assign(v.log, changes, { before: null, stack: [], data: null });
  v.shown.tally = v.shown.log = v.shown.hosts = v.shown.filters = null;
  loadRequests(v);
  renderRail(v);
}
async function loadRequests(v) {
  const log = v.log;
  if (!has("requests")) return;
  if (log.loading) { log.again = true; return; }
  log.loading = true;
  const network = obj(v.sb && v.sb.network);
  const total = int(network.reached) + int(network.blocked) + (log.model ? int(network.model_calls) : 0);
  const q = new URLSearchParams({ limit: String(LOG_PAGE) });
  if (log.outcome) q.set("outcome", log.outcome);
  if (log.host) q.set("host", log.host);
  if (log.model) q.set("model", "true");
  if (log.before != null) q.set("before", String(log.before));
  const key = q.toString();
  try {
    const data = await api("GET", sbPath(v.id, "requests?" + key), undefined, "requests");
    if (!v.closed) {
      log.data = { requests: arr(data.requests).filter((entry) => entry && typeof entry === "object").map((entry) => ({
        seq: int(entry.seq), t: entry.t, decision: str(entry.decision), model: entry.model === true, reason: str(entry.reason), method: clip(str(entry.method), 16), url: str(entry.url), host: str(entry.host),
      })), next_before: num(data.next_before), complete: data.complete === true };
      if (log.before == null) log.total = total;
    }
  } catch (error) {
    if (!error.missing && error.status !== 401 && !v.closed) log.data = log.data || { requests: [], next_before: null };
  }
  log.loading = false;
  if (log.again) { log.again = false; loadRequests(v); return; }
  if (!v.closed) renderRail(v);
}
async function loadNetInfo(v, key) {
  v.netLoading = true;
  v.netKey = key;
  v.netAt = Date.now();
  try {
    const data = await api("GET", sbPath(v.id, "network"), undefined, "network");
    if (!v.closed) v.netInfo = data;
  } catch (error) { /* the counts on the sandbox still show */ }
  v.netLoading = false;
  if (!v.closed) renderRail(v);
}
/** Change the seal. Opening it, or letting the registries through, asks first. */
async function setNetwork(v, change) {
  const sb = v.sb, p = v.sealPanel;
  if (!sb || p.busy) return;
  const network = obj(sb.network);
  const was = { mode: netMode(sb), allow: allowOf(v), registries: network.registries === true };
  const next = Object.assign({}, was, change);
  if (next.mode === was.mode && next.allow.join() === was.allow.join() && next.registries === was.registries) return;
  if (next.mode === "open" && was.mode !== "open") {
    if (!(await confirmBox("Open the seal?", "The agent will reach any public host, so anything it reads can leave. Every request is logged, and this computer and private networks stay out of reach.", "Open the seal"))) return;
  }
  if (change.registries === true && !was.registries) {
    if (!(await confirmBox("Let the package registries through?", "For downloads only. " + REGISTRY_WARNING, "Allow registries"))) { v.shown.seal = null; renderSealPanel(v); return; }
  }
  const body = {};
  if (next.mode !== was.mode) body.mode = next.mode;
  if (next.allow.join() !== was.allow.join()) body.allow = next.allow;
  if (next.registries !== was.registries) body.registries = next.registries;
  p.busy = true;
  v.shown.seal = null;
  renderSealPanel(v);
  try {
    const answer = await api("POST", sbPath(v.id, "network"), body, "network-set");
    if (isSandbox(answer)) v.sb = answer;
    toast(alive(sb) ? "Seal changed. The agent is told." : "Seal changed. It takes effect at the next start.", "good");
  } catch (error) { fail(error, "Seal not changed"); }
  p.busy = false;
  v.shown.seal = null;
  if (!v.closed) renderRail(v);
  tickNow();
}

// ---------- files ----------
function buildFilesPanel(v, root) {
  const p = {};
  p.auto = h("div", { class: "alert info", hidden: true });
  p.summary = h("div", { class: "fsum" });
  p.actions = h("div", { class: "row wrap" });
  p.result = h("div");
  p.held = h("div");
  p.conflicts = h("div");
  p.groups = h("div", { class: "fgroups" });
  p.busy = "";
  root.append(h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("folder"), "Changes waiting"), p.auto, p.summary, p.actions, p.result, p.held, p.conflicts, p.groups));
  v.filesPanel = p;
  root.addEventListener("click", (event) => {
    const b = event.target instanceof Element ? event.target.closest("[data-file]") : null;
    if (b) openReview(v, b.getAttribute("data-file"));
  });
}
/** Ask for the pending change set again when what the sandbox says about it moves. */
function requestChanges(v) {
  const sb = v.sb;
  // An agent on this computer has no change sets: it works in the folder itself.
  if (!sb || v.closed || !has("changes") || isHostAgent(sb)) return;
  const key = JSON.stringify([obj(sb.changes), int(sb.pending_changes), sb.machine]);
  if (key === v.changesKey && v.changes) return;
  if (v.changesLoading) { v.changesAgain = true; return; }
  v.changesKey = key;
  loadChanges(v);
}
async function loadChanges(v) {
  v.changesLoading = true;
  try {
    const data = await api("GET", sbPath(v.id, "changes"), undefined, "changes");
    if (!v.closed) {
      if (!v.changes || int(v.changes.n) !== int(data.n)) { v.opened = new Set(); v.release = new Set(); v.selected = null; }
      v.changes = { n: int(data.n), collected: data.collected, files: arr(data.files).filter((file) => file && typeof file.path === "string").map(cleanFile), counts: obj(data.counts), truncated: data.truncated === true };
    }
  } catch (error) { /* shown as missing below */ }
  v.changesLoading = false;
  if (v.changesAgain) { v.changesAgain = false; v.changesKey = ""; requestChanges(v); return; }
  if (!v.closed) { fillShots(v); renderRail(v); if (v.review && !v.review.closed) renderReview(v); }
}
const cleanFile = (file) => ({ path: str(file.path), status: ["added", "modified", "deleted"].includes(file.status) ? file.status : "modified", size: num(file.size), binary: file.binary === true, held: file.held === true, held_why: str(file.held_why), conflict: file.conflict === true, executable: file.executable === true, mode_changed: file.mode_changed === true });
/** What changed about whether a file can be run, in words, or "". */
const modeNote = (file) => file.mode_changed ? (file.executable ? "made executable" : "no longer executable") : file.status === "added" && file.executable ? "executable" : "";
const applicable = (file) => !file.held && !file.conflict;
function renderFilesPanel(v) {
  const p = v.filesPanel, sb = v.sb;
  if (isHostAgent(sb)) {
    // Nothing is copied, so nothing comes back for review: what it writes is in the folder already.
    if (!changed(v.shown, "files", ["host", str(sb.project)])) return;
    p.auto.hidden = true;
    p.summary.replaceChildren(h("div", { class: "nothing" }, h("div", { class: "serif", text: "Nothing to review" }),
      h("p", { text: "This agent works in its folder itself, on this computer. Its changes land there at once: there is nothing to collect, review or apply." })),
    sb.project ? h("div", { class: "path" }, h("span", { text: clip(str(sb.project), 2000) }), copyButton(() => str(sb.project), "Folder")) : null);
    p.actions.replaceChildren(); p.result.replaceChildren(); p.held.replaceChildren(); p.conflicts.replaceChildren(); p.groups.replaceChildren();
    return;
  }
  const autoApply = str(obj(obj(sb.spec).workspace).apply) === "auto";
  const c = v.changes;
  const data = [c ? [c.n, c.files.length, c.files.map((f) => f.path + f.status + f.held + f.conflict).join("|").length, c.truncated, str(c.collected)] : null, autoApply, alive(sb), p.busy, Array.from(v.opened), Array.from(v.release), v.applyResult, has("changes"), has("collect")];
  if (!changed(v.shown, "files", data)) return;
  p.auto.hidden = !autoApply;
  if (autoApply) p.auto.replaceChildren(icon("info"), h("div", { text: "This sandbox applies its changes to the project folder by itself as they are collected. Held files and conflicts still wait for you here." }));
  const collect = h("button", { class: "btn sm", type: "button", disabled: !alive(sb) || Boolean(p.busy) || !has("collect"), title: alive(sb) ? "Collect what the agent changed so far" : "The sandbox is stopped" }, icon("sync"), p.busy === "collect" ? "Collecting…" : "Collect now");
  collect.addEventListener("click", () => collectNow(v));
  if (!has("changes")) {
    p.summary.replaceChildren(h("div", { class: "nothing", text: int(sb.pending_changes) ? plural(int(sb.pending_changes), "change") + " not applied. This daemon cannot show them here yet; use the command line: groundstop sandbox diff" : "This daemon does not list changes here yet." }));
    p.actions.replaceChildren(); p.held.replaceChildren(); p.conflicts.replaceChildren(); p.groups.replaceChildren();
    return;
  }
  if (!c || !c.n || !c.files.length) {
    p.summary.replaceChildren(h("div", { class: "nothing" }, h("div", { class: "serif", text: c ? "Nothing waiting" : "Loading…" }),
      h("p", { text: "When the agent finishes a turn, what it changed in its copy of the folder is collected here. You read it, then apply it to the project folder." })));
    p.actions.replaceChildren(collect);
    p.held.replaceChildren(); p.conflicts.replaceChildren(); p.groups.replaceChildren();
    p.result.replaceChildren(resultNote(v));
    return;
  }
  const by = (status) => c.files.filter((file) => file.status === status);
  const held = c.files.filter((file) => file.held), conflicts = c.files.filter((file) => file.conflict);
  p.summary.replaceChildren(
    h("div", { class: "row" }, h("b", { text: "Change set #" + c.n }), c.collected ? rel(c.collected, "collected ") : null),
    h("div", { class: "chips-row" },
      by("added").length ? h("span", { class: "fchip add", text: by("added").length + " added" }) : null,
      by("modified").length ? h("span", { class: "fchip mod", text: by("modified").length + " modified" }) : null,
      by("deleted").length ? h("span", { class: "fchip del", text: by("deleted").length + " deleted" }) : null,
      held.length ? h("span", { class: "fchip held", text: held.length + " held" }) : null,
      conflicts.length ? h("span", { class: "fchip conflict", text: conflicts.length + " conflicts" }) : null),
    c.truncated ? h("div", { class: "dim small", text: "Only the first 2,000 files are listed." }) : null);
  const review = h("button", { class: "btn sm primary", type: "button" }, icon("diff"), "Review");
  review.addEventListener("click", () => openReview(v));
  const applyAll = h("button", { class: "btn sm", type: "button", disabled: Boolean(p.busy) || !c.files.some(applicable) }, icon("check"), p.busy === "apply" ? "Applying…" : "Apply all");
  applyAll.addEventListener("click", () => applyChanges(v, null));
  const discard = h("button", { class: "btn sm danger", type: "button", disabled: Boolean(p.busy) }, icon("trash"), "Discard");
  discard.addEventListener("click", () => discardChanges(v));
  p.actions.replaceChildren(review, applyAll, collect, discard);
  p.result.replaceChildren(resultNote(v));
  p.held.replaceChildren(held.length ? h("div", { class: "fsec" },
    h("h3", { class: "micro", text: "Held for you" }),
    h("div", { class: "dim small", text: "These can run code on this computer by themselves (git hooks, editor and agent settings, .envrc). They are applied only if you open them and release them." }),
    h("div", { class: "held" }, held.slice(0, 100).map((file) => h("div", { class: "item" },
      h("span", { class: "p" }, clip(file.path, 400), h("small", { text: (file.held_why ? clip(file.held_why, 300) : "a protected path") + (v.release.has(file.path) ? " · will be released" : v.opened.has(file.path) ? " · opened" : "") })),
      h("button", { class: "btn sm", type: "button", "data-file": file.path, text: v.opened.has(file.path) ? "Review" : "Open" }))))) : null);
  p.conflicts.replaceChildren(conflicts.length ? h("div", { class: "fsec" },
    h("h3", { class: "micro", text: "Conflicts" }),
    h("div", { class: "dim small", text: "The project folder changed these since they were copied in. They are not applied; the files in the folder stay as they are." }),
    h("div", { class: "flist" }, conflicts.slice(0, 100).map((file) => fileRow(file)))) : null);
  p.groups.replaceChildren(...[["added", "Added"], ["modified", "Modified"], ["deleted", "Deleted"]].map((pair) => {
    const files = by(pair[0]).filter((file) => !file.held && !file.conflict);
    if (!files.length) return null;
    return h("div", { class: "fsec" }, h("h3", { class: "micro", text: pair[1] + " · " + files.length }),
      h("div", { class: "flist" }, files.slice(0, 150).map((file) => fileRow(file))),
      files.length > 150 ? h("button", { class: "textbtn", type: "button", text: "and " + (files.length - 150) + " more: review them all", on: { click: () => openReview(v) } }) : null);
  }));
}
function fileRow(file) {
  return h("button", { class: "frow2", type: "button", "data-file": file.path, title: file.path },
    h("span", { class: "fs " + file.status, text: file.status === "added" ? "A" : file.status === "deleted" ? "D" : "M" }),
    h("span", { class: "fp", text: clip(file.path, 400) }),
    h("span", { class: "fz", text: [modeNote(file), file.binary ? "binary" : file.size != null ? bytes(file.size) : ""].filter(Boolean).join(" · ") }));
}
function resultNote(v) {
  const r = v.applyResult;
  if (!r) return null;
  const parts = [plural(r.applied.length, "file") + " applied"];
  if (r.held.length) parts.push(r.held.length + " held");
  if (r.conflicts.length) parts.push(plural(r.conflicts.length, "conflict"));
  return h("div", { class: "alert info" }, icon("check"), h("div", null, h("div", { text: parts.join(" · ") + "." }),
    r.backup ? h("div", { class: "dim small" }, "What it replaced was copied to ", h("code", { class: "wrap", text: clip(r.backup, 1000) })) : null));
}
async function collectNow(v) {
  const p = v.filesPanel;
  if (p.busy) return;
  p.busy = "collect";
  renderRail(v);
  try {
    await api("POST", sbPath(v.id, "collect"), undefined, "collect");
    toast("Collected the agent's changes.", "good");
    v.changesKey = "";
  } catch (error) { fail(error, "Not collected"); }
  p.busy = "";
  v.shown.files = null;
  requestChanges(v);
  renderRail(v);
}
/** Apply the change set: all of it, or only the chosen files, with the held files the user released. */
async function applyChanges(v, only) {
  const p = v.filesPanel, c = v.changes;
  if (!c || !c.n || p.busy) return;
  const release = Array.from(v.release).filter((path) => c.files.some((file) => file.path === path && file.held));
  const body = {};
  if (release.length) body.release = release;
  if (only) body.only = Array.from(new Set(only.concat(release)));
  const count = only ? only.length : c.files.filter(applicable).length;
  const yes = await confirmBox("Apply " + plural(count + release.length, "file") + " to the project folder?",
    "The files in the folder are replaced; what they held is copied to a backup first." + (release.length ? " " + plural(release.length, "held file") + " you released " + (release.length === 1 ? "is" : "are") + " included." : "") + " Nothing under .git is ever applied.", "Apply");
  if (!yes) return;
  p.busy = "apply";
  v.shown.files = null;
  renderRail(v);
  if (v.review && !v.review.closed) renderReview(v);
  try {
    const result = await api("POST", sbPath(v.id, "changes/" + c.n + "/apply"), body, "apply");
    v.applyResult = { applied: arr(result.applied).map(str), held: arr(result.held).map(str), conflicts: arr(result.conflicts).map(str), backup: str(result.backup) };
    toast("Applied " + plural(v.applyResult.applied.length, "file") + ".", "good");
    if (v.review && !v.review.closed) v.review.close();
  } catch (error) {
    if (error.code === "stale_change_set") toast("The change set was collected again since you looked. Here is the new one.", "error");
    else fail(error, "Not applied");
  }
  p.busy = "";
  v.changesKey = "";
  v.shown.files = null;
  requestChanges(v);
  tickNow();
}
async function discardChanges(v) {
  const c = v.changes, p = v.filesPanel;
  if (!c || !c.n || p.busy) return;
  if (!(await confirmBox("Discard change set #" + c.n + "?", "What the agent changed is dropped from this computer. Its own copy in the sandbox keeps the changes, so the next collection may bring them back. The project folder is not touched.", "Discard", true))) return;
  p.busy = "discard";
  renderRail(v);
  try {
    await api("POST", sbPath(v.id, "changes/" + c.n + "/discard"), undefined, "discard");
    toast("Discarded.");
    v.applyResult = null;
    if (v.review && !v.review.closed) v.review.close();
  } catch (error) { fail(error, "Not discarded"); }
  p.busy = "";
  v.changesKey = "";
  v.shown.files = null;
  requestChanges(v);
  tickNow();
}

// ---------- the review sheet: every file, a diff, then apply ----------
function openReview(v, path) {
  const c = v.changes;
  if (!c || !c.n) return;
  if (!v.selected || v.selected.n !== c.n) v.selected = { n: c.n, paths: new Set(c.files.filter(applicable).map((file) => file.path)) };
  const sheet = openSheet({ title: "Changes · #" + c.n, icon: icon("diff"), wide: true, onClose: () => { v.review = null; } });
  sheet.root.classList.add("review");
  sheet.filter = h("input", { type: "text", placeholder: "Filter files", "aria-label": "Filter files", autocomplete: "off", spellcheck: "false" });
  sheet.list = h("div", { class: "rlist", role: "listbox", tabindex: "0", "aria-label": "Changed files" });
  sheet.pane = h("div", { class: "rpane" });
  sheet.foot = h("div", { class: "rfoot" });
  sheet.body.append(h("div", { class: "rgrid" }, h("div", { class: "rside" }, sheet.filter, sheet.list), sheet.pane), sheet.foot);
  sheet.current = path || (c.files[0] && c.files[0].path) || "";
  v.review = sheet;
  sheet.filter.addEventListener("input", () => renderReview(v));
  sheet.list.addEventListener("click", (event) => {
    const target = event.target instanceof Element ? event.target : null;
    if (!target) return;
    const box = target.closest("input[data-pick]");
    if (box) {
      const file = box.getAttribute("data-pick");
      const entry = c.files.find((f) => f.path === file);
      if (entry && entry.held) { if (box.checked) v.release.add(file); else v.release.delete(file); }
      else if (box.checked) v.selected.paths.add(file); else v.selected.paths.delete(file);
      v.shown.files = null;
      renderReview(v);
      return;
    }
    const row = target.closest("[data-path]");
    if (row) showFile(v, row.getAttribute("data-path"));
  });
  sheet.list.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp" && event.key !== "j" && event.key !== "k") return;
    event.preventDefault();
    const rows = Array.from(sheet.list.querySelectorAll("[data-path]")).map((row) => row.getAttribute("data-path"));
    const at = rows.indexOf(sheet.current);
    const next = rows[Math.max(0, Math.min(rows.length - 1, at + (event.key === "ArrowDown" || event.key === "j" ? 1 : -1)))];
    if (next) showFile(v, next);
  });
  renderReview(v);
  showFile(v, sheet.current);
  setTimeout(() => sheet.list.focus(), 0);
}
function renderReview(v) {
  const sheet = v.review, c = v.changes;
  if (!sheet || sheet.closed || !c) return;
  const term = sheet.filter.value.trim().toLowerCase();
  const files = c.files.filter((file) => !term || file.path.toLowerCase().includes(term)).slice(0, 2000);
  sheet.list.replaceChildren(...files.map((file) => {
    const pickable = file.held ? v.opened.has(file.path) : !file.conflict;
    const checked = file.held ? v.release.has(file.path) : !file.conflict && v.selected.paths.has(file.path);
    const box = h("input", { type: "checkbox", "data-pick": file.path, checked: checked, disabled: !pickable || Boolean(v.filesPanel.busy),
      "aria-label": (file.held ? "Release " : "Apply ") + file.path, title: file.held ? (pickable ? "Release this held file with the others" : "Open it first: a held file can be released only after you have read it") : file.conflict ? "A conflict is never applied" : "Apply this file" });
    return h("div", { class: "rrow" + (file.path === sheet.current ? " on" : ""), "data-path": file.path, role: "option", "aria-selected": String(file.path === sheet.current) }, box,
      h("span", { class: "fs " + file.status, text: file.status === "added" ? "A" : file.status === "deleted" ? "D" : "M" }),
      h("span", { class: "fp", text: clip(file.path, 400), title: file.path }),
      file.held ? h("span", { class: "fchip held", text: "held" }) : file.conflict ? h("span", { class: "fchip conflict", text: "conflict" }) : null);
  }));
  const picked = c.files.filter((file) => applicable(file) && v.selected.paths.has(file.path));
  const all = picked.length === c.files.filter(applicable).length;
  const released = Array.from(v.release);
  const apply = h("button", { class: "btn primary", type: "button", disabled: Boolean(v.filesPanel.busy) || (!picked.length && !released.length) },
    icon("check"), v.filesPanel.busy === "apply" ? "Applying…" : all ? "Apply all" + (released.length ? " + " + released.length + " released" : "") : "Apply " + plural(picked.length + released.length, "file"));
  apply.addEventListener("click", () => applyChanges(v, all ? null : picked.map((file) => file.path)));
  const discard = h("button", { class: "btn danger", type: "button", disabled: Boolean(v.filesPanel.busy), text: "Discard all" });
  discard.addEventListener("click", () => discardChanges(v));
  sheet.foot.replaceChildren(h("span", { class: "dim small", text: picked.length + " of " + c.files.filter(applicable).length + " chosen" + (c.files.some((f) => f.held) ? " · held files: open one to release it" : "") + " · ↑↓ to move" }), h("span", { class: "spacer" }), discard, apply);
}
async function showFile(v, path) {
  const sheet = v.review, c = v.changes;
  if (!sheet || sheet.closed || !c) return;
  const file = c.files.find((entry) => entry.path === path);
  if (!file) return;
  sheet.current = path;
  renderReview(v);
  const row = sheet.list.querySelector(".rrow.on");
  if (row && typeof row.scrollIntoView === "function") row.scrollIntoView({ block: "nearest" });
  const head = h("div", { class: "rhead" }, h("span", { class: "fs " + file.status, text: file.status }), h("code", { class: "wrap", text: file.path }), h("span", { class: "spacer" }),
    file.size != null ? h("span", { class: "dim small", text: bytes(file.size) }) : null, copyButton(() => file.path, "Path"));
  const notes = [];
  if (file.held) notes.push(alertBox("warn", "Held: " + (file.held_why || "a protected path") + ". Read it: once applied, tools on this computer may run what it says. Tick it in the list to release it with the others."));
  if (file.conflict) notes.push(alertBox("warn", "Conflict: the project folder changed this file since it was copied in. It is not applied; the file in the folder stays as it is."));
  if (file.mode_changed) notes.push(alertBox("info", file.executable ? "The agent made this file executable. Applying it sets that in your folder too." : "The agent took away this file's executable bit. Applying it does the same in your folder."));
  else if (file.status === "added" && file.executable) notes.push(alertBox("info", "This new file is executable, and is applied as one."));
  sheet.pane.replaceChildren(head, ...notes, h("div", { class: "loading-note", text: "Loading…" }));
  if (file.held) { v.opened.add(path); v.shown.files = null; renderReview(v); }
  const token = {};
  sheet.token = token;
  const show = (...nodes) => { if (sheet.token === token && !sheet.closed) sheet.pane.replaceChildren(head, ...notes, ...nodes); };
  if (IMAGE_EXT.test(path) && file.binary !== false) {
    const sides = file.status === "added" ? ["new"] : file.status === "deleted" ? ["old"] : ["old", "new"];
    show(h("div", { class: "imgdiff" }, sides.map((side) => {
      const img = h("img", { alt: side + " " + path });
      img.src = changeFileAddress(v, path, side);
      img.addEventListener("error", () => img.replaceWith(h("div", { class: "nothing", text: "Not shown: the file is not an image this page can show." })), { once: true });
      return h("figure", null, img, h("figcaption", { class: "micro", text: side === "old" ? "Before" : "After" }));
    })));
    return;
  }
  try {
    const d = await api("GET", sbPath(v.id, "changes/" + c.n + "/diff?path=" + encodeURIComponent(path)), undefined, "diff");
    if (d.binary === true) { show(h("div", { class: "nothing", text: "A binary file" + (file.size != null ? " of " + bytes(file.size) : "") + ". Not shown." })); return; }
    const oldText = typeof d.old === "string" ? d.old : "", newText = typeof d.new === "string" ? d.new : "";
    const diff = renderDiff(file.status === "added" ? "" : oldText, file.status === "deleted" ? "" : newText, 3000);
    show(h("div", { class: "dstat" }, h("span", { class: "add", text: "+" + fmtInt(diff.added) }), h("span", { class: "del", text: "−" + fmtInt(diff.removed) }),
      d.truncated ? h("span", { class: "dim", text: "· cut at 256 KiB a side" }) : null),
      diff.added || diff.removed ? diff.node : h("div", { class: "nothing", text: file.mode_changed ? "No line differs: only whether the file can be run." : "No line differs (a change of line endings)." }));
  } catch (error) {
    show(h("div", { class: "nothing", text: error.missing ? "This daemon cannot show diffs yet." : "Could not read this file: " + error.message }));
  }
}

// ---------- the agent: settings, context, usage ----------
function buildAgentPanel(v, root) {
  const p = {};
  p.think = h("div", { class: "pills wide", role: "radiogroup", "aria-label": "Thinking" });
  p.thinkNote = h("div", { class: "pnote" });
  p.appr = h("div", { class: "pills", role: "radiogroup", "aria-label": "Approvals" });
  p.apprNote = h("div", { class: "pnote" });
  p.gauge = h("div", { class: "gauge" });
  p.autoSwitch = h("button", { class: "switch", type: "button", role: "switch", "aria-checked": "true", "aria-label": "Automatic compaction" });
  p.autoNote = h("span");
  p.keep = h("input", { type: "text", placeholder: "What the summary must keep (optional)", "aria-label": "What the summary must keep" });
  p.compact = h("button", { class: "btn sm", type: "button", text: "Compact now" });
  p.kv = h("dl", { class: "kv" });
  p.busy = "";
  root.append(
    h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("sliders"), "How it works"),
      h("div", null, h("div", { class: "lbl2", text: "Thinking" }), p.think, p.thinkNote),
      h("div", null, h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "What it asks" })), p.appr), p.apprNote)),
    h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("chip"), "Context", h("span", { class: "aside", text: "as the agent reports" })), p.gauge,
      h("div", { class: "minirow" }, h("div", { class: "lbl" }, h("b", { text: "Automatic compaction" }), p.autoNote), p.autoSwitch),
      h("div", { class: "row" }, p.keep, p.compact)),
    h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("bolt"), "Usage", h("span", { class: "aside", text: "the agent's claim" })), p.kv));
  v.agentPanel = p;
  p.think.addEventListener("click", (event) => { const b = event.target instanceof Element ? event.target.closest("[data-level]") : null; if (b) setThinking(v, b.getAttribute("data-level")); });
  p.appr.addEventListener("click", (event) => { const b = event.target instanceof Element ? event.target.closest("[data-appr]") : null; if (b) setApprovalMode(v, b.getAttribute("data-appr")); });
  p.autoSwitch.addEventListener("click", () => setAutoCompaction(v));
  p.compact.addEventListener("click", () => compactNow(v));
  onEnter(p.keep, () => compactNow(v));
}
function renderAgentPanel(v) {
  const p = v.agentPanel, sb = v.sb;
  const running = alive(sb);
  const level = str(sb.thinking), ask = str(sb.approval_mode) || "auto";
  const data = [level, ask, running, sb.auto_compaction, p.busy, has("thinking"), has("approval-mode"), has("compact"), has("auto-compaction"), sb.state];
  renderAgentUsage(v);
  if (!changed(v.shown, "agent", data)) return;
  p.think.replaceChildren(...THINK_LEVELS.map((key) => h("button", { type: "button", role: "radio", "aria-checked": String(key === level), class: key === level ? "on" : "", "data-level": key, disabled: !running || !has("thinking"), title: THINK[key].desc, text: THINK[key].label })));
  setText(p.thinkNote, (own(THINK, level) ? THINK[level].desc : "") + (has("thinking") ? "" : " This daemon cannot change it from here yet."));
  p.appr.replaceChildren(...["ask", "auto"].map((key) => h("button", { type: "button", role: "radio", "aria-checked": String(key === ask), class: key === ask ? "on" : "", "data-appr": key, disabled: !running || !has("approval-mode"), text: APPROVE[key].label })));
  setText(p.apprNote, APPROVE[ask === "ask" ? "ask" : "auto"].desc);
  const auto = sb.auto_compaction;
  p.autoSwitch.setAttribute("aria-checked", String(auto !== false));
  p.autoSwitch.disabled = !running || !has("auto-compaction") || p.busy === "auto";
  p.autoSwitch.classList.toggle("unknown", auto == null);
  setText(p.autoNote, auto == null ? "The agent has not said yet." : auto ? "When the context is nearly full, older turns are summarised and the latest kept word for word." : "Off: when the context fills, model calls fail until you compact.");
  const busyAgent = sb.state === "working" || sb.state === "starting";
  p.compact.disabled = !running || busyAgent || !has("compact") || p.busy === "compact";
  p.compact.title = !running ? "The sandbox is stopped" : busyAgent ? "Wait until the agent's turn ends" : "Summarise the older conversation now";
  setText(p.compact, p.busy === "compact" ? "Compacting…" : "Compact now");
  p.keep.disabled = p.compact.disabled;
}
/** The context gauge and the usage figures. They change while the model works, so they are drawn on their own. */
function renderAgentUsage(v) {
  const p = v.agentPanel;
  const usage = usageOf(v);
  if (!changed(v.shown, "agentUsage", usage)) return;
  const pct = contextPercent(usage);
  const used = num(usage.context_tokens), window_ = num(usage.context_window);
  const about = usage.estimated === true;
  p.gauge.title = about ? "The model server counts the context after each model call; until then this adds an estimate of what was read and written since." : "";
  p.gauge.replaceChildren(ring(pct, 64, 2.4), h("div", null,
    h("div", { class: "g1", text: pct == null ? "–" : (about ? "≈ " : "") + pct.toFixed(pct < 10 ? 1 : 0) + "%" }),
    h("div", { class: "dim small", text: used != null && window_ ? (about ? "≈ " : "") + compact(used) + " of " + compact(window_) + " tokens" : "No model calls yet" })));
  const rows = [
    ["Tokens in", compact(usage.input_tokens)], ["Tokens out", compact(usage.output_tokens)], ["Cached", compact(usage.cached_tokens)],
    ["Turns", num(usage.turns) == null ? "–" : fmtInt(usage.turns)], ["Tool calls", num(usage.tool_calls) == null ? "–" : fmtInt(usage.tool_calls)],
    ["Compactions", num(usage.compactions) == null ? "–" : fmtInt(usage.compactions)], ["Thinking time", num(usage.thinking_ms) == null ? "–" : dur(usage.thinking_ms)],
    ["Thinking tokens", num(usage.reasoning_tokens) ? compact(usage.reasoning_tokens) : "–"],
    ["Writing", num(usage.output_per_second) ? speedWords(usage.output_per_second) : "–"],
    ["Thinking speed", num(usage.reasoning_per_second) ? speedWords(usage.reasoning_per_second) : "–"],
    ["Reading the prompt", num(usage.prompt_per_second) ? speedWords(usage.prompt_per_second) : "–"],
  ];
  p.kv.replaceChildren(...rows.flatMap((row) => [h("dt", { text: row[0] }), h("dd", { class: "mono", text: row[1] })]));
}
async function setAutoCompaction(v) {
  const p = v.agentPanel, sb = v.sb;
  const next = sb.auto_compaction === false;
  if (!next && !(await confirmBox("Turn off automatic compaction?", "When the context fills up, the agent's model calls fail until you compact by hand.", "Turn off"))) return;
  p.busy = "auto";
  renderAgentPanel(v);
  try {
    const answer = await api("POST", sbPath(v.id, "auto-compaction"), { enabled: next }, "auto-compaction");
    if (isSandbox(answer)) v.sb = answer;
  } catch (error) { fail(error, "Not changed"); }
  p.busy = "";
  v.shown.agent = null;
  if (!v.closed) renderRail(v);
  tickNow();
}
async function compactNow(v) {
  const p = v.agentPanel;
  if (p.busy || p.compact.disabled) return;
  p.busy = "compact";
  v.shown.agent = null;
  renderAgentPanel(v);
  const keep = p.keep.value.trim();
  try {
    await api("POST", sbPath(v.id, "compact"), keep ? { keep: keep } : {}, "compact");
    p.keep.value = "";
    toast("Compacting. The result shows in the conversation.");
  } catch (error) { fail(error, "Not compacted"); }
  p.busy = "";
  v.shown.agent = null;
  if (!v.closed) renderRail(v);
  tickNow();
}

// ---------- about ----------
function buildAboutPanel(v, root) {
  const p = {};
  p.problem = h("div", { class: "alerts" });
  p.kv = h("dl", { class: "kv" });
  p.project = h("div");
  p.spec = h("div");
  p.actions = h("div", { class: "row wrap" });
  root.append(h("div", { class: "insp-body" }, h("h2", { class: "isec" }, icon("info"), "About this sandbox"), p.problem, p.kv, p.project, p.spec, p.actions));
  v.aboutPanel = p;
}
function renderAboutPanel(v) {
  const p = v.aboutPanel, sb = v.sb;
  const spec = obj(sb.spec);
  const data = [sb.state, sb.machine, sb.supervisor, sb.error, sb.project, sb.file, sb.created, sb.driver, sb.isolation, sb.warnings, spec, v.busy];
  if (!changed(v.shown, "about", data)) return;
  const notes = [];
  if (sb.error) notes.push(alertBox("crit", clip(str(sb.error), 2000)));
  for (const text of arr(sb.warnings)) notes.push(alertBox("warn", clip(str(text), 600)));
  p.problem.replaceChildren(...notes);
  const rows = [
    ["State", stateText(sb)], ["Machine", str(sb.machine) || "unknown"],
    sb.supervisor && sb.supervisor !== "running" ? ["Supervisor", str(sb.supervisor)] : null,
    ["Isolation", (str(sb.isolation) || "unknown") + (sb.driver ? " (" + str(sb.driver) + ")" : "")],
    isHostAgent(sb) ? ["Runs", HOST_MARK] : null,
    ["Created", dateTime(sb.created) || "unknown"], ["Events", fmtInt(sb.last_seq)], ["ID", sb.id],
  ].filter(Boolean);
  p.kv.replaceChildren(...rows.flatMap((row) => [h("dt", { text: row[0] }), h("dd", { text: row[1] })]));
  const path = (label, value) => value ? h("div", { class: "pathrow" }, h("h3", { class: "micro", text: label }), h("div", { class: "path" }, h("span", { text: clip(value, 2000) }), copyButton(() => value, label))) : null;
  p.project.replaceChildren(path(isHostAgent(sb) ? "Folder" : "Project folder", str(sb.project)), path("Sandbox file", str(sb.file)));
  const ws = obj(spec.workspace), res = obj(spec.resources), image = obj(spec.image), model = obj(spec.model), agent = obj(spec.agent);
  const specRows = [
    image.ref ? ["Image", str(image.ref)] : null,
    res.cpus || res.memory ? ["Resources", [res.cpus ? res.cpus + " CPUs" : "", str(res.memory), res.disk ? str(res.disk) + " disk" : ""].filter(Boolean).join(" · ")] : null,
    ws.mode ? ["Workspace", str(ws.mode) + (ws.apply ? " · apply " + str(ws.apply) : "")] : null,
    arr(ws.exclude).length ? ["Left out", arr(ws.exclude).map(str).slice(0, 20).join(", ")] : null,
    model.provider ? ["Model provider", str(model.provider)] : null,
    agent.adapter ? ["Agent", str(agent.adapter)] : null,
  ].filter(Boolean);
  p.spec.replaceChildren(specRows.length ? h("div", null, h("h3", { class: "micro", text: "From its sandbox file" }), h("dl", { class: "kv" }, specRows.flatMap((row) => [h("dt", { text: row[0] }), h("dd", { class: "mono", text: clip(row[1], 400) })]))) : null);
  const running = alive(sb);
  p.actions.replaceChildren(
    running ? h("button", { class: "btn sm", type: "button", disabled: Boolean(v.busy), on: { click: () => sandboxAction(v, "stop") } }, icon("power"), "Stop the sandbox")
      : h("button", { class: "btn sm", type: "button", disabled: Boolean(v.busy), on: { click: () => sandboxAction(v, "start") } }, icon("power"), "Start"),
    h("button", { class: "btn sm danger", type: "button", disabled: running || Boolean(v.busy), title: running ? "Stop it first" : "", on: { click: () => sandboxAction(v, "remove") } }, icon("trash"), "Remove"));
}
