const PLACEHOLDER = /^(?:none|null|nil|undefined|n\/a)$/i;

/** Cleans tool arguments from local models: placeholders become missing, numbers and booleans become real ones. */
export function normalizeArgs(args) {
  const out = {};
  if (!args || typeof args !== "object") return out;
  for (const [key, value] of Object.entries(args)) {
    if (value === null || value === undefined) continue;
    if (typeof value !== "string") {
      out[key] = value;
      continue;
    }
    if (PLACEHOLDER.test(value)) continue;
    if (/^true$/i.test(value)) out[key] = true;
    else if (/^false$/i.test(value)) out[key] = false;
    else if (/^\d+$/.test(value)) out[key] = Number.parseInt(value, 10);
    else out[key] = value;
  }
  return out;
}
