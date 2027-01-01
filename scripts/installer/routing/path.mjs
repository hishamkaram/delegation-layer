import { join } from "node:path";
import { resolveFrom } from "../paths.mjs";

// This table is the only list of harnesses that accept routing hooks.
const configurationPaths = Object.freeze({
  claude: ({ scope, cwd, home, claudeConfigDir }) => scope === "global"
    ? join(resolveFrom(cwd, claudeConfigDir || join(home, ".claude")), "settings.json")
    : join(cwd, ".claude", "settings.local.json"),
  codex: ({ scope, cwd, home, codexHome }) => join(
    scope === "global" ? resolveFrom(cwd, codexHome || join(home, ".codex")) : join(cwd, ".codex"),
    "hooks.json",
  ),
});

export const routingHarnesses = Object.freeze(Object.keys(configurationPaths));

export function supportsRouting(name, platform) {
  return platform !== "win32" && routingHarnesses.includes(name);
}

export function routingPath(name, selection) {
  return routingHarnesses.includes(name) ? configurationPaths[name](selection) : null;
}
