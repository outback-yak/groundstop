"use strict";
// Markdown, math and line diffs, all built node by node.
//
// A small, safe subset of Markdown: paragraphs, fenced code, inline code, bold, italics, headings,
// rules, lists, block quotes and tables. Links and addresses stay plain text, never anchors.
// Math goes through KaTeX's render() into an element made here, with trust off; when KaTeX is
// not there, or the TeX is too long, the source shows as code.

const MAX_MARKDOWN = 200000; // longer messages are shown as plain text
const MAX_SHOWN = 300000; // and past this, the rest waits behind a button
const MAX_TEX = 4000;
const FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const HEADING = /^ {0,3}(#{1,6})[ \t]+(.*)$/;
const LIST = /^([ \t]*)([-*+]|\d{1,9}[.)])[ \t]+(.*)$/;
const RULE = /^ {0,3}([-*_])[ \t]*(?:\1[ \t]*){2,}$/;
const QUOTE = /^ {0,3}> ?(.*)$/;
const TABLE_ROW = /^\s*\|.*\|\s*$/;
const TABLE_SEP = /^\s*\|?[\s:|-]*-[\s:|-]*\|?\s*$/;
// A lone $…$ counts as math only when it looks like TeX, so "$5 and $10" stays money.
const DOLLAR = /\$(?=\S)([^$\n]*?\S)\$(?![\w$])/y;

/** TeX into a new element. Never throws; never turns text into markup any other way. */
function texNode(source, display) {
  const holder = h(display ? "div" : "span", { class: display ? "math-d" : "math-i" });
  const tex = source.trim();
  const katex = window.katex;
  if (tex && tex.length <= MAX_TEX && katex && typeof katex.render === "function") {
    try {
      katex.render(tex, holder, { displayMode: display, throwOnError: false, trust: false, strict: "ignore", maxSize: 20, maxExpand: 200, output: "html" });
      return holder;
    } catch (error) {
      holder.replaceChildren();
    }
  }
  holder.append(h("code", { class: "tex", text: display ? "$$" + source + "$$" : "$" + source + "$" }));
  return holder;
}

/** Text with line breaks as <br>. */
function literalInto(parent, text) {
  const parts = text.split("\n");
  parts.forEach((part, index) => {
    if (index) parent.append(h("br"));
    if (part) parent.append(document.createTextNode(part));
  });
}
const wordChar = (ch) => ch !== undefined && /[\w]/.test(ch);

