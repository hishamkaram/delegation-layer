import { validateSkillSource } from "./source.mjs";
import { inspectSkill } from "./inspect.mjs";
import { installSkill } from "./store.mjs";

export async function inspectSkillBundle(plans, force) {
  for (const plan of plans) {
    await validateSkillSource(plan.sourceDirectory);
    await inspectSkill({ ...plan, force });
  }
}

export async function installSkillBundle(plans, force, report) {
  await inspectSkillBundle(plans, force);
  const completed = [];
  for (const plan of plans) {
    try {
      await installSkill({ ...plan, force, report });
      completed.push(plan.target);
    } catch (cause) {
      const detail = cause instanceof Error ? cause.message : "unknown filesystem failure";
      throw new Error(`Skill installation failed at ${plan.target}: ${detail}; completed: ${completed.join(", ") || "none"}. No rollback was attempted.`, { cause });
    }
  }
}
