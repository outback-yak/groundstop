"use strict";

// The DOM's own append, prepend and replaceChildren write the word "null" or
// "false" for a child that is not there. Children are often optional on this
// page (a caption, a count), so a missing one is left out instead.
for (const proto of [Element.prototype, DocumentFragment.prototype]) {
  for (const name of ["append", "prepend", "replaceChildren", "before", "after"]) {
    const native = proto[name];
    if (typeof native !== "function") continue;
    proto[name] = function (...kids) {
      return native.apply(this, kids.filter((kid) => kid != null && kid !== false));
    };
  }
}

// The Groundstop web app: shared helpers. Loaded first; the other scripts use these names.
//
// Everything a sandbox wrote (its name, error, activity, usage, approval prompts, file paths and
// contents, request addresses, every value under "guest" in an event, the live stream) is hostile
// text. It reaches the page only through textContent and text nodes, never as markup. The page is
// served under a strict content policy: nothing here parses markup from strings, sets a style
// attribute, or loads anything from another origin.

const SVG_NS = "http://www.w3.org/2000/svg";
const SANDBOX_ID = /^[0-9a-f]{12}$/;
const GET_TIMEOUT_MS = 20000;
const FEATURE_RETRY_MS = 5 * 60 * 1000; // a route that is not there is asked again after this long

// ---------- text ----------
const $ = (id) => document.getElementById(id);
const own = (table, key) => typeof key === "string" && Object.prototype.hasOwnProperty.call(table, key);
/** Any value as text. Objects become JSON, so nothing ever prints as "[object Object]". */
function str(value) {
  if (typeof value === "string") return value;
  if (value == null) return "";
  if (typeof value === "object") {
    try { return JSON.stringify(value); } catch (error) { return ""; }
  }
  return String(value);
}
const num = (value) => (typeof value === "number" && Number.isFinite(value) ? value : null);
const int = (value) => { const n = num(value); return n == null ? 0 : n; };
const clip = (text, max) => (text.length > max ? text.slice(0, max) + "…" : text);
const oneLine = (text) => text.replace(/\s+/g, " ").trim();
const plural = (n, word, many) => fmtInt(n) + " " + (n === 1 ? word : many || word + "s");
function baseName(path) {
  let end = path.length;
  while (end > 1 && path[end - 1] === "/") end--;
  const cut = path.lastIndexOf("/", end - 1);
  return path.slice(cut + 1, end) || path;
}
const arr = (value) => (Array.isArray(value) ? value : []);
const obj = (value) => (value && typeof value === "object" && !Array.isArray(value) ? value : {});

