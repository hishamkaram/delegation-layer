import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { getHarness } from "../harness/catalog.mjs";
import { targetFor } from "../harness/target.mjs";
import { assertNoSymlinkComponents, existingPath } from "../filesystem.mjs";
import { routingPath, supportsRouting } from "./path.mjs";
import { countRoutingEvents } from "./events.mjs";
import { validateHookConfig } from "./config.mjs";
import { createRoutingPlan } from "./rules.mjs";

export async function prepareRouting(selected, action, { environment, platform }) {
  const plans = [];
  for (const name of new Set(selected.harnessNames)) {
    if (!supportsRouting(name, platform)) {
      plans.push({ name, status: "unsupported-host" });
      continue;
    }
    const path = routingPath(name, {
      scope: selected.scope,
      cwd: selected.cwd,
      home: selected.home,
      claudeConfigDir: environment.CLAUDE_CONFIG_DIR,
      codexHome: environment.CODEX_HOME,
    });
    await assertNoSymlinkComponents(path);
    const stat = await existingPath(path);
    if (stat && !stat.isFile()) throw new Error(`routing configuration must be a regular file: ${path}`);
    const before = stat ? await readFile(path, "utf8") : null;
    let config;
    try {
      config = before === null ? {} : JSON.parse(before);
    } catch {
      throw new Error(`invalid JSON; routing configuration left unchanged: ${path}`);
    }
    validateHookConfig(config, path);
    const harness = getHarness(name);
    if (!harness) throw new Error(`cannot prepare routing for unknown harness: ${name}`);
    const target = targetFor(harness, selected.scope, selected.cwd, selected.home, environment);
    let assetsPresent = true;
    if (action === "status" && countRoutingEvents(config, target) > 0) {
      for (const relative of ["SKILL.md", "scripts/delegate-routing-context.sh", "references/routing-rule.json"]) {
        const asset = await existingPath(join(target, relative));
        if (!asset?.isFile() || asset.isSymbolicLink()) assetsPresent = false;
      }
    }
    plans.push(createRoutingPlan({
      name,
      path,
      target,
      before,
      config,
      mode: stat ? stat.mode & 0o777 : 0o600,
      action,
      assetsPresent,
    }));
  }
  return plans;
}
