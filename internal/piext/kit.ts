// The Groundstop kit: guard rails for models that are weaker than the ones pi was tuned on.
// Mounted read-only like gate.ts and environment.ts. It guides a cooperative agent and controls
// nothing: the seal, approvals and file review stay outside the VM.
//
// Each mechanism is a toggle, because harness effects differ from model to model (see
// docs/research/agent-harness-design-patterns.md). The driver passes them in GROUNDSTOP_KIT, a JSON object
// such as {"repair":true,"loopGuard":false}; "off" turns everything off. Missing keys use DEFAULTS.
//
//   repair       fixes tool calls before pi validates them: foreign tool names (shell -> bash),
//                argument names other agents use (file_path -> path, old_string -> oldText),
//                "None"-style placeholders in optional arguments, JSON sent as a string where an
//                object or array belongs, and code fences or a {name, arguments} wrapper around the
//                arguments. The model sees its call as corrected, plus a one-time note naming the fix.
//                pi 1.5.2 already coerces "42" to 42, null for omitted optionals and bad escapes.
//   formatGuard  after `formatStrikes` malformed calls in a row, shows the model the tool's exact
//                arguments; two more and the run stops (mini-swe-agent stops at three).
//   loopGuard    hashes each call's tool, arguments and result (Crush's method, so polling a test
//                run whose output changes is not a loop). A call repeated more than `loopRepeats`
//                times in the last 10 gets a hint, the next trip asks for a new plan, the third stops.
//   lengthGuard  a reply cut off at the output limit with no tool call (runaway reasoning) is
//                answered with a request to reply briefly, twice; the third stops.
//   syntaxCheck  after write, edit and bash, files under the workspace that changed during the call
//                (.js .mjs .cjs .json .py .sh, and inline scripts and import maps in .html) are
//                checked for syntax errors, and the errors are added to the tool's result. Bash
//                edits (sed, python, heredocs) are where broken files used to go unnoticed.
//   editRescue   an edit whose oldText is not in the file is retried with indentation ignored when
//                that finds one place (the new text is re-indented to match); when nothing matches,
//                the result shows the closest lines of the file with their numbers.
//   sleepGuard   a bash command that sleeps longer than two minutes is refused: sleeping passes time
//                and does no work. job_wait is the way to wait for something.
//   clock        with a deadline (GROUNDSTOP_UNTIL, set from agent.until), tool results carry the
//                local time and the time left every half hour, and once when the deadline passes.
//   jobs         job_start, job_wait and job_stop tools: commands that run in the background (dev
//                servers, long builds and test runs) without blocking the agent.
//
// Every intervention is a "groundstop-kit" custom message (pi reports it as an entry_appended event,
// which the supervisor passes on), and a line in /tmp/groundstop-kit.jsonl that the eval suite reads.
// On the host (GROUNDSTOP_PLACE=host, SPEC 14.1) the log and the jobs' output live in the sandbox's
// own folder (GROUNDSTOP_KIT_LOG, GROUNDSTOP_JOBS_DIR), since agents there share one /tmp.
import { execFileSync, spawn } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const TYPE = "groundstop-kit";
const LOG = process.env.GROUNDSTOP_KIT_LOG || "/tmp/groundstop-kit.jsonl";
const WINDOW = 10;
const DEFAULTS = {
  repair: true, formatGuard: true, loopGuard: true, lengthGuard: true, loopRepeats: 5, formatStrikes: 3,
  syntaxCheck: true, editRescue: true, sleepGuard: true, clock: true, jobs: true,
};
type Config = typeof DEFAULTS;

function readConfig(): Config {
  const raw = (process.env.GROUNDSTOP_KIT ?? "").trim();
  if (raw === "off")
    return { ...DEFAULTS, repair: false, formatGuard: false, loopGuard: false, lengthGuard: false, syntaxCheck: false, editRescue: false, sleepGuard: false, clock: false, jobs: false };
  try {
    const given = raw ? JSON.parse(raw) : {};
    return { ...DEFAULTS, ...Object.fromEntries(Object.entries(given).filter(([key, value]) => key in DEFAULTS && typeof value === typeof (DEFAULTS as any)[key])) };
  } catch {
    return DEFAULTS;
  }
}

function log(kind: string, data: Record<string, unknown>) {
  try {
    fs.appendFileSync(LOG, JSON.stringify({ t: Date.now(), kind, ...data }) + "\n");
  } catch {}
}

// ---------- repair ----------

const TOOL_ALIASES: Record<string, string[]> = {
  bash: ["shell", "sh", "terminal", "run", "run_command", "run_shell_command", "runcommand", "execute", "execute_command", "exec", "bash_command", "command", "cmd", "console"],
  read: ["read_file", "readfile", "view", "view_file", "cat", "open", "open_file", "file_read", "get_file"],
  write: ["write_file", "writefile", "create_file", "create", "save_file", "file_write", "save"],
  edit: ["edit_file", "editfile", "str_replace", "str_replace_editor", "replace", "apply_edit", "file_edit", "multiedit", "multi_edit", "search_replace", "replace_in_file"],
  ls: ["list", "list_dir", "list_files", "listdir", "dir"],
  grep: ["search", "search_files", "rg", "ripgrep", "grep_search"],
  find: ["glob", "find_files", "file_search"],
};
const KEY_ALIASES: Record<string, string[]> = {
  path: ["file_path", "filepath", "file", "filename", "file_name", "target_file", "absolute_path"],
  command: ["cmd", "script", "shell_command", "bash_command", "commands"],
  content: ["contents", "file_text", "text", "data", "body"],
  oldText: ["old_string", "old_str", "old_text", "oldString", "search", "find", "original"],
  newText: ["new_string", "new_str", "new_text", "newString", "replace", "replacement"],
  edits: ["changes", "replacements"],
  offset: ["start_line", "line_start", "start", "from_line"],
  limit: ["max_lines", "line_count", "lines", "num_lines"],
  pattern: ["query", "regex", "search_term"],
};
const PLACEHOLDER = /^(?:none|null|nil|undefined|n\/a|na|nan|false\s*\|\s*none)$/i;