// ---------- numbers and times ----------
const fmtInt = (n) => Math.round(int(n)).toLocaleString("en-US");
function compact(n) {
  const v = num(n);
  if (v == null) return "–";
  const a = Math.abs(v);
  if (a >= 1e9) return (v / 1e9).toFixed(a >= 1e10 ? 0 : 1) + "B";
  if (a >= 1e6) return (v / 1e6).toFixed(a >= 1e7 ? 1 : 2) + "M";
  if (a >= 1e4) return (v / 1e3).toFixed(1) + "K";
  return Math.round(v).toLocaleString("en-US");
}
/** "1 token", "1,234 tokens", "12.3K tokens". */
function tokenWords(n) {
  const v = int(n);
  return (v < 1e4 ? fmtInt(v) : compact(v)) + (v === 1 ? " token" : " tokens");
}
/** A speed in tokens a second, to a tenth below 10. */
function speedWords(n) {
  const v = num(n);
  if (v == null) return "–";
  return (v < 10 ? v.toFixed(1) : compact(Math.round(v))) + " tok/s";
}
function bytes(n) {
  const v = num(n);
  if (v == null) return "–";
  if (v >= 1e12) return (v / 1e12).toFixed(2) + " TB";
  if (v >= 1e9) return (v / 1e9).toFixed(v >= 1e11 ? 0 : 1) + " GB";
  if (v >= 1e6) return Math.round(v / 1e6) + " MB";
  if (v >= 1e3) return Math.round(v / 1e3) + " kB";
  return Math.round(v) + " B";
}
function dur(ms) {
  const v = num(ms);
  if (v == null || v < 0) return "–";
  if (v < 1000) return Math.round(v) + " ms";
  if (v < 60000) return (v / 1000).toFixed(v < 10000 ? 1 : 0) + " s";
  const s = Math.round(v / 1000);
  if (s < 3600) return Math.floor(s / 60) + "m " + String(s % 60).padStart(2, "0") + "s";
  if (s < 86400) return Math.floor(s / 3600) + "h " + String(Math.floor((s % 3600) / 60)).padStart(2, "0") + "m";
  return Math.floor(s / 86400) + "d " + Math.floor((s % 86400) / 3600) + "h";
}
/** A clock for something under way: 0:42, 3:05, 1:02:09. */
function elapsed(ms) {
  const s = Math.max(0, Math.floor(ms / 1000));
  const hh = Math.floor(s / 3600), mm = Math.floor((s % 3600) / 60), ss = s % 60;
  return (hh ? hh + ":" + String(mm).padStart(2, "0") : String(mm)) + ":" + String(ss).padStart(2, "0");
}
function when(t) {
  if (t == null || t === "") return null;
  const d = t instanceof Date ? t : new Date(t);
  return Number.isNaN(d.getTime()) ? null : d;
}
const hhmm = (t) => { const d = when(t); return d ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : ""; };
const clock = (t) => { const d = when(t); return d ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }) : ""; };
const dateTime = (t) => { const d = when(t); return d ? d.toLocaleString([], { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : ""; };
/** A short age: now, 4m, 3h, 2d. */
function ago(t) {
  const d = when(t);
  if (!d) return "";
  const s = (Date.now() - d.getTime()) / 1000;
  if (s < 45) return "now";
  if (s < 3600) return Math.round(s / 60) + "m";
  if (s < 86400) return Math.round(s / 3600) + "h";
  return Math.round(s / 86400) + "d";
}
const agoLong = (t) => { const a = ago(t); return !a ? "" : a === "now" ? "just now" : a + " ago"; };
/** An element whose text is a relative time, kept current by the page's clock. */
function rel(t, prefix) {
  const node = h("time", { class: "rel" });
  const d = when(t);
  if (d) {
    node.dataset.t = String(d.getTime());
    if (prefix) node.dataset.pre = prefix;
    node.textContent = (prefix || "") + agoLong(d);
    node.title = dateTime(d);
  }
  return node;
}
function refreshTimes(root) {
  for (const node of Array.from((root || document).querySelectorAll("time.rel[data-t]"))) {
    const text = (node.dataset.pre || "") + agoLong(new Date(Number(node.dataset.t)));
    if (node.textContent !== text) node.textContent = text;
  }
}

// ---------- the DOM ----------
function appendAll(node, children) {
  for (const child of children) {
    if (child == null || child === false || child === true) continue;
    if (Array.isArray(child)) appendAll(node, child);
    else node.append(child instanceof Node ? child : document.createTextNode(String(child)));
  }
}
/**
 * Build an element. Text goes in as text nodes; there is no way to pass markup. `on` takes event
 * handlers as functions; string handlers and style attributes are refused.
 */
function h(tag, props, ...children) {
  const node = document.createElement(tag);
  if (props) {
    for (const key of Object.keys(props)) {
      const value = props[key];
      if (value == null || value === false || key === "style" || /^on./i.test(key)) continue;
      if (key === "class") node.className = value;
      else if (key === "text") node.textContent = String(value);
      else if (key === "on") { for (const type of Object.keys(value)) node.addEventListener(type, value[type]); }
      else if (key === "hidden" || key === "disabled" || key === "checked") node[key] = Boolean(value);
      else if (key === "value") node.value = String(value);
      else node.setAttribute(key, value === true ? "" : String(value));
    }
  }
  appendAll(node, children);
  return node;
}
/** Build an SVG element. Attributes only: geometry and presentation, never a style attribute. */
function s(tag, attrs, ...children) {
  const node = document.createElementNS(SVG_NS, tag);
  if (attrs) {
    for (const key of Object.keys(attrs)) {
      if (attrs[key] != null && key !== "style" && !/^on/i.test(key)) node.setAttribute(key, String(attrs[key]));
    }
  }
  for (const child of children) if (child) node.append(child);
  return node;
}
const setText = (node, text) => { if (node && node.textContent !== text) node.textContent = text; };
/** True when data differs from what was last drawn under key: the page is only touched then. */
function changed(holder, key, data) {
  const now = JSON.stringify(data);
  if (holder[key] === now) return false;
  holder[key] = now;
  return true;
}
function grow(box, max) {
  box.style.height = "auto";
  box.style.height = Math.min(max || 220, box.scrollHeight) + "px";
}
function onEnter(box, run) {
  box.addEventListener("keydown", (event) => {
    if (event.key !== "Enter" || event.shiftKey || event.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    run();
  });
}
const typingIn = (target) => target instanceof Element && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));
const reducedMotion = () => typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

// ---------- preferences: localStorage keeps preferences and drafts, nothing else ----------
const store = {
  get(key) { try { return window.localStorage.getItem(key); } catch (error) { return null; } },
  set(key, value) {
    try {
      if (value == null || value === "") window.localStorage.removeItem(key); else window.localStorage.setItem(key, value);
    } catch (error) { /* storage is optional */ }
  },
  json(key, fallback) {
    try { const v = JSON.parse(this.get(key) || "null"); return v == null ? fallback : v; } catch (error) { return fallback; }
  },
};

// ---------- icons: 16 px grid, 1.5 px round strokes ----------
const ICONS = {
  plus: [["path", { d: "M8 3v10M3 8h10" }]],
  grid: [["rect", { x: 2, y: 2, width: 5, height: 5, rx: 1.5 }], ["rect", { x: 9, y: 2, width: 5, height: 5, rx: 1.5 }], ["rect", { x: 2, y: 9, width: 5, height: 5, rx: 1.5 }], ["rect", { x: 9, y: 9, width: 5, height: 5, rx: 1.5 }]],
  up: [["path", { d: "M8 13V3.5M3.8 7.5 8 3.3l4.2 4.2" }]],
  down: [["path", { d: "M8 3v9.5M3.8 8.5 8 12.7l4.2-4.2" }]],
  stop: [["rect", { x: 4, y: 4, width: 8, height: 8, rx: 2, class: "solid" }]],
  term: [["path", { d: "M3 4.5 6.5 8 3 11.5M8.5 11.5H13" }]],
  pen: [["path", { d: "M3 13l.7-3L10.8 2.9a1.3 1.3 0 0 1 1.9 0l.4.4a1.3 1.3 0 0 1 0 1.9L6 12.3 3 13z" }]],
  doc: [["path", { d: "M4 2h5l3 3v9H4zM9 2v3h3M6.2 8.5h3.6M6.2 11h3.6" }]],
  search: [["circle", { cx: 7, cy: 7, r: 4.2 }], ["path", { d: "M10.2 10.2 13.5 13.5" }]],
  shield: [["path", { d: "M8 1.8 13 3.7v4.1c0 3-2.1 5.2-5 6.4-2.9-1.2-5-3.4-5-6.4V3.7z" }]],
  block: [["circle", { cx: 8, cy: 8, r: 5.5 }], ["path", { d: "M4.2 4.2l7.6 7.6" }]],
  pkg: [["path", { d: "M8 2.2 13.2 5v6L8 13.8 2.8 11V5z" }], ["path", { d: "M2.8 5 8 7.8 13.2 5M8 7.8v6M5.4 3.6l5.2 2.8" }]],
  image: [["rect", { x: 2.2, y: 3, width: 11.6, height: 10, rx: 1.8 }], ["circle", { cx: 5.8, cy: 6.4, r: 1.1 }], ["path", { d: "m2.6 11.6 3.4-3.2 2.6 2.3 1.8-1.5 3 2.6" }]],
  clip: [["path", { d: "M12.6 7.6 8 12.2a3 3 0 0 1-4.2-4.2l4.8-4.8a2 2 0 0 1 2.8 2.8L6.8 10.6a1 1 0 0 1-1.4-1.4L9.6 5" }]],
  globe: [["circle", { cx: 8, cy: 8, r: 5.5 }], ["path", { d: "M2.5 8h11M8 2.5c2.2 2.2 2.2 8.8 0 11M8 2.5c-2.2 2.2-2.2 8.8 0 11" }]],
  sync: [["path", { d: "M13 8a5 5 0 0 1-8.9 3.1M3 8a5 5 0 0 1 8.9-3.1M12.3 2.3v2.8H9.5M3.7 13.7v-2.8h2.8" }]],
  folder: [["path", { d: "M2 4.5a1 1 0 0 1 1-1h3l1.5 1.5H13a1 1 0 0 1 1 1V12a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1z" }]],
  chip: [["rect", { x: 4, y: 4, width: 8, height: 8, rx: 2 }], ["path", { d: "M6.5 2v2M9.5 2v2M6.5 12v2M9.5 12v2M2 6.5h2M2 9.5h2M12 6.5h2M12 9.5h2" }]],
  check: [["path", { d: "M3.5 8.5 6.5 11.5 12.5 4.8" }]],
  x: [["path", { d: "M4 4l8 8M12 4l-8 8" }]],
  chev: [["path", { d: "M4.5 6.5 8 10l3.5-3.5" }]],
  more: [["circle", { cx: 3.5, cy: 8, r: 1.2, class: "solid" }], ["circle", { cx: 8, cy: 8, r: 1.2, class: "solid" }], ["circle", { cx: 12.5, cy: 8, r: 1.2, class: "solid" }]],
  warn: [["path", { d: "M8 2.5 14 13H2zM8 6.5v3M8 11.3v.1" }]],
  side: [["rect", { x: 2, y: 3, width: 12, height: 10, rx: 2.5 }], ["path", { d: "M6 3v10" }]],
  sun: [["circle", { cx: 8, cy: 8, r: 2.8 }], ["path", { d: "M8 1.5v1.5M8 13v1.5M1.5 8H3M13 8h1.5M3.4 3.4l1.1 1.1M11.5 11.5l1.1 1.1M12.6 3.4l-1.1 1.1M4.5 11.5l-1.1 1.1" }]],
  moon: [["path", { d: "M13 9.5A5.5 5.5 0 0 1 6.5 3a5.5 5.5 0 1 0 6.5 6.5z" }]],
  dot: [["circle", { cx: 8, cy: 8, r: 1.8, class: "solid" }]],
  power: [["path", { d: "M8 2.5v5M4.6 4.6a5 5 0 1 0 6.8 0" }]],
  trash: [["path", { d: "M3 4.5h10M6.5 4.5v-2h3v2M4.5 4.5l.5 9h6l.5-9" }]],
  info: [["circle", { cx: 8, cy: 8, r: 5.5 }], ["path", { d: "M8 7.3v3.5M8 5.2v.1" }]],
  fold: [["path", { d: "M3 3.5h10M3 12.5h10M5.5 6 8 8l2.5-2M5.5 10.5 8 8.5l2.5 2" }]],
  spark: [["path", { d: "M8 2c.5 3.1 2.4 5.4 6 6-3.6.6-5.5 2.9-6 6-.5-3.1-2.4-5.4-6-6 3.6-.6 5.5-2.9 6-6z" }]],
  sliders: [["path", { d: "M2.5 5h6M11.5 5h2M2.5 11h2M7.5 11h6" }], ["circle", { cx: 10, cy: 5, r: 1.5 }], ["circle", { cx: 6, cy: 11, r: 1.5 }]],
  pause: [["path", { d: "M6 4v8M10 4v8" }]],
  eye: [["path", { d: "M1.5 8S4 3.5 8 3.5 14.5 8 14.5 8 12 12.5 8 12.5 1.5 8 1.5 8z" }], ["circle", { cx: 8, cy: 8, r: 2 }]],
  copy: [["rect", { x: 5.5, y: 5.5, width: 8, height: 8, rx: 1.8 }], ["path", { d: "M10.5 5.5V3.8a1.3 1.3 0 0 0-1.3-1.3H3.8a1.3 1.3 0 0 0-1.3 1.3v5.4a1.3 1.3 0 0 0 1.3 1.3h1.7" }]],
  gear: [["path", { d: "M6.9 3.23L7.1 1.56A6.5 6.5 0 0 1 8.9 1.56L9.1 3.23A4.9 4.9 0 0 1 10.6 3.84L11.91 2.81A6.5 6.5 0 0 1 13.19 4.09L12.16 5.4A4.9 4.9 0 0 1 12.77 6.9L14.44 7.1A6.5 6.5 0 0 1 14.44 8.9L12.77 9.1A4.9 4.9 0 0 1 12.16 10.6L13.19 11.91A6.5 6.5 0 0 1 11.91 13.19L10.6 12.16A4.9 4.9 0 0 1 9.1 12.77L8.9 14.44A6.5 6.5 0 0 1 7.1 14.44L6.9 12.77A4.9 4.9 0 0 1 5.4 12.16L4.09 13.19A6.5 6.5 0 0 1 2.81 11.91L3.84 10.6A4.9 4.9 0 0 1 3.23 9.1L1.56 8.9A6.5 6.5 0 0 1 1.56 7.1L3.23 6.9A4.9 4.9 0 0 1 3.84 5.4L2.81 4.09A6.5 6.5 0 0 1 4.09 2.81L5.4 3.84A4.9 4.9 0 0 1 6.9 3.23z" }], ["circle", { cx: 8, cy: 8, r: 2 }]],
  lock: [["rect", { x: 3.5, y: 7, width: 9, height: 6.5, rx: 1.3 }], ["path", { d: "M5.5 7V5a2.5 2.5 0 0 1 5 0v2" }]],
  bell: [["path", { d: "M4 11V7.5a4 4 0 0 1 8 0V11l1 1.5H3zM6.6 14h2.8" }]],
  key: [["circle", { cx: 5.5, cy: 10.5, r: 2.7 }], ["path", { d: "M7.5 8.5 13 3M11 5l1.5 1.5" }]],
  clock: [["circle", { cx: 8, cy: 8, r: 5.5 }], ["path", { d: "M8 5v3.2l2 1.3" }]],
  host: [["rect", { x: 2.5, y: 3, width: 11, height: 4, rx: 1.2 }], ["rect", { x: 2.5, y: 9, width: 11, height: 4, rx: 1.2 }], ["path", { d: "M5 5h.1M5 11h.1" }]],
  disk: [["ellipse", { cx: 8, cy: 4.5, rx: 5, ry: 2 }], ["path", { d: "M3 4.5v7c0 1.1 2.2 2 5 2s5-.9 5-2v-7M3 8c0 1.1 2.2 2 5 2s5-.9 5-2" }]],
  bolt: [["path", { d: "M9 1.8 3.8 9h4l-1 5.2L12.2 7h-4z" }]],
  list: [["path", { d: "M5.5 4.5h8M5.5 8h8M5.5 11.5h8M2.5 4.5h.1M2.5 8h.1M2.5 11.5h.1" }]],
  diff: [["path", { d: "M5 2.5v6M2 5.5h6M8 11.5h6M10.5 2.5 13.5 5.5M13.5 2.5l-3 3" }]],
  out: [["path", { d: "M9.5 2.5h4v4M13.5 2.5 8 8M11.5 9.5v3a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1v-7a1 1 0 0 1 1-1h3" }]],
  ask: [["circle", { cx: 8, cy: 8, r: 5.5 }], ["path", { d: "M6.3 6.3a1.8 1.8 0 1 1 2.4 1.7c-.5.2-.7.6-.7 1.1v.3M8 11.3v.1" }]],
};
function icon(name, extra) {
  const parts = own(ICONS, name) ? ICONS[name] : ICONS.dot;
  const node = s("svg", { class: "i" + (extra ? " " + extra : ""), viewBox: "0 0 16 16", "aria-hidden": "true" });
  for (const part of parts) node.append(s(part[0], part[1]));
  return node;
}

// ---------- words ----------
const STATE = { starting: "Starting", idle: "Idle", working: "Working", waiting: "Waiting", stopped: "Stopped", failed: "Failed" };
const NET = {
  sealed: { label: "Sealed", desc: "The model and nothing else.", long: "Only the model is reachable. Every other request is blocked at the seal and logged, so you can see what the agent tried." },
  gated: { label: "Gated", desc: "The model, plus the hosts you list.", long: "The model, the hosts you list and, if you allow them, the package registries for downloads. Everything else is blocked at the seal and logged." },
  open: { label: "Open", desc: "The model and any public host.", long: "Any public host is reachable, so installs and downloads work, and anything the agent reads can leave. Every request is logged. This computer and private networks stay out of reach." },
  // Not a seal: the mode of an agent that runs on this computer itself (SPEC 14.1). It is never
  // offered as a choice in the seal panel, only shown.
  unrestricted: { label: "Unrestricted", desc: "Not a sandbox: the agent reaches anything this computer can.", long: "This agent runs on this computer, not in a sandbox. It reaches anything this computer can, and Groundstop does not record its requests, so there is no seal to change and no network log." },
};
/** How every view marks a sandbox whose agent runs on this computer. */
const HOST_MARK = "On this computer, not a sandbox";
const THINK = {
  off: { label: "Off", desc: "Answers straight away. Fastest." },
  low: { label: "Low", desc: "A short think before it acts." },
  medium: { label: "Medium", desc: "Thinks things through first. A good default." },
  high: { label: "High", desc: "Longer thought for harder problems." },
  xhigh: { label: "Max", desc: "The model's highest effort. Slowest." },
};
const THINK_LEVELS = ["off", "low", "medium", "high", "xhigh"];
const APPROVE = {
  auto: { label: "Auto", desc: "Everything the agent asks is answered yes. The seal still decides what it can reach." },
  ask: { label: "Ask first", desc: "What the agent asks to do waits for you to approve or deny it." },
};
const REGISTRY_WARNING = "Downloads from a registry can carry anything: a package can bring in code or instructions the agent will follow. And a registry is a side channel: what the agent asks for, and when, reaches a public service, which is a way for information to leave.";
const PROVIDER_STATE = { remote: "remote", stopped: "stopped", starting: "starting…", ready: "ready", external: "ready, started outside Groundstop" };
const stateLabel = (state) => (own(STATE, state) ? STATE[state] : state ? clip(str(state), 40) : "Unknown");
const netLabel = (mode) => (own(NET, mode) ? NET[mode].label : mode ? clip(str(mode), 40) : "Unknown");
const thinkLabel = (level) => (own(THINK, level) ? THINK[level].label : level ? clip(str(level), 20) : "–");
const sandboxName = (sb) => clip(oneLine(str(sb.name)), 300) || sb.id;
const isSandbox = (sb) => Boolean(sb) && typeof sb === "object" && typeof sb.id === "string" && SANDBOX_ID.test(sb.id);
const netMode = (sb) => str(obj(sb.network).mode) || str(sb.network_mode);
/** True for a sandbox whose agent runs on this computer itself, with the user's rights (SPEC 14.1). */
const isHostAgent = (sb) => Boolean(sb) && str(sb.driver) === "host";
/**
 * What the daemon says about agents on this computer: whether the setting is on, whether this
 * computer can run one and the warning. Null from a daemon that does not say, which offers nothing.
 */
function hostAgentsInfo() {
  const ha = app.version ? app.version.host_agents : null;
  if (!ha || typeof ha !== "object" || Array.isArray(ha)) return null;
  return { allowed: ha.allowed === true, ready: ha.ready === true, problem: str(ha.problem), warning: str(ha.warning) };
}
const alive = (sb) => sb.machine === "running";
const approvalsOf = (sb) => arr(sb.approvals).filter((a) => a && typeof a === "object" && (typeof a.id === "string" || typeof a.id === "number"));
const needsYou = (sb) => alive(sb) && (sb.state === "waiting" || approvalsOf(sb).length > 0);
const providerState = (p) => (own(PROVIDER_STATE, p.state) ? PROVIDER_STATE[p.state] : clip(str(p.state), 40) || "unknown");
/** A state the agent reports about itself is a claim, and is shown as one. */
function stateText(sb) {
  let text = stateLabel(sb.state);
  if (sb.state_source === "agent") text += " (agent says)";
  if (sb.supervisor === "unresponsive") text += " · supervisor not answering";
  return text;
}
/** What the agent says it is doing, as one short line, or "". */
function doing(sb) {
  const asks = approvalsOf(sb);
  if (alive(sb) && asks.length) return "asks: " + oneLine(str(asks[0].prompt));
  if (sb.state === "failed") return oneLine(str(sb.error));
  if (sb.state === "working" || sb.state === "waiting") return oneLine(str(sb.activity));
  return "";
}
/** Context use 0..100 from the agent's usage, or null. */
function contextPercent(usage) {
  const u = obj(usage);
  const used = num(u.context_tokens), window_ = num(u.context_window);
  if (used == null || !window_) return null;
  return Math.max(0, Math.min(100, (used / window_) * 100));
}

// ---------- pictures ----------
/**
 * The seal. Shape is the sandbox boundary: a closed ring is sealed, a ring with a gate is gated,
 * a broken ring is open. Colour and motion are the agent: an orbit while it works, an amber
 * pulse while it waits, a red cross when it failed, grey when it is stopped. An agent on this
 * computer has no ring, since it is not in a sandbox: a warning triangle stands in its place.
 */
function seal(mode, state, size) {
  const px = size || 18;
  const host = mode === "unrestricted";
  const tone = state === "waiting" ? " t-warn" : state === "failed" ? " t-crit" : state === "stopped" ? " t-off" : "";
  const label = (host ? HOST_MARK : netLabel(mode)) + (state ? " · " + stateLabel(state) : "");
  const node = s("svg", { class: "seal" + (host ? " host" : "") + tone, width: px, height: px, viewBox: "0 0 20 20", role: "img", "aria-label": label });
  const title = s("title");
  title.textContent = label;
  const ring = host ? s("path", { class: "ring", d: "M10 2.3 17.9 16.3H2.1z", "stroke-linejoin": "round" }) : s("circle", { class: "ring", cx: 10, cy: 10, r: 6.5 });
  if (mode === "open") {
    ring.setAttribute("stroke-dasharray", "6.2 4");
    ring.setAttribute("transform", "rotate(-18 10 10)");
  } else if (mode === "gated") {
    ring.setAttribute("stroke-dasharray", (2 * Math.PI * 6.5 - 7).toFixed(2) + " 7");
  }
  node.append(title, ring);
  if (mode === "gated") node.append(s("circle", { class: "gate", cx: 15.6, cy: 6.7, r: 1.25 }));
  if (state === "working" || state === "starting") {
    node.append(s("path", { class: "orbit", d: "M10 .8a9.2 9.2 0 0 1 9.2 9.2" }), s("circle", { class: "core run", cx: 10, cy: 10, r: 1.7 }));
  } else if (state === "waiting") {
    node.append(s("circle", { class: "core warn beat", cx: 10, cy: 10, r: 2.5 }));
  } else if (state === "failed") {
    node.append(s("path", { class: "core crit", d: "M8.2 8.2l3.6 3.6M11.8 8.2l-3.6 3.6" }));
  } else if (host) {
    // With no state to show, the triangle carries its exclamation mark, so it reads as a warning.
    node.append(s("path", { class: "mark", d: "M10 7.4v3.6M10 13.5v.1" }));
  }
  return node;
}
/** The network mode on its own: a closed lock (sealed), a filter (gated), the globe (open), a warning (on this computer). */
function netIcon(mode, size) {
  const px = size || 16;
  const label = netLabel(mode);
  const node = s("svg", { class: "net n-" + (own(NET, mode) ? mode : "unknown"), width: px, height: px, viewBox: "0 0 20 20", role: "img", "aria-label": label });
  const title = s("title");
  title.textContent = label;
  node.append(title);
  if (mode === "sealed") node.append(s("rect", { class: "f", x: 4, y: 9, width: 12, height: 8.3, rx: 2.2 }), s("path", { d: "M6.6 9V6.6a3.4 3.4 0 0 1 6.8 0V9M10 12.3v1.9" }));
  else if (mode === "gated") node.append(s("path", { class: "f", d: "M2.8 3.8h14.4l-5.4 6.5v4.7l-3.6 2v-6.7z" }));
  else if (mode === "open") node.append(s("circle", { class: "f", cx: 10, cy: 10, r: 7.1 }), s("path", { d: "M2.9 10h14.2M10 2.9c2.9 2.7 2.9 11.5 0 14.2M10 2.9c-2.9 2.7-2.9 11.5 0 14.2" }));
  else if (mode === "unrestricted") node.append(s("path", { class: "f", d: "M10 2.6 17.7 16.4H2.3z" }), s("path", { d: "M10 7.9v3.6M10 13.9v.1" }));
  else node.append(s("circle", { cx: 10, cy: 10, r: 7.1, "stroke-dasharray": "2 3" }));
  return node;
}
/** A small progress ring, used for how full the agent's context is. */
function ring(percent, size, width) {
  const px = size || 16, w = width || 2;
  const r = (20 - w) / 2 - 0.5, c = 2 * Math.PI * r;
  const p = Math.max(0, Math.min(100, num(percent) || 0));
  const tone = p > 85 ? "crit" : p > 65 ? "warn" : "ion";
  return s("svg", { class: "ring-m r-" + tone, width: px, height: px, viewBox: "0 0 20 20", "aria-hidden": "true" },
    s("circle", { class: "bg", cx: 10, cy: 10, r: r, fill: "none", "stroke-width": w }),
    s("circle", { class: "fg", cx: 10, cy: 10, r: r, fill: "none", "stroke-width": w, "stroke-linecap": "round", "stroke-dasharray": ((p / 100) * c).toFixed(2) + " " + c.toFixed(2), transform: "rotate(-90 10 10)" }));
}
/** The mark, drawn here so its sun can rise: the same picture as /assets/mark.svg. */
function heroMark() {
  return s("svg", { class: "hero-mark", viewBox: "0 0 64 64", "aria-hidden": "true" },
    s("defs", null, s("clipPath", { id: "sky" }, s("rect", { width: 64, height: 43.5 }))),
    s("rect", { width: 64, height: 64, rx: 15, fill: "#100F0E" }),
    s("g", { "clip-path": "url(#sky)" },
      s("circle", { class: "halo", cx: 32, cy: 26.5, r: 14, fill: "#FFCC00" }),
      s("circle", { class: "sun", cx: 32, cy: 26.5, r: 14, fill: "#FFCC00" })),
    s("rect", { x: 9, y: 43.5, width: 46, height: 6.5, fill: "#ECE8DF" }));
}
function alertBox(tone, text, extra) {
  return h("div", { class: "alert " + tone }, icon(tone === "crit" ? "x" : tone === "info" ? "info" : "warn"), h("div", null, h("div", { text: text }), extra || null));
}
/** A small labelled meter bar, 0..1. */
function meter(fraction, tone) {
  const bar = h("span", { class: "meter" + (tone ? " " + tone : "") });
  const fill = h("i");
  fill.style.width = (Math.max(0, Math.min(1, num(fraction) || 0)) * 100).toFixed(1) + "%";
  bar.append(fill);
  return bar;
}

// ---------- toasts, sheets, menus ----------
const toastSeen = new Map();
function toast(text, tone) {
  const message = clip(str(text), 400);
  const last = toastSeen.get(message);
  if (last && Date.now() - last < 4000) return; // the same words twice in a row are one toast
  toastSeen.set(message, Date.now());
  if (toastSeen.size > 50) toastSeen.clear();
  const node = h("div", { class: "toast" + (tone === "error" ? " err" : tone === "good" ? " good" : ""), role: tone === "error" ? "alert" : "status" },
    tone === "error" ? icon("warn") : tone === "good" ? icon("check") : null, h("span", { text: message }));
  const holder = $("toasts");
  if (!holder) return;
  holder.append(node);
  while (holder.childElementCount > 4) holder.firstElementChild.remove();
  setTimeout(() => node.remove(), tone === "error" ? 7000 : 3500);
}

const sheets = [];
/**
 * A modal sheet. Content is built by the caller from nodes. Escape and the scrim close it; focus
 * stays inside while it is open and goes back where it was when it closes.
 */
function openSheet(options) {
  const opts = options || {};
  const before = document.activeElement;
  const close = h("button", { class: "icon", type: "button", "aria-label": "Close" }, icon("x"));
  const titleId = "sheet-t-" + Math.random().toString(36).slice(2, 8);
  const body = h("div", { class: "sheet-body" });
  const head = h("div", { class: "sheet-head" }, opts.icon || null, h("h2", { id: titleId, text: opts.title || "" }), h("span", { class: "spacer" }), opts.headExtra || null, close);
  const card = h("div", { class: "sheet" + (opts.wide ? " wide" : "") + (opts.small ? " small" : ""), role: "dialog", "aria-modal": "true", "aria-labelledby": titleId, tabindex: "-1" }, head, body);
  const scrim = h("div", { class: "modal" }, card);
  const sheet = { root: card, body: body, head: head, closed: false, onClose: opts.onClose || null, close: null };
  sheet.close = () => {
    if (sheet.closed) return;
    sheet.closed = true;
    scrim.remove();
    const at = sheets.indexOf(sheet);
    if (at >= 0) sheets.splice(at, 1);
    if (sheet.onClose) { try { sheet.onClose(); } catch (error) { /* closing never throws */ } }
    if (before instanceof HTMLElement && before.isConnected) before.focus();
  };
  close.addEventListener("click", sheet.close);
  scrim.addEventListener("mousedown", (event) => { if (event.target === scrim) sheet.close(); });
  scrim.addEventListener("keydown", (event) => {
    if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); sheet.close(); return; }
    if (event.key !== "Tab") return;
    const focusable = Array.from(card.querySelectorAll("button, [href], input, select, textarea, summary, [tabindex]:not([tabindex='-1'])")).filter((el) => !el.disabled && el.offsetParent !== null);
    if (!focusable.length) return;
    const first = focusable[0], last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  });
  document.body.append(scrim);
  sheets.push(sheet);
  setTimeout(() => { if (!sheet.closed && !card.contains(document.activeElement)) card.focus(); }, 0);
  return sheet;
}
/**
 * Ask a yes-or-no question in a sheet. Resolves true only on the button that says yes. more may
 * hold extra, a node shown under the text, and cancelFirst, which puts the focus on Cancel so that
 * Enter alone never says yes.
 */
