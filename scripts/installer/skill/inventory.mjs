import { dirname, join } from "node:path";

// The installer owns this finite distribution inventory; routing still belongs
// to agent-integration, and --target continues to install that skill alone.
export const bundledSkills = Object.freeze(["agent-integration", "delegate-upgrade"]);

export function skillBundle(packageRoot, integrationTargets) {
  return [...new Set(integrationTargets)].flatMap((integrationTarget) => bundledSkills.map((name) => ({
    sourceDirectory: join(packageRoot, "skills", name),
    target: name === "agent-integration" ? integrationTarget : join(dirname(integrationTarget), name),
  })));
}