const typeOf = (schema: any): string | undefined => schema?.type ?? schema?.anyOf?.find((s: any) => s?.type && s.type !== "null")?.type;
const normalName = (name: string) => name.replace(/^(?:functions|tools|default_api)[.:]/i, "").replace(/[^A-Za-z0-9_]/g, "").toLowerCase();

/** The model's original arguments text, kept by pi in argumentsError when it could not parse it. */
function rawArguments(error: string): string | null {
  const at = error.indexOf("Received arguments:\n");
  return at < 0 ? null : error.slice(at + "Received arguments:\n".length);
}
function parseLoose(text: string): any {
  let t = text.trim().replace(/^```(?:json)?\s*/i, "").replace(/\s*```$/, "");
  t = t.replace(/,\s*([}\]])/g, "$1"); // trailing commas
  return JSON.parse(t);
}

/** Fixes one argument object against its schema; returns the fixes made, in words. */
function repairArgs(args: any, schema: any, fixes: string[], at = ""): any {
  if (!args || typeof args !== "object" || Array.isArray(args) || typeOf(schema) !== "object") return args;
  const props = schema.properties ?? {};
  const required = new Set<string>(schema.required ?? []);
  const out: any = { ...args };
  // a {name, arguments} or {function, parameters} wrapper around the real arguments
  for (const [outer, inner] of [["name", "arguments"], ["function", "parameters"], ["tool", "args"]]) {
    if (!(outer in props) && !(inner in props) && Object.keys(out).length <= 2 && out[inner] && typeof out[inner] === "object" && !Array.isArray(out[inner])) {
      fixes.push(`unwrapped the arguments from "${inner}"`);
      return repairArgs(out[inner], schema, fixes, at);
    }
  }
  // pi's edit takes edits[{oldText, newText}] and accepts a top-level oldText/newText pair, which
  // it wraps itself; a top-level old_string/new_string pair only needs renaming to reach that path
  const itemProps = props.edits?.items?.properties ?? {};
  const topLevel = (key: string) => key in props || (at === "" && key in itemProps && !("edits" in out));
  for (const [canonical, aliases] of Object.entries(KEY_ALIASES)) {
    if (!topLevel(canonical) || canonical in out) continue;
    const alias = aliases.find((name) => name in out && !(name in props));
    if (!alias) continue;
    out[canonical] = out[alias];
    delete out[alias];
    fixes.push(`argument "${at}${alias}" is "${at}${canonical}"`);
  }
  for (const [key, value] of Object.entries(out)) {
    const child = props[key];
    if (!child) continue;
    const type = typeOf(child);
    if (typeof value === "string" && !required.has(key) && (PLACEHOLDER.test(value.trim()) || (value.trim() === "" && type !== "string"))) {
      delete out[key];
      fixes.push(`dropped the placeholder "${value}" for optional "${at}${key}"`);
      continue;
    }
    if (typeof value === "string" && (type === "object" || type === "array") && /^\s*[[{]/.test(value)) {
      try {
        out[key] = parseLoose(value);
        fixes.push(`"${at}${key}" was JSON inside a string`);
      } catch {}
    }
    if (type === "array" && Array.isArray(out[key]) && typeOf(child.items) === "object") {
      out[key] = out[key].map((item: any, i: number) => repairArgs(item, child.items, fixes, `${at}${key}.${i}.`));
    } else if (type === "object" && out[key] && typeof out[key] === "object") {
      out[key] = repairArgs(out[key], child, fixes, `${at}${key}.`);
    }
  }
  return out;
}

function repairCall(block: any, tools: Map<string, any>): { block: any; fixes: string[] } {
  const fixes: string[] = [];
  let name = String(block.name ?? "");
  if (!tools.has(name)) {
    const wanted = normalName(name);
    const target = tools.has(wanted) ? wanted : Object.entries(TOOL_ALIASES).find(([tool, aliases]) => tools.has(tool) && aliases.includes(wanted))?.[0];
    if (target) {
      fixes.push(`the tool is "${target}", not "${name}"`);
      name = target;
    }
  }
  let args = block.arguments;
  let argumentsError = block.argumentsError;
  if (argumentsError) {
    const raw = rawArguments(String(argumentsError));
    try {
      const parsed = raw === null ? null : parseLoose(raw);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        args = parsed;
        argumentsError = undefined;
        fixes.push("the arguments were not plain JSON");
      }
    } catch {}
  }
  const schema = tools.get(name);
  if (schema && !argumentsError) args = repairArgs(args, schema, fixes);
  if (!fixes.length) return { block, fixes };
  const fixed: any = { ...block, name, arguments: args };
  if (argumentsError) fixed.argumentsError = argumentsError;
  else delete fixed.argumentsError;
  return { block: fixed, fixes };
}

// ---------- guards ----------

const FORMAT_ERROR = /^(?:Validation failed for tool|Invalid arguments for tool|Tool .{1,80} not found)/;
const resultText = (result: any) => (result?.content ?? []).map((part: any) => (part?.type === "text" ? part.text : `[${part?.type}]`)).join("\n");
function stable(value: any): string {
  if (Array.isArray(value)) return `[${value.map(stable).join(",")}]`;
  if (value && typeof value === "object") return `{${Object.keys(value).sort().map((key) => `${JSON.stringify(key)}:${stable(value[key])}`).join(",")}}`;
  return JSON.stringify(value);
}
const short = (text: string, n = 160) => (text.length > n ? `${text.slice(0, n)}…` : text);

function describeTool(name: string, schema: any): string {
  const props = schema?.properties ?? {};
  const required = new Set<string>(schema?.required ?? []);
  const fields = Object.entries(props).map(([key, child]: [string, any]) => `${key}${required.has(key) ? "" : "?"}: ${typeOf(child) ?? "any"}${typeOf(child) === "array" && child.items?.properties ? ` of {${Object.keys(child.items.properties).join(", ")}}` : ""}`);
  return `${name}(${fields.join(", ")})`;
}

// ---------- syntax check ----------

const SKIP_DIRS = new Set(["node_modules", ".git", "vendor", ".shots", "dist", "build", ".cache", "__pycache__", ".venv", "venv", "target", ".next", "coverage"]);
const CHECKED = new Set([".js", ".mjs", ".cjs", ".json", ".py", ".sh", ".html", ".htm"]);
const MAX_SCAN = 5000; // files looked at per scan
const MAX_CHECKS = 8; // files checked per tool call

/** Files under root with a checked extension whose content changed at or after since (ms). */
function changedFiles(root: string, since: number): string[] {
  const out: string[] = [];
  let seen = 0;
  const walk = (dir: string) => {
    let entries: fs.Dirent[];
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (seen++ > MAX_SCAN || out.length >= MAX_CHECKS) return;
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        if (!SKIP_DIRS.has(entry.name) && !entry.name.startsWith(".")) walk(full);
      } else if (entry.isFile() && CHECKED.has(path.extname(entry.name).toLowerCase())) {
        try {
          if (fs.statSync(full).mtimeMs >= since) out.push(full);
        } catch {}
      }
    }
  };
  walk(root);
  return out;
}