/** Inline Markdown into parent: code spans, math, bold, italics. Anything else is text. */
function inline(parent, text, depth) {
  const level = depth || 0;
  let i = 0, from = 0;
  const noClose = {};
  const literal = (end) => { if (end > from) literalInto(parent, text.slice(from, end)); };
  while (i < text.length) {
    const ch = text[i];
    if (ch === "`") {
      let n = 1;
      while (text[i + n] === "`") n++;
      const ticks = text.slice(i, i + n);
      const close = noClose["`" + n] ? -1 : text.indexOf(ticks, i + n);
      if (close < 0) { noClose["`" + n] = true; i += n; continue; }
      if (close === i + n) { i += n; continue; }
      literal(i);
      let body = text.slice(i + n, close).replace(/\n/g, " ");
      if (body.length > 2 && body[0] === " " && body[body.length - 1] === " ") body = body.slice(1, -1);
      parent.append(h("code", { text: body }));
      i = from = close + n;
      continue;
    }
    if (ch === "\\" && (text[i + 1] === "(" || text[i + 1] === "[")) {
      const display = text[i + 1] === "[";
      const end = display ? "\\]" : "\\)";
      const close = noClose[end] ? -1 : text.indexOf(end, i + 2);
      if (close < 0) { noClose[end] = true; i += 2; continue; }
      literal(i);
      parent.append(texNode(text.slice(i + 2, close), display));
      i = from = close + 2;
      continue;
    }
    if (ch === "\\" && text[i + 1] === "$") { i += 2; continue; }
    if (ch === "$" && text[i + 1] === "$") {
      const close = noClose.$$ ? -1 : text.indexOf("$$", i + 2);
      if (close < 0 || close === i + 2) { if (close < 0) noClose.$$ = true; i += 2; continue; }
      literal(i);
      parent.append(texNode(text.slice(i + 2, close), true));
      i = from = close + 2;
      continue;
    }
    if (ch === "$") {
      const before = text[i - 1];
      if (i === 0 || !(before === "\\" || before === "$" || wordChar(before))) {
        DOLLAR.lastIndex = i;
        const m = DOLLAR.exec(text);
        if (m && (/[\\^_{}]/.test(m[1]) || /^[A-Za-z]$/.test(m[1]))) {
          literal(i);
          parent.append(texNode(m[1], false));
          i = from = i + m[0].length;
          continue;
        }
      }
      i++;
      continue;
    }
    if ((ch === "*" || ch === "_") && text[i + 1] === ch && level < 6) {
      const mark = ch + ch;
      const close = noClose[mark] ? -1 : text.indexOf(mark, i + 2);
      if (close < 0) { noClose[mark] = true; i += 2; continue; }
      if (close === i + 2 || /\s/.test(text[i + 2]) || /\s/.test(text[close - 1]) || (ch === "_" && wordChar(text[i - 1]))) { i += 2; continue; }
      literal(i);
      const bold = h("b");
      inline(bold, text.slice(i + 2, close), level + 1);
      parent.append(bold);
      i = from = close + 2;
      continue;
    }
    if ((ch === "*" || ch === "_") && text[i + 1] !== ch && level < 6) {
      const before = text[i - 1];
      if ((i === 0 || /[\s(]/.test(before)) && text[i + 1] && !/\s/.test(text[i + 1])) {
        let close = text.indexOf(ch, i + 1);
        while (close > 0 && (text[close + 1] === ch || /\s/.test(text[close - 1]))) close = text.indexOf(ch, close + 2);
        if (close > i + 1 && (close + 1 >= text.length || /[\s).,!?:;]/.test(text[close + 1])) && !text.slice(i + 1, close).includes("\n\n")) {
          literal(i);
          const em = h("em");
          inline(em, text.slice(i + 1, close), level + 1);
          parent.append(em);
          i = from = close + 1;
          continue;
        }
      }
      i++;
      continue;
    }
    i++;
  }
  literal(text.length);
}
function headingText(text) {
  let line = text.trimEnd();
  let end = line.length;
  while (end > 0 && line[end - 1] === "#") end--;
  if (end < line.length && (end === 0 || line[end - 1] === " " || line[end - 1] === "\t")) line = line.slice(0, end).trimEnd();
  return line;
}
/** A code block with a copy button. */
function codeBlock(body, lang) {
  const code = h("code", { text: body });
  const pre = h("pre", null, code);
  const wrap = h("div", { class: "codeblock" }, pre, copyButton(() => body, "Code", "corner"));
  if (lang) wrap.append(h("span", { class: "lang", text: clip(lang, 24) }));
  return wrap;
}
function tableCells(line) {
  let text = line.trim();
  if (text.startsWith("|")) text = text.slice(1);
  if (text.endsWith("|")) text = text.slice(0, -1);
  return text.split("|").slice(0, 40).map((cell) => cell.trim());
}

/**
 * Markdown into a new element. `images` optionally turns ![alt](path) into an image the page
 * fetches from its own API, when the path is one of the agent's changed files (see thread).
 */
