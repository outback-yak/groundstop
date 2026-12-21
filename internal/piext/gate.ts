// Supervisor gate. Mounted read-only inside the sandbox so the agent cannot rewrite it.
// Any bash command that deletes files or talks to the network waits for an approval
// that only the supervisor (outside the VM) can give, over pi's RPC extension-UI channel.
//
// On the host (GROUNDSTOP_PLACE=host, SPEC 14.1) there is no VM behind it, so it also asks before
// commands that change the Mac or the user's git history, and before a write or an edit outside
// the agent's folder. It is still a courtesy: a command can do any of these without a name it knows.
import path from "node:path";

const NEEDS_APPROVAL = /\b(rm|curl|wget|nc|ssh|scp|git\s+push|pip\s+install|npm\s+install|apk\s+add)\b/;
const HOST = process.env.GROUNDSTOP_PLACE === "host";
const HOST_NEEDS_APPROVAL = new RegExp(
  [
    String.raw`\bsudo\b`,
    String.raw`\bbrew\s+(install|reinstall|upgrade|uninstall|remove|rm|link|unlink|tap|services)\b`,
    String.raw`\b(npm|pnpm|yarn|bun)\s+(i|install|add|remove|uninstall)\b.*\s(-g|--global)\b`,
    String.raw`\b(pip3?|gem|cargo|go)\s+install\b`,
    String.raw`\bgit\s+(init|commit|reset|rebase|stash|clean|restore|switch|merge|cherry-pick|revert|tag|branch\s+-[dDmM]|checkout|config)\b`,
    String.raw`\b(osascript|defaults\s+write|defaults\s+delete|launchctl|systemsetup|pmset|security|screencapture|pbcopy|pbpaste|tccutil|csrutil|diskutil|shutdown|reboot)\b`,
    // words that are also common in code: only where a command starts
    String.raw`(^|[;&|(\x60]|\$\()\s*(open|kill|pkill|killall)\s`,
  ].join("|"),
);

/** Whether a path the agent names is outside its folder, the folder pi started in. */
function outside(p: string, cwd: string): boolean {
  if (!p) return false;
  const home = process.env.HOME ?? "";
  const expanded = p === "~" ? home : p.startsWith("~/") ? path.join(home, p.slice(2)) : p;
  const rel = path.relative(cwd, path.resolve(cwd, expanded));
  return rel === ".." || rel.startsWith(".." + path.sep) || path.isAbsolute(rel);
}

export default function (pi: any) {
  const root = process.cwd();
  pi.on("tool_call", async (event: any, ctx: any) => {
    if (HOST && (event.toolName === "write" || event.toolName === "edit")) {
      const target = String(event.input?.path ?? "");
      if (!outside(target, root)) return;
      const ok = await ctx.ui.confirm(`Approve ${event.toolName} outside the folder?`, target);
      if (!ok) return { block: true, reason: "Denied by the user: that file is outside your folder" };
      return;
    }
    if (event.toolName !== "bash") return;
    const command = String(event.input?.command ?? "");
    if (!NEEDS_APPROVAL.test(command) && !(HOST && HOST_NEEDS_APPROVAL.test(command))) return;
    const ok = await ctx.ui.confirm("Approve command?", command);
    if (!ok) return { block: true, reason: HOST ? "Denied by the user" : "Denied by the sandbox supervisor" };
  });
}