function confirmBox(title, text, okLabel, danger, more) {
  const opts = more || {};
  return new Promise((resolve) => {
    let answer = false;
    const sheet = openSheet({ title: title, small: true, onClose: () => resolve(answer) });
    const ok = h("button", { class: "btn " + (danger ? "danger-solid" : "primary"), type: "button", text: okLabel || "OK" });
    const cancel = h("button", { class: "btn", type: "button", text: "Cancel" });
    ok.addEventListener("click", () => { answer = true; sheet.close(); });
    cancel.addEventListener("click", () => sheet.close());
    sheet.body.append(h("p", { class: "soft prose", text: text }), opts.extra instanceof Node ? opts.extra : null, h("div", { class: "row end" }, cancel, ok));
    setTimeout(() => (opts.cancelFirst ? cancel : ok).focus(), 0);
  });
}
/**
 * Ask the user to confirm that an agent runs on this computer, with the daemon's own warning and
 * the folder it names ("" is a new, empty folder). Every start asks: the caller sends the token
 * once, with the same request, and keeps nothing of it.
 */
function confirmHostRun(host) {
  const folder = str(host.folder);
  const where = h("div", { class: "hostfolder" }, h("h3", { class: "micro", text: "Folder" }),
    folder ? h("div", { class: "path" }, h("span", { text: clip(folder, 2000) })) : h("div", { class: "soft", text: "A new, empty folder that Groundstop makes for it" }));
  const warning = clip(str(host.warning), 2000) || "The agent will run on this computer, not in a sandbox, with your rights. Its changes land in the folder at once, with no review.";
  return confirmBox("Run this agent on this computer?", warning, "Run on this computer", true, { extra: where, cancelFirst: true });
}