function markdown(source, opts) {
  const root = h("div", { class: "md" });
  const text = str(source).replace(/\r\n?/g, "\n");
  if (text.length > MAX_MARKDOWN) {
    plainLong(root, text);
    return root;
  }
  renderBlocks(root, text.split("\n"), 0, opts || {});
  return root;
}
/** A long text, shown as written; past MAX_SHOWN the rest is behind a button. */
function plainLong(root, text) {
  const pre = h("pre", { class: "plain", text: text.slice(0, MAX_SHOWN) });
  root.append(pre);
  if (text.length > MAX_SHOWN) {
    let shown = MAX_SHOWN;
    const more = h("button", { class: "btn sm", type: "button" });
    const label = () => setText(more, "Show more (" + fmtInt(text.length - shown) + " characters not shown)");
    label();
    more.addEventListener("click", () => {
      pre.append(document.createTextNode(text.slice(shown, shown + MAX_SHOWN)));
      shown += MAX_SHOWN;
      if (shown >= text.length) more.remove(); else label();
    });
    root.append(more);
  }
}
function renderBlocks(root, lines, depth, opts) {
  let para = [];
  const flush = () => {
    if (!para.length) return;
    const p = h("p");
    inlineWithImages(p, para.join("\n"), opts);
    root.append(p);
    para = [];
  };
  const newList = (ordered, marker, parent, indent) => {
    const el = h(ordered ? "ol" : "ul");
    if (ordered) {
      const first = parseInt(marker, 10);
      if (first > 1 && first < 1e9) el.setAttribute("start", String(first));
    }
    parent.append(el);
    return { el: el, indent: indent, ordered: ordered, li: null };
  };
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const fence = FENCE.exec(line);
    if (fence) {
      flush();
      const mark = fence[1];
      const body = [];
      i++;
      while (i < lines.length) {
        const end = lines[i].trim();
        if (end.length >= mark.length && end[0] === mark[0] && end === mark[0].repeat(end.length)) break;
        body.push(lines[i]);
        i++;
      }
      i++;
      root.append(codeBlock(body.join("\n"), fence[2].trim().split(/\s/)[0]));
      continue;
    }
    const trimmed = line.trim();
    // display math on lines of its own: $$ … $$ or \[ … \]
    if (trimmed === "$$" || trimmed === "\\[" || (trimmed.startsWith("$$") && !trimmed.slice(2).includes("$$")) || (trimmed.startsWith("\\[") && !trimmed.includes("\\]"))) {
      const end = trimmed.startsWith("$$") ? "$$" : "\\]";
      const body = [trimmed.slice(2)];
      let j = i + 1;
      let closed = false;
      while (j < lines.length && j - i < 200) {
        const at = lines[j].indexOf(end);
        if (at >= 0) { body.push(lines[j].slice(0, at)); closed = lines[j].slice(at + 2).trim() === ""; break; }
        body.push(lines[j]);
        j++;
      }
      if (closed) {
        flush();
        root.append(texNode(body.join("\n"), true));
        i = j + 1;
        continue;
      }
    }
    if (!trimmed) { flush(); i++; continue; }
    if (RULE.test(line)) { flush(); root.append(h("hr")); i++; continue; }
    const heading = HEADING.exec(line);
    if (heading) {
      flush();
      const node = h(heading[1].length === 1 ? "h3" : heading[1].length === 2 ? "h4" : "h5");
      inline(node, headingText(heading[2]));
      root.append(node);
      i++;
      continue;
    }
    if (QUOTE.test(line) && depth < 4) {
      flush();
      const quoted = [];
      while (i < lines.length && QUOTE.test(lines[i])) quoted.push(QUOTE.exec(lines[i])[1]), i++;
      const quote = h("blockquote");
      renderBlocks(quote, quoted, depth + 1, opts);
      root.append(quote);
      continue;
    }
    if (TABLE_ROW.test(line) && i + 1 < lines.length && TABLE_SEP.test(lines[i + 1]) && lines[i + 1].includes("-")) {
      flush();
      const head = tableCells(line);
      const tr = h("tr", null, head.map((cell) => { const th = h("th"); inline(th, cell); return th; }));
      const tbody = h("tbody");
      i += 2;
      let rows = 0;
      while (i < lines.length && TABLE_ROW.test(lines[i])) {
        if (rows < 2000) {
          tbody.append(h("tr", null, tableCells(lines[i]).map((cell) => { const td = h("td"); inline(td, cell); return td; })));
        }
        rows++;
        i++;
      }
      root.append(h("div", { class: "tablewrap" }, h("table", null, h("thead", null, tr), tbody)));
      continue;
    }
    if (LIST.test(line)) {
      flush();
      const stack = [];
      while (i < lines.length) {
        const current = lines[i];
        const item = RULE.test(current) ? null : LIST.exec(current);
        if (item) {
          const indent = item[1].replace(/\t/g, "    ").length;
          const ordered = item[2].length > 1;
          while (stack.length > 1 && indent < stack[stack.length - 1].indent) stack.pop();
          let top = stack[stack.length - 1];
          if (!top) {
            top = newList(ordered, item[2], root, indent);
            stack.push(top);
          } else if (indent >= top.indent + 2 && top.li && stack.length < 8) {
            top = newList(ordered, item[2], top.li, indent);
            stack.push(top);
          } else if (stack.length === 1 && top.ordered !== ordered) {
            top = newList(ordered, item[2], root, indent);
            stack[0] = top;
          }
          const li = h("li");
          inline(li, item[3]);
          top.el.append(li);
          top.li = li;
          i++;
          continue;
        }
        if (!current.trim()) {
          const next = lines[i + 1];
          if (next !== undefined && LIST.test(next) && !RULE.test(next)) { i++; continue; }
          break;
        }
        if (FENCE.test(current) || HEADING.test(current) || RULE.test(current)) break;
        const top = stack[stack.length - 1];
        if (!top || !top.li) break;
        top.li.append(" ");
        inline(top.li, current.trim());
        i++;
      }
      continue;
    }
    para.push(trimmed);
    i++;
  }
  flush();
}
/**
 * ![alt](path) becomes an image only when opts.image(path) gives an address the page made itself
 * (a changed file of this sandbox, through the API). Anything else, remote addresses included,
 * stays as the text it was.
 */