const run = (cmd: string, args: string[], input?: string) => {
  try {
    execFileSync(cmd, args, { input, timeout: 8000, stdio: ["pipe", "pipe", "pipe"], maxBuffer: 1 << 20 });
    return null;
  } catch (err: any) {
    if (err?.code === "ENOENT") return null; // no such checker here
    return String(err?.stderr ?? "").trim() || String(err?.message ?? "failed");
  }
};

/** The first lines of node's report: where, the line itself, the caret, and the error. */
function nodeError(report: string, file: string, lineOffset = 0): string {
  const lines = report.split("\n").filter((l) => l.trim() && !/^\s+at /.test(l) && !/^Node\.js v/.test(l));
  const where = lines[0]?.match(/:(\d+)$/);
  const head = where ? `${file}:${Number(where[1]) + lineOffset}` : file;
  const message = lines.find((l) => /^\w*Error\b/.test(l)) ?? lines[lines.length - 1] ?? "syntax error";
  const code = where && lines[1] ? `\n    ${lines[1].trim().slice(0, 160)}` : "";
  return `${head}: ${message}${code}`;
}

function checkJs(file: string, shown: string, module: boolean | null): string | null {
  const report = run(process.execPath, ["--check", file]);
  if (!report) return null;
  // a .js file that uses import/export in a project without "type": "module"
  if (module !== false && /Cannot use import statement|Unexpected token 'export'/.test(report)) {
    const again = run(process.execPath, ["--input-type=module", "--check"], fs.readFileSync(file, "utf8"));
    return again ? nodeError(again, shown) : null;
  }
  return nodeError(report, shown);
}

