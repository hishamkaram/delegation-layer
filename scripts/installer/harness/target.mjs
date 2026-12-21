import { join } from "node:path";
import { resolveFrom } from "../paths.mjs";
import { getHarness } from "./catalog.mjs";

export function targetFor(harness, scope, cwd, home, environment = {}) {
  if (!harness) throw new Error("cannot resolve an install target for an unknown harness");
  if (scope === "global" && harness.name === "claude" && environment.CLAUDE_CONFIG_DIR) {
    return join(resolveFrom(cwd, environment.CLAUDE_CONFIG_DIR), "skills", "agent-integration");
  }
  const root = scope === "global" ? home : cwd;
  const relativePath = scope === "global" ? harness.globalPath : harness.projectPath;
  return join(root, ...relativePath, "agent-integration");
}

export function installationTargets(selected, environment, resolveHarness = getHarness) {
  const targets = selected.harnessNames.map((name) => {
    const harness = resolveHarness(name);
    return targetFor(harness, selected.scope, selected.cwd, selected.home, environment);
  });
  return [...new Set(targets)];
}