function inlineWithImages(parent, text, opts) {
  if (typeof opts.image !== "function" || !text.includes("![")) { inline(parent, text); return; }
  const IMG = /!\[([^\]\n]{0,200})\]\(([^)\s]{1,1000})\)/g;
  let from = 0;
  let m;
  let count = 0;
  while ((m = IMG.exec(text)) && count < 20) {
    const address = opts.image(m[2]);
    if (!address) continue;
    if (m.index > from) inline(parent, text.slice(from, m.index));
    const img = h("img", { alt: m[1], loading: "lazy" });
    img.src = address;
    img.addEventListener("error", () => img.replaceWith(h("code", { text: m[0] })), { once: true });
    parent.append(h("span", { class: "mdimg", "data-zoom": "1", title: m[2] }, img));
    from = m.index + m[0].length;
    count++;
  }
  if (from < text.length) inline(parent, text.slice(from));
}

// ---------- line diffs ----------
const DIFF_MAX_D = 1500;
/**
 * Lines of a and b compared: a list of [op, aLine, bLine] with op " " (same), "-" or "+". Myers'
 * algorithm on what is left after the common start and end; when the files differ too much for
 * that to be quick, the middle shows as removed, then added.
 */
function diffLines(a, b) {
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length, endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }
  const out = [];
  for (let i = 0; i < start; i++) out.push([" ", i, i]);
  const midA = a.slice(start, endA), midB = b.slice(start, endB);
  const middle = myers(midA, midB);
  if (middle) {
    for (const op of middle) out.push([op[0], op[1] == null ? null : op[1] + start, op[2] == null ? null : op[2] + start]);
  } else {
    for (let i = 0; i < midA.length; i++) out.push(["-", i + start, null]);
    for (let j = 0; j < midB.length; j++) out.push(["+", null, j + start]);
  }
  for (let i = endA, j = endB; i < a.length; i++, j++) out.push([" ", i, j]);
  return out;
}
function myers(a, b) {
  const n = a.length, m = b.length;
  if (!n && !m) return [];
  if (!n) return b.map((_, j) => ["+", null, j]);
  if (!m) return a.map((_, i) => ["-", i, null]);
  // lines as numbers, so comparing is cheap
  const ids = new Map();
  const code = (line) => { let id = ids.get(line); if (id === undefined) { id = ids.size; ids.set(line, id); } return id; };
  const A = Int32Array.from(a, code), B = Int32Array.from(b, code);
  const max = Math.min(n + m, DIFF_MAX_D);
  const offset = max + 1;
  let v = new Int32Array(2 * max + 3);
  const trace = [];
  let found = -1;
  for (let d = 0; d <= max; d++) {
    trace.push(v.slice(offset - d - 1, offset + d + 2));
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[offset + k - 1] < v[offset + k + 1]) ? v[offset + k + 1] : v[offset + k - 1] + 1;
      let y = x - k;
      while (x < n && y < m && A[x] === B[y]) { x++; y++; }
      v[offset + k] = x;
      if (x >= n && y >= m) { found = d; break; }
    }
    if (found >= 0) break;
  }
  if (found < 0) return null;
  const ops = [];
  let x = n, y = m;
  for (let d = found; d > 0; d--) {
    const prev = trace[d]; // V as it was before step d, for k in [-d-1, d+1]
    const at = (k) => prev[k + d + 1];
    const k = x - y;
    const prevK = k === -d || (k !== d && at(k - 1) < at(k + 1)) ? k + 1 : k - 1;
    const prevX = at(prevK);
    const prevY = prevX - prevK;
    while (x > prevX && y > prevY) { ops.push([" ", x - 1, y - 1]); x--; y--; }
    if (x === prevX) ops.push(["+", null, y - 1]); else ops.push(["-", x - 1, null]);
    x = prevX; y = prevY;
  }
  while (x > 0 && y > 0) { ops.push([" ", x - 1, y - 1]); x--; y--; }
  return ops.reverse();
}
/** A file's two versions as text into lines; a missing side is no lines. */
const splitLines = (text) => {
  if (typeof text !== "string" || text === "") return [];
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  if (lines[lines.length - 1] === "") lines.pop();
  return lines;
};
/**
 * A unified view of the diff with three lines of context; long unchanged stretches fold into a
 * row that opens them. At most `limit` rows are drawn at first.
 */