let openMenu = null;
function closeMenu() {
  if (!openMenu) return;
  const was = openMenu;
  openMenu = null;
  was.node.remove();
  if (was.anchor && was.anchor.isConnected) was.anchor.setAttribute("aria-expanded", "false");
}
/**
 * A menu under a button. Entries are {icon, label, run, disabled, danger, warn, checked, hint} or
 * "-". A warn entry has its icon in the warning colour and its hint shown in full: a warning is
 * there to be read, not cut short.
 * Arrow keys move, Enter picks, Escape closes.
 */
function menu(anchor, entries, opts) {
  if (openMenu && openMenu.anchor === anchor) { closeMenu(); return; }
  closeMenu();
  const node = h("div", { class: "menu", role: "menu" });
  for (const entry of entries) {
    if (entry === "-") { node.append(h("hr")); continue; }
    if (entry.heading) { node.append(h("div", { class: "menu-h micro", text: entry.heading })); continue; }
    const button = h("button", { type: "button", role: entry.checked != null ? "menuitemradio" : "menuitem", class: (entry.danger ? "danger" : "") + (entry.warn ? " warn" : "") + (entry.checked ? " on" : ""), disabled: entry.disabled, "aria-checked": entry.checked != null ? String(Boolean(entry.checked)) : null },
      entry.icon ? (entry.icon instanceof Node ? entry.icon : icon(entry.icon)) : h("span", { class: "noi" }),
      h("span", { class: "ml" }, h("span", { text: entry.label }), entry.hint ? h("span", { class: "mh", text: entry.hint }) : null),
      entry.checked ? icon("check", "tick") : null);
    button.addEventListener("click", () => { closeMenu(); entry.run(); });
    node.append(button);
  }
  node.addEventListener("keydown", (event) => {
    const items = Array.from(node.querySelectorAll("button:not(:disabled)"));
    const at = items.indexOf(document.activeElement);
    if (event.key === "ArrowDown") { event.preventDefault(); (items[at + 1] || items[0]).focus(); }
    else if (event.key === "ArrowUp") { event.preventDefault(); (items[at - 1] || items[items.length - 1]).focus(); }
    else if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); closeMenu(); anchor.focus(); }
    else if (event.key === "Tab") closeMenu();
  });
  document.body.append(node);
  const box = anchor.getBoundingClientRect();
  const width = node.offsetWidth || 220, height = node.offsetHeight || 200;
  const up = opts && opts.up ? true : box.bottom + height + 8 > window.innerHeight && box.top - height - 8 > 0;
  node.style.top = Math.max(8, up ? box.top - height - 6 : box.bottom + 6) + "px";
  node.style.left = Math.max(8, Math.min(window.innerWidth - width - 8, (opts && opts.alignLeft ? box.left : box.right - width))) + "px";
  anchor.setAttribute("aria-expanded", "true");
  openMenu = { node: node, anchor: anchor };
  const first = node.querySelector("button.on:not(:disabled)") || node.querySelector("button:not(:disabled)");
  if (first) first.focus();
}
document.addEventListener("mousedown", (event) => {
  if (openMenu && event.target instanceof Node && !openMenu.node.contains(event.target) && !openMenu.anchor.contains(event.target)) closeMenu();
});
window.addEventListener("resize", closeMenu);