function checkHtml(file: string, shown: string): string[] {
  const text = fs.readFileSync(file, "utf8");
  const errors: string[] = [];
  const script = /<script\b([^>]*)>([\s\S]*?)<\/script>/gi;
  let m: RegExpExecArray | null;
  while ((m = script.exec(text)) && errors.length < 3) {
    const attrs = m[1], body = m[2];
    if (/\bsrc\s*=/.test(attrs) || !body.trim()) continue;
    const type = (attrs.match(/\btype\s*=\s*["']?([^"'\s>]+)/i)?.[1] ?? "").toLowerCase();
    const line = text.slice(0, m.index + m[0].indexOf(">") + 1).split("\n").length - 1;
    if (type === "importmap" || type === "application/json" || type === "application/ld+json") {
      try {
        JSON.parse(body);
      } catch (err: any) {
        errors.push(`${shown}:${line + 1}: the <script type="${type}"> is not valid JSON: ${err.message}`);
      }
      continue;
    }
    if (type && type !== "module" && type !== "text/javascript" && type !== "application/javascript") continue;
    const report = run(process.execPath, [`--input-type=${type === "module" ? "module" : "commonjs"}`, "--check"], body);
    if (report) errors.push(nodeError(report, shown, line));
  }
  return errors;
}

/** Syntax errors in files, as lines for the model; empty when all is well. */
function syntaxErrors(files: string[], root: string): string[] {
  const errors: string[] = [];
  const deadline = Date.now() + 10000;
  for (const file of files) {
    if (Date.now() > deadline) break;
    let size = 0;
    try {
      size = fs.statSync(file).size;
    } catch {
      continue; // removed again
    }
    if (size > 2 << 20) continue;
    const shown = path.relative(root, file) || file;
    const ext = path.extname(file).toLowerCase();
    try {
      if (ext === ".json") {
        if (/^(?:tsconfig|jsconfig)\b.*\.json$|^\.?eslintrc|^\.babelrc/.test(path.basename(file))) continue; // JSON with comments
        try {
          JSON.parse(fs.readFileSync(file, "utf8"));
        } catch (err: any) {
          errors.push(`${shown}: invalid JSON: ${err.message}`);
        }
      } else if (ext === ".js" || ext === ".mjs" || ext === ".cjs") {
        const e = checkJs(file, shown, ext === ".mjs" ? true : ext === ".cjs" ? false : null);
        if (e) errors.push(e);
      } else if (ext === ".py") {
        const e = run("python3", ["-c", PY_CHECK, file, shown]);
        if (e) errors.push(e.split("\n").slice(-2).join("\n"));
      } else if (ext === ".sh") {
        const e = run(fs.existsSync("/bin/bash") ? "/bin/bash" : "/bin/sh", ["-n", file]);
        if (e) errors.push(e.replaceAll(file, shown).split("\n").slice(0, 3).join("\n    "));
      } else if (ext === ".html" || ext === ".htm") {
        errors.push(...checkHtml(file, shown));
      }
    } catch {}
  }
  return errors;
}

const PY_CHECK = `import ast, sys
try:
    ast.parse(open(sys.argv[1], encoding="utf-8", errors="replace").read(), sys.argv[2])
except SyntaxError as e:
    sys.exit(f"{sys.argv[2]}:{e.lineno}: SyntaxError: {e.msg}\\n    {(e.text or '').strip()[:160]}")`;

// ---------- edit rescue ----------

const lf = (text: string) => text.replace(/\r\n?/g, "\n");
/** pi's own loose comparison (edit-diff.js normalizeForFuzzyMatch), so the kit steps in only where pi would fail. */
function piNormal(text: string): string {
  return text
    .normalize("NFKC")
    .split("\n")
    .map((line) => line.trimEnd())
    .join("\n")
    .replace(/[‘’‚‛]/g, "'")
    .replace(/[“”„‟]/g, '"')
    .replace(/[‐‑‒–—―−]/g, "-")
    .replace(/[  -   　]/g, " ");
}
const indentOf = (line: string) => line.match(/^[ \t]*/)![0];
const firstIndent = (lines: string[]) => indentOf(lines.find((l) => l.trim()) ?? "");

/**
 * Finds oldText in content with each line's leading whitespace ignored. Returns the file's own
 * text for the match and newText re-indented to fit, or null unless there is exactly one match
 * and the indentation differs by a plain prefix.
 */
function rescueEdit(content: string, oldText: string, newText: string): { oldText: string; newText: string } | null {
  const file = content.split("\n");
  const old = lf(oldText).split("\n");
  while (old.length > 1 && !old[old.length - 1].trim()) old.pop();
  while (old.length > 1 && !old[0].trim()) old.shift();
  if (!old.some((l) => l.trim())) return null;
  const key = (l: string) => piNormal(l).trim();
  const want = old.map(key);
  const hits: number[] = [];
  for (let i = 0; i + want.length <= file.length && hits.length < 2; i++) {
    let ok = true;
    for (let j = 0; j < want.length && ok; j++) ok = key(file[i + j]) === want[j];
    if (ok) hits.push(i);
  }
  if (hits.length !== 1) return null;
  const found = file.slice(hits[0], hits[0] + want.length);
  const from = firstIndent(old), to = firstIndent(found);
  let shift: (line: string) => string;
  if (to.startsWith(from)) {
    const extra = to.slice(from.length);
    shift = (line) => (line.trim() ? extra + line : line);
  } else if (from.startsWith(to)) {
    const cut = from.length - to.length;
    shift = (line) => (line.slice(0, cut).trim() === "" ? line.slice(Math.min(cut, indentOf(line).length)) : line);
  } else return null; // tabs against spaces: leave it to the model
  return { oldText: found.join("\n"), newText: lf(newText).split("\n").map(shift).join("\n") };
}

/** Bigram overlap of two trimmed lines, 0..1. */
function likeness(a: string, b: string): number {
  a = a.trim();
  b = b.trim();
  if (a === b) return 1;
  if (a.length < 2 || b.length < 2) return 0;
  const grams = new Map<string, number>();
  for (let i = 0; i < a.length - 1; i++) grams.set(a.slice(i, i + 2), (grams.get(a.slice(i, i + 2)) ?? 0) + 1);
  let common = 0;
  for (let i = 0; i < b.length - 1; i++) {
    const g = b.slice(i, i + 2), n = grams.get(g) ?? 0;
    if (n > 0) {
      common++;
      grams.set(g, n - 1);
    }
  }
  return (2 * common) / (a.length + b.length - 2);
}

/** The lines of content most like oldText, numbered, or null when nothing is close. */
function closestLines(content: string, oldText: string): string | null {
  const file = content.split("\n");
  const old = lf(oldText).split("\n").filter((l) => l.trim()).slice(0, 12);
  if (!old.length || file.length > 20000) return null;
  let best = -1, bestScore = 0;
  for (let i = 0; i < file.length; i++) {
    if (likeness(file[i], old[0]) < 0.5) continue;
    let score = 0;
    for (let j = 0, k = i; j < old.length && k < file.length; j++, k++) {
      while (k < file.length && !file[k].trim()) k++;
      score += k < file.length ? likeness(file[k], old[j]) : 0;
    }
    if (score > bestScore) [best, bestScore] = [i, score];
  }
  if (best < 0 || bestScore / old.length < 0.5) return null;
  const start = Math.max(0, best - 2), end = Math.min(file.length, best + old.length + 4);
  const width = String(end).length;
  return file.slice(start, end).map((l, i) => `${String(start + i + 1).padStart(width)}| ${l.slice(0, 200)}`).join("\n");
}

// ---------- sleep guard and clock ----------

const MAX_SLEEP = 120;
/** The longest single sleep in a shell command, in seconds. */
function longestSleep(command: string): number {
  let longest = 0;
  for (const m of command.matchAll(/\bsleep\s+((?:\d+(?:\.\d+)?[smhd]?\s*)+)/g)) {
    let total = 0;
    for (const part of m[1].matchAll(/(\d+(?:\.\d+)?)([smhd]?)/g)) total += Number(part[1]) * ({ "": 1, s: 1, m: 60, h: 3600, d: 86400 } as any)[part[2]];
    longest = Math.max(longest, total);
  }
  for (const m of command.matchAll(/\b(?:time\.)?sleep\s*\(\s*(\d+(?:\.\d+)?)\s*\)/g)) longest = Math.max(longest, Number(m[1]));
  return longest;
}

/** Minutes east of UTC from a POSIX TZ string such as <AEDT>-11 or <+0545>-5:45; 0 when unknown. */
function tzOffset(tz: string): number {
  const m = tz.match(/^(?:<[^>]*>|[A-Za-z]{3,})([+-]?)(\d{1,2})(?::(\d{2}))?/);
  if (!m) return 0;
  return (m[1] === "-" ? 1 : -1) * (Number(m[2]) * 60 + Number(m[3] ?? 0));
}
const OFFSET = tzOffset(process.env.TZ ?? "");
// On the host Node knows the Mac's zone itself; a guest has only the POSIX string.
const clockTime = (ms: number) =>
  process.env.GROUNDSTOP_PLACE === "host" ? new Date(ms).toTimeString().slice(0, 5) : new Date(ms + OFFSET * 60000).toISOString().slice(11, 16);
function untilMs(): number | null {
  const raw = process.env.GROUNDSTOP_UNTIL;
  const ms = raw ? Date.parse(raw) : NaN;
  return Number.isFinite(ms) ? ms : null;
}
function duration(ms: number): string {
  const min = Math.max(0, Math.round(ms / 60000));
  return min >= 60 ? `${Math.floor(min / 60)} h ${String(min % 60).padStart(2, "0")} min` : `${min} min`;
}

// ---------- background jobs ----------

const JOBS_DIR = process.env.GROUNDSTOP_JOBS_DIR || "/tmp/groundstop-jobs";
const MAX_JOBS = 8;
type Job = { id: number; command: string; pid: number; log: string; started: number; exit: number | null; signal: string | null; ended: number | null; done: Promise<void> };

function tail(file: string, lines = 40, bytes = 4000): string {
  try {
    const size = fs.statSync(file).size;
    const fd = fs.openSync(file, "r");
    const len = Math.min(size, bytes * 2);
    const buf = Buffer.alloc(len);
    fs.readSync(fd, buf, 0, len, size - len);
    fs.closeSync(fd);
    let text = buf.toString("utf8").split("\n").slice(-lines).join("\n");
    if (text.length > bytes) text = "…" + text.slice(-bytes);
    return text.trimEnd() || "(no output yet)";
  } catch {
    return "(no output yet)";
  }
}
function jobStatus(job: Job): string {
  const ms = (job.ended ?? Date.now()) - job.started;
  const ran = ms < 90000 ? `${Math.round(ms / 1000)} s` : duration(ms);
  if (job.exit === null && job.signal === null) return `job ${job.id} is running (for ${ran})`;
  return `job ${job.id} ended ${job.signal ? `by ${job.signal}` : `with exit code ${job.exit}`} after ${ran}`;
}

export default function (pi: any) {
  const cfg = readConfig();
  const pendingFixes = new Map<string, string[]>(); // tool call id -> fixes, until its result
  const noted = new Set<string>(); // fixes the model has already been told about
  const startedArgs = new Map<string, any>();
  let window: string[] = [];
  let loopTrip: { tool: string; args: string; count: number } | null = null;
  let loopLevel = 0;
  let formatStreak = 0;
  let formatTool = "";
  let formatNudged = false;
  let lengthStreak = 0;
  let stopped = false; // the kit ended this run; quiet until the user's next prompt
  const root = process.cwd(); // the workspace: pi runs there
  const startedAt = new Map<string, number>(); // tool call id -> when it began, for the syntax check
  const rescued = new Map<string, string[]>(); // tool call id -> edits the kit re-indented
  const deadline = cfg.clock ? untilMs() : null;
  let lastClock = 0;
  let deadlineTold = false;

  log("start", { config: cfg });

  const tools = (): Map<string, any> => {
    const active = new Set<string>(pi.getActiveTools());
    return new Map(pi.getAllTools().filter((t: any) => active.has(t.name)).map((t: any) => [t.name, t.parameters]));
  };
  const say = (content: string) => ({ type: "custom_message", customType: TYPE, content: `[Groundstop] ${content}`, display: true });
  const stop = (ctx: any, why: string, entries: any[]) => {
    stopped = true;
    log("stop", { why });
    ctx.abort(); // pi still commits this boundary's entries, then ends the run instead of asking again
    return { entries: [...entries, say(`Stopped the run: ${why} The user will decide what happens next.`)], continue: false };
  };

  pi.on("before_agent_start", async (event: any) => {
    if (event.messageType !== "user") return;
    // a new request from the user starts every guard afresh
    window = [];
    loopTrip = null;
    loopLevel = 0;
    formatStreak = 0;
    formatNudged = false;
    lengthStreak = 0;
    stopped = false;
  });

  pi.on("message_end", async (event: any) => {
    const message = event.message;
    if (!cfg.repair || message?.role !== "assistant" || !Array.isArray(message.content)) return;
    const known = tools();
    let changed = false;
    const content = message.content.map((block: any) => {
      if (block?.type !== "toolCall") return block;
      const { block: fixed, fixes } = repairCall(block, known);
      if (!fixes.length) return block;
      changed = true;
      pendingFixes.set(fixed.id, fixes);
      log("repair", { tool: fixed.name, was: block.name, fixes });
      return fixed;
    });
    return changed ? { message: { ...message, content } } : undefined;
  });

  pi.on("tool_execution_start", async (event: any) => {
    startedArgs.set(event.toolCallId, event.args);
    startedAt.set(event.toolCallId, Date.now());
  });

  pi.on("tool_call", async (event: any, ctx: any) => {
    const input = event.input;
    if (cfg.sleepGuard && event.toolName === "bash" && input) {
      const secs = longestSleep(String(input.command ?? ""));
      if (secs > MAX_SLEEP) {
        log("sleep", { seconds: secs });
        const now = Date.now();
        const left = deadline && deadline > now ? ` It is ${clockTime(now)}; ${duration(deadline - now)} left until ${clockTime(deadline)}.` : "";
        return {
          block: true,
          reason: `Blocked by the Groundstop kit: sleeping ${Math.round(secs)} s passes time and does no work.${left} To wait for a command, start it with job_start and wait with job_wait; otherwise carry on with the next improvement.`,
        };
      }
    }
    if (cfg.editRescue && event.toolName === "edit" && input) {
      const list: any[] = Array.isArray(input.edits) ? input.edits : typeof input.oldText === "string" ? [input] : [];
      let content: string;
      try {
        content = lf(fs.readFileSync(path.resolve(ctx?.cwd ?? root, String(input.path ?? "")), "utf8")).replace(/^\uFEFF/, "");
      } catch {
        return; // pi reports a missing file itself
      }
      const loose = piNormal(content);
      const fixes: string[] = [];
      list.forEach((edit, i) => {
        if (typeof edit?.oldText !== "string" || typeof edit?.newText !== "string" || !edit.oldText) return;
        const old = lf(edit.oldText);
        if (content.includes(old) || loose.includes(piNormal(old))) return; // pi finds it itself
        const fixed = rescueEdit(content, old, edit.newText);
        if (!fixed || content.split(fixed.oldText).length !== 2) return;
        edit.oldText = fixed.oldText;
        edit.newText = fixed.newText;
        fixes.push(list.length > 1 ? `edits[${i}]` : "the edit");
      });
      if (fixes.length) {
        rescued.set(event.toolCallId, fixes);
        log("edit_rescue", { path: input.path, edits: fixes });
      }
    }
  });

  pi.on("tool_result", async (event: any, ctx: any) => {
    const notes: string[] = [];
    const fixes = pendingFixes.get(event.toolCallId);
    pendingFixes.delete(event.toolCallId);
    // name and shape fixes are worth telling the model once; dropped placeholders are not
    const news = (fixes ?? []).filter((fix) => !fix.startsWith("dropped") && !noted.has(fix));
    if (news.length) {
      news.forEach((fix) => noted.add(fix));
      notes.push(`This call was corrected before it ran: ${news.join("; ")}. Use those names from now on.`);
    }
    const input = event.input ?? startedArgs.get(event.toolCallId) ?? {};
    const since = startedAt.get(event.toolCallId) ?? Date.now();
    startedAt.delete(event.toolCallId);

    const fixedEdits = rescued.get(event.toolCallId);
    rescued.delete(event.toolCallId);
    if (fixedEdits && !event.isError) {
      notes.push(`${fixedEdits.join(", ")} matched only with indentation ignored, so the kit used the file's own lines and re-indented your new text. Read the changed lines if the indentation matters.`);
    }
    if (cfg.editRescue && event.toolName === "edit" && event.isError) {
      const text = resultText(event);
      const miss = text.match(/Could not find (?:edits\[(\d+)\]|the exact text) in/);
      const list: any[] = Array.isArray(input.edits) ? input.edits : typeof input.oldText === "string" ? [input] : [];
      const edit = miss ? list[Number(miss[1] ?? 0)] : null;
      if (edit && typeof edit.oldText === "string") {
        try {
          const content = lf(fs.readFileSync(path.resolve(ctx?.cwd ?? root, String(input.path ?? "")), "utf8"));
          const region = closestLines(content, edit.oldText);
          log("edit_miss", { path: input.path, hint: !!region });
          notes.push(
            region
              ? `The closest lines in ${input.path} now are:\n${region}\nCopy oldText from these lines exactly (without the line numbers), or read the file again.`
              : `Nothing in ${input.path} looks like that oldText. Read the file again before the next edit.`,
          );
        } catch {}
      }
    }

    if (cfg.syntaxCheck && !event.isError && (event.toolName === "write" || event.toolName === "edit" || event.toolName === "bash")) {
      let files: string[];
      if (event.toolName === "bash") files = changedFiles(root, since - 50);
      else {
        const file = path.resolve(ctx?.cwd ?? root, String(input.path ?? ""));
        files = CHECKED.has(path.extname(file).toLowerCase()) ? [file] : [];
      }
      const errors = files.length ? syntaxErrors(files, root) : [];
      if (files.length) log("syntax", { tool: event.toolName, files: files.length, errors: errors.length });
      if (errors.length) notes.push(`Syntax check: ${errors.length === 1 ? "a file this call changed has an error" : `${errors.length} files this call changed have errors`}. Fix ${errors.length === 1 ? "it" : "them"} before going on:\n- ${errors.join("\n- ")}`);
    }

    if (deadline) {
      const now = Date.now();
      if (now >= deadline && !deadlineTold) {
        deadlineTold = true;
        log("deadline", {});
        notes.push(`It is ${clockTime(now)}: the deadline (${clockTime(deadline)}) has passed. Finish the step you are on, make sure everything runs and the checks pass, update the notes, and end with a short summary.`);
      } else if (now < deadline && now - lastClock >= 30 * 60000) {
        lastClock = now;
        notes.push(`It is ${clockTime(now)}; ${duration(deadline - now)} left until ${clockTime(deadline)}.`);
      }
    }

    if (!notes.length) return;
    return { content: [...(event.content ?? []), { type: "text", text: notes.map((note) => `\n[Groundstop] ${note}`).join("") }] };
  });

  pi.on("tool_execution_end", async (event: any) => {
    const args = startedArgs.get(event.toolCallId);
    startedArgs.delete(event.toolCallId);
    const text = resultText(event.result);
    if (event.isError && FORMAT_ERROR.test(text)) {
      formatStreak++;
      formatTool = event.toolName;
      log("format_error", { tool: event.toolName, streak: formatStreak, error: short(text, 300) });
      return; // a malformed call did not run, so it says nothing about loops
    }
    formatStreak = 0;
    formatNudged = false;
    if (!cfg.loopGuard) return;
    const signature = crypto.createHash("sha1").update(`${event.toolName}\n${stable(args ?? {})}\n${text}`).digest("hex");
    window = [...window, signature].slice(-WINDOW);
    const count = window.filter((s) => s === signature).length;
    if (count > cfg.loopRepeats && !loopTrip) loopTrip = { tool: event.toolName, args: short(JSON.stringify(args ?? {})), count };
  });

  pi.on("turn_end", async (event: any, ctx: any) => {
    if (stopped) return;
    const entries = [...(event.entries ?? [])];
    const message = event.message;

    if (cfg.lengthGuard && message?.role === "assistant") {
      const calls = (message.content ?? []).some((block: any) => block?.type === "toolCall");
      if (message.stopReason === "length" && !calls) {
        lengthStreak++;
        log("length", { streak: lengthStreak, output: message.usage?.output });
        if (lengthStreak > 2) return stop(ctx, "three replies in a row ran out of output room before answering.", entries);
        return {
          entries: [...entries, say("Your last reply hit the output limit before you answered; most of it was reasoning. Do not restate your analysis. Reply now with a single tool call, or a short answer.")],
          continue: true,
        };
      }
      if (message.stopReason === "stop" || message.stopReason === "toolUse") lengthStreak = 0;
    }

    if (cfg.formatGuard && formatStreak >= cfg.formatStrikes) {
      if (formatStreak >= cfg.formatStrikes + 2) return stop(ctx, `${formatStreak} tool calls in a row were malformed.`, entries);
      if (!formatNudged) {
        formatNudged = true;
        const known = tools();
        const list = [...known.entries()].map(([name, schema]) => describeTool(name, schema)).join("\n");
        log("format_nudge", { streak: formatStreak, tool: formatTool });
        return {
          entries: [...entries, say(`Your last ${formatStreak} tool calls were malformed and did not run. Call tools exactly as declared: one JSON object of arguments, only these names, "?" marks optional (leave it out rather than sending None):\n${list}`)],
        };
      }
    }

    if (cfg.loopGuard && loopTrip) {
      const trip = loopTrip;
      loopTrip = null;
      window = [];
      loopLevel++;
      log("loop", { level: loopLevel, ...trip });
      if (loopLevel >= 3) return stop(ctx, `the agent kept repeating ${trip.tool} with the same result after two warnings.`, entries);
      const text =
        loopLevel === 1
          ? `You have run ${trip.tool} ${trip.args} ${trip.count} times in your last ${WINDOW} steps and got the same result each time. Repeating it will not change the outcome. Read the result again, question the assumption behind the call, and try a different approach, or tell the user what is blocking you.`
          : `You are repeating ${trip.tool} again with the same result. Before any other tool call, write a short plan: what you have tried, why it failed, and one different next step. If you are blocked, say so and stop.`;
      return { entries: [...entries, say(text)] };
    }
  });

  if (cfg.jobs) registerJobs(pi);
}

function registerJobs(pi: any) {
  const root = process.cwd();
  const jobs = new Map<number, Job>();
  let nextId = 1;
  const running = () => [...jobs.values()].filter((job) => job.ended === null);
  const get = (id: any) => {
    const job = jobs.get(Number(id));
    if (!job) throw new Error(`There is no job ${id}. ${jobs.size ? `Jobs: ${[...jobs.keys()].join(", ")}.` : "No job has been started."}`);
    return job;
  };
  const report = (job: Job, lines = 40) => ({ content: [{ type: "text", text: `${jobStatus(job)}. Last output (${job.log}):\n${tail(job.log, lines)}` }], details: { id: job.id, exit: job.exit } });
  const waitFor = (job: Job, ms: number, signal?: AbortSignal) =>
    new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, ms);
      const done = () => {
        clearTimeout(timer);
        resolve();
      };
      job.done.then(done);
      signal?.addEventListener("abort", done, { once: true });
    });
  const kill = (job: Job, sig: NodeJS.Signals) => {
    try {
      process.kill(-job.pid, sig); // the job's whole process group
    } catch {
      try {
        process.kill(job.pid, sig);
      } catch {}
    }
  };
  process.on("exit", () => running().forEach((job) => kill(job, "SIGKILL")));

  pi.registerTool({
    name: "job_start",
    label: "Start job",
    description:
      "Run a shell command in the background: dev servers, watchers, long builds and test runs. Returns after about two seconds with the job id and its first output; the output keeps going to a log file. Then use job_wait to see the output or wait for the end, and job_stop to end it.",
    promptSnippet: "Run a long or never-ending shell command in the background",
    promptGuidelines: [
      "Use job_start rather than bash for dev servers and for commands that may run longer than about two minutes, then job_wait to wait for them and job_stop when done.",
    ],
    parameters: {
      type: "object",
      properties: { command: { type: "string", description: "Shell command, run by bash in the workspace" } },
      required: ["command"],
    },
    async execute(_callId: string, params: any) {
      const command = String(params?.command ?? "").trim();
      if (!command) throw new Error("command is empty");
      if (running().length >= MAX_JOBS) throw new Error(`${MAX_JOBS} jobs are already running (${running().map((job) => job.id).join(", ")}); stop one with job_stop first.`);
      fs.mkdirSync(JOBS_DIR, { recursive: true });
      const id = nextId++;
      const logFile = path.join(JOBS_DIR, `${id}.log`);
      fs.writeFileSync(logFile, "");
      const fd = fs.openSync(logFile, "a");
      const shell = fs.existsSync("/bin/bash") ? "/bin/bash" : "/bin/sh";
      const child = spawn(shell, ["-c", command], { cwd: root, detached: true, stdio: ["ignore", fd, fd], env: process.env });
      fs.closeSync(fd);
      // The job's process group, for whoever ends the agent by force (the host driver reads it).
      const pidFile = path.join(JOBS_DIR, `${id}.pid`);
      if (child.pid) fs.writeFileSync(pidFile, String(child.pid));
      const job: Job = { id, command, pid: child.pid ?? -1, log: logFile, started: Date.now(), exit: null, signal: null, ended: null, done: Promise.resolve() };
      job.done = new Promise<void>((resolve) => {
        child.on("exit", (code, sig) => {
          fs.rmSync(pidFile, { force: true });
          job.exit = code;
          job.signal = sig;
          job.ended = Date.now();
          resolve();
        });
        child.on("error", (err) => {
          fs.appendFileSync(logFile, `\n${err.message}\n`);
          job.exit = 127;
          job.ended = Date.now();
          resolve();
        });
      });
      child.unref();
      jobs.set(id, job);
      log("job_start", { id, command: short(command, 200) });
      await waitFor(job, 2000);
      return report(job, 20);
    },
  });

  pi.registerTool({
    name: "job_wait",
    label: "Wait for job",
    description:
      "Wait for a background job to finish, up to timeout_seconds (default 30, at most 600), then show its status and the end of its output. timeout_seconds 0 only looks. Without an id, lists every job.",
    promptSnippet: "Wait for a background job and show its output",
    parameters: {
      type: "object",
      properties: {
        id: { type: "number", description: "Job id from job_start" },
        timeout_seconds: { type: "number", description: "How long to wait at most; 0 only looks" },
      },
    },
    async execute(_callId: string, params: any, signal?: AbortSignal) {
      if (params?.id === undefined || params?.id === null) {
        if (!jobs.size) return { content: [{ type: "text", text: "No job has been started." }], details: {} };
        return { content: [{ type: "text", text: [...jobs.values()].map((job) => `${jobStatus(job)}: ${short(job.command, 120)}`).join("\n") }], details: {} };
      }
      const job = get(params.id);
      const secs = Math.max(0, Math.min(600, Number(params?.timeout_seconds ?? 30) || 0));
      if (job.ended === null && secs > 0) await waitFor(job, secs * 1000, signal);
      return report(job);
    },
  });

  pi.registerTool({
    name: "job_stop",
    label: "Stop job",
    description: "Stop a background job and everything it started, then show the end of its output.",
    promptSnippet: "Stop a background job",
    parameters: { type: "object", properties: { id: { type: "number", description: "Job id from job_start" } }, required: ["id"] },
    async execute(_callId: string, params: any) {
      const job = get(params?.id);
      if (job.ended === null) {
        kill(job, "SIGTERM");
        await waitFor(job, 3000);
        if (job.ended === null) {
          kill(job, "SIGKILL");
          await waitFor(job, 2000);
        }
      }
      log("job_stop", { id: job.id, exit: job.exit, signal: job.signal });
      return report(job, 20);
    },
  });
}
