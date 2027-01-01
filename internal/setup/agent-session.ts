// Pi discovers this extension in its agent/extensions directory.
import { execFileSync } from "node:child_process";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
  function hook(ctx: ExtensionContext, event: string, extra = {}) {
    try {
      const input = JSON.stringify({
        hook_event_name: event, session_id: ctx.sessionManager.getSessionId(),
        cwd: ctx.cwd, transcript_path: ctx.sessionManager.getSessionFile(), ...extra,
      });
      const output = execFileSync("ase", ["hook", "pi"], {
        cwd: ctx.cwd, input, encoding: "utf8", timeout: 20000, stdio: "pipe",
      });
      return output && JSON.parse(output).hookSpecificOutput?.additionalContext;
    } catch (error) {
      if (ctx.hasUI) ctx.ui.notify(String(error), "warning");
    }
  }

  let opening = "";
  pi.on("session_start", async (_, ctx) => {
    opening = hook(ctx, "SessionStart") || "";
  });
  pi.on("before_agent_start", async (event, ctx) => {
    const prompt = "prompt" in event ? event.prompt : "";
    const content = [opening, hook(ctx, "UserPromptSubmit", { prompt })].filter(Boolean).join("\n");
    opening = "";
    if (content) return { message: { customType: "ase", content, display: true } };
  });
  pi.on("tool_result", async (event, ctx) => {
    const content = hook(ctx, "PostToolUse", {
      tool_name: event.toolName,
      tool_input: { path: event.input.path },
    });
    if (content) pi.sendMessage({ customType: "ase", content, display: true });
  });
  pi.on("agent_settled", async (_, ctx) => { hook(ctx, "Interrupt"); });
  pi.on("session_shutdown", async (_, ctx) => { hook(ctx, "SessionEnd"); });
}