async function copyText(text, what) {
  try {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      await navigator.clipboard.writeText(text);
      toast((what || "Text") + " copied", "good");
      return true;
    }
  } catch (error) { /* fall through */ }
  toast("This browser did not allow copying.", "error");
  return false;
}
function copyButton(getText, what, extraClass) {
  const button = h("button", { class: "icon copy" + (extraClass ? " " + extraClass : ""), type: "button", "aria-label": "Copy " + (what || "text").toLowerCase(), title: "Copy" }, icon("copy"));
  button.addEventListener("click", (event) => { event.stopPropagation(); event.preventDefault(); copyText(getText(), what); });
  return button;
}

// ---------- the API ----------
const app = {
  signedOut: false, view: null, timer: null, ticking: false, again: false, tickCount: 0,
  sandboxes: [], loaded: false, listError: "", byId: new Map(),
  providers: [], providersLoaded: false, providersError: "", providerBusy: {},
  overview: null, overviewAt: 0, samples: [],
  version: null, session: null, doctor: null, doctorAt: 0,
  firstImages: new Map(), // sandbox id -> {text, urls}: images of a first message sent from the new-sandbox page
  seen: new Map(), unread: new Set(), lastStates: new Map(),
};
const features = new Map(); // route name -> time it may be asked again

/** False while a route answered that it is not there, until it is time to ask again. */
function has(feature) {
  const until = features.get(feature);
  if (until == null) return true;
  if (Date.now() >= until) { features.delete(feature); return true; }
  return false;
}
function lacks(feature) {
  if (!features.has(feature)) {
    features.set(feature, Date.now() + FEATURE_RETRY_MS);
    if (typeof renderSoon === "function") renderSoon();
  }
}

