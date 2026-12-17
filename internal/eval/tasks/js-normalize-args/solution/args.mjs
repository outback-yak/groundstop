const PLACEHOLDER = /^(?:none|null|nil|undefined|n\/a)$/i;
export function normalizeArgs(args) {
  const out = {};
  if (!args || typeof args !== "object") return out;
  for (const [key, value] of Object.entries(args)) {
    if (value === null || value === undefined) continue;
    if (typeof value !== "string") { out[key] = value; continue; }
    const t = value.trim();
    if (t === "" || PLACEHOLDER.test(t)) continue;
    if (/^true$/i.test(t)) out[key] = true;
    else if (/^false$/i.test(t)) out[key] = false;
    else if (/^-?\d+$/.test(t)) out[key] = Number.parseInt(t, 10);
    else out[key] = value;
  }
  return out;
}