function renderDiff(oldText, newText, limit) {
  const a = splitLines(oldText), b = splitLines(newText);
  const ops = diffLines(a, b);
  const CONTEXT = 3;
  const table = h("div", { class: "diff", role: "table" });
  let added = 0, removed = 0;
  for (const op of ops) { if (op[0] === "+") added++; else if (op[0] === "-") removed++; }
  const row = (op) => {
    const sign = op[0];
    const line = sign === "+" ? b[op[2]] : a[op[1]];
    return h("div", { class: "dl " + (sign === "+" ? "add" : sign === "-" ? "del" : "ctx") },
      h("span", { class: "ln", text: op[1] == null ? "" : String(op[1] + 1) }),
      h("span", { class: "ln", text: op[2] == null ? "" : String(op[2] + 1) }),
      h("span", { class: "sg", text: sign === " " ? "" : sign }),
      h("span", { class: "tx", text: line.length > 4000 ? line.slice(0, 4000) + " …" : line }));
  };
  // which unchanged lines are near a change
  const keep = new Uint8Array(ops.length);
  ops.forEach((op, index) => {
    if (op[0] === " ") return;
    for (let j = Math.max(0, index - CONTEXT); j <= Math.min(ops.length - 1, index + CONTEXT); j++) keep[j] = 1;
  });
  const all = !added && !removed;
  let drawn = 0;
  const max = limit || 4000;
  let i = 0;
  while (i < ops.length) {
    if (drawn >= max) {
      const rest = ops.length - i;
      const more = h("button", { class: "dl fold", type: "button", text: "Show the remaining " + fmtInt(rest) + " lines" });
      const from = i;
      more.addEventListener("click", () => {
        const frag = document.createDocumentFragment();
        for (let j = from; j < ops.length; j++) frag.append(row(ops[j]));
        more.replaceWith(frag);
      });
      table.append(more);
      break;
    }
    if (!all && !keep[i]) {
      let j = i;
      while (j < ops.length && !keep[j]) j++;
      const hidden = ops.slice(i, j);
      const fold = h("button", { class: "dl fold", type: "button", text: "⋯ " + plural(hidden.length, "unchanged line") });
      fold.addEventListener("click", () => {
        const frag = document.createDocumentFragment();
        for (const op of hidden) frag.append(row(op));
        fold.replaceWith(frag);
      });
      table.append(fold);
      i = j;
      continue;
    }
    table.append(row(ops[i]));
    drawn++;
    i++;
  }
  return { node: table, added: added, removed: removed };
}