function ApiError(status, code, message, detail) {
  this.name = "ApiError";
  this.status = status;
  this.code = code;
  this.message = message;
  this.detail = detail || {};
  this.missing = false;
}
ApiError.prototype = Object.create(Error.prototype);
ApiError.prototype.constructor = ApiError;

/**
 * One call. HTTP 401 from any call means signed out, and ends everything. With a feature name, an
 * answer of 404, 405 or 501 says the daemon does not have that route yet: the feature is put aside
 * and the page stops asking for a while.
 */
async function api(method, path, body, feature) {
  if (app.signedOut) throw new ApiError(401, "signed_out", "Signed out");
  if (feature && !has(feature)) {
    const error = new ApiError(501, "not_supported", "The daemon does not offer this yet.");
    error.missing = true;
    throw error;
  }
  const init = { method: method, headers: { accept: "application/json" }, credentials: "same-origin", cache: "no-store" };
  if (body !== undefined) {
    init.headers["content-type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  let timeout = null;
  if (method === "GET" && typeof AbortController === "function") {
    const abort = new AbortController();
    init.signal = abort.signal;
    timeout = setTimeout(() => abort.abort(), GET_TIMEOUT_MS);
  }
  let response;
  let data = null;
  let unread = false;
  try {
    response = await fetch(path, init);
    if (response.status !== 204 && response.status !== 401) {
      try { data = await response.json(); } catch (error) { unread = true; }
    }
  } catch (error) {
    throw new ApiError(0, "unreachable", "The web app is not answering. If it has stopped, run: groundstop web start");
  } finally {
    if (timeout) clearTimeout(timeout);
  }
  if (response.status === 401) {
    if (typeof showSignedOut === "function") showSignedOut();
    throw new ApiError(401, "signed_out", "Signed out");
  }
  if (!response.ok) {
    const detail = data && data.error && typeof data.error === "object" ? data.error : {};
    const error = new ApiError(response.status, str(detail.code), clip(str(detail.message), 600) || response.statusText || "HTTP " + response.status, detail);
    if (feature && (response.status === 404 || response.status === 405 || response.status === 501) && !/^(sandbox_|stale_|acceptance_)/.test(error.code)) {
      error.missing = true;
      lacks(feature);
    }
    throw error;
  }
  if (response.status === 204) return {};
  if (method === "GET" && (unread || !data || typeof data !== "object")) {
    throw new ApiError(response.status, "unreadable", "The web app sent an answer this page could not read.");
  }
  return data && typeof data === "object" ? data : {};
}
/** Report a failed action where the user will see it; a missing route says so once. */
function fail(error, what) {
  if (!error || error.status === 401) return;
  if (error.missing) { toast((what ? what + ": " : "") + "the daemon does not offer this yet.", "error"); return; }
  toast((what ? what + ": " : "") + (error.message || "something went wrong"), "error");
}
const sbPath = (id, rest) => "/api/v1/sandboxes/" + id + (rest ? "/" + rest : "");
