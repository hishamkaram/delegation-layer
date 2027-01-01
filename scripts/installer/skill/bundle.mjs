import { validateSkillSource } from "./source.mjs";
import { inspectSkill } from "./inspect.mjs";
import { installSkill } from "./store.mjs";
import { registerGlobalSkill } from "../registration/record.mjs";

export async function inspectSkillBundle(plans, force) {
  for (const plan of plans) {
    await validateSkillSource(plan.sourceDirectory);
    await inspectSkill({ ...plan, force });
  }
}

// report receives routine progress. notify receives what the person must act on.
export async function installSkillBundle(plans, selected, { report, notify }) {
  const { force } = selected;
  await inspectSkillBundle(plans, force);
  const completed = [];
  for (const plan of plans) {
    try {
      const fresh = await installSkill({ ...plan, force, report });
      completed.push(plan.target);
      if (selected.scope === "global") {
        await registerGlobalSkill(plan, { home: selected.home, fresh, force }, notify);
      }
    } catch (cause) {
      const detail = cause instanceof Error ? cause.message : "unknown filesystem failure";
      throw new Error(`Skill installation failed at ${plan.target}: ${detail}; completed: ${completed.join(", ") || "none"}. No rollback was attempted.`, { cause });
    }
  }
}
