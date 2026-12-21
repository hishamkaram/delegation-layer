import { join } from "node:path";
import { resolveFrom } from "../paths.mjs";

export function routingPath(name, { scope, cwd, home, claudeConfigDir, codexHome }) {
  if (name === "claude") {
    return scope === "global"
      ? join(resolveFrom(cwd, claudeConfigDir || join(home, ".claude")), "settings.json")
      : join(cwd, ".claude", "settings.local.json");
  }
  if (name === "codex") {
    return join(scope === "global" ? resolveFrom(cwd, codexHome || join(home, ".codex")) : join(cwd, ".codex"), "hooks.json");
  }
  return null;
}
