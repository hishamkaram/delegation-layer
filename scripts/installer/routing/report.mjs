import { needsHookTrust } from "./trust.mjs";

export function printInstalledRouting(plans, selected, report) {
  for (const plan of plans) printRouting(plan, "enable", report);
  if (selected.routing === "skill-only") report("Skill-only installation; existing routing settings were not changed.");
}

export function printRouting(plan, action, report) {
  if (!plan.path) {
    report(`${plan.name}: unsupported-host for automatic routing; skill-only guidance remains available.`);
    return;
  }
  report(`${plan.name}: ${plan.status} (${plan.path}).`);
  if (plan.status === "configured") {
    report("Activation not verified: start or resume a session and check the native hook output. Installation is not proof of model compliance.");
  }
  if (needsHookTrust(plan)) report("Codex: review and trust the hooks using /hooks. New or changed definitions are skipped until trusted.");
  if (action === "disable") report("Only this installer's matching hooks were removed; plugin hooks are managed by the host plugin manager.");
}
