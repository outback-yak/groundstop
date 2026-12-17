// Supervisor gate. Mounted read-only inside the sandbox so the agent cannot rewrite it.
// Any bash command that deletes files or talks to the network waits for an approval
// that only the supervisor (outside the VM) can give, over pi's RPC extension-UI channel.
const NEEDS_APPROVAL = /\b(rm|curl|wget|nc|ssh|scp|git\s+push|pip\s+install|npm\s+install|apk\s+add)\b/;

export default function (pi: any) {
  pi.on("tool_call", async (event: any, ctx: any) => {
    if (event.toolName !== "bash") return;
    const command = String(event.input?.command ?? "");
    if (!NEEDS_APPROVAL.test(command)) return;
    const ok = await ctx.ui.confirm("Approve command?", command);
    if (!ok) return { block: true, reason: "Denied by the sandbox supervisor" };
  });
}
