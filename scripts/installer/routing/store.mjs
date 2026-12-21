import { open, mkdir, readFile, rename, unlink } from "node:fs/promises";
import { assertNoSymlinkComponents, existingPath } from "../filesystem.mjs";
import { errorMessage } from "./failure.mjs";
import { replaceRoutingConfig } from "./replacement.mjs";

const routingFileOperations = Object.freeze({ open, mkdir, readFile, rename, unlink, existingPath, assertNoSymlinkComponents });

export async function applyRouting(plans, fileOperations = {}) {
  const operations = { ...routingFileOperations, ...fileOperations };
  // This transaction owns committed mutations, including commits followed by a cleanup failure.
  const applied = [];
  try {
    for (const plan of plans) {
      if (!plan.path || plan.before === plan.after) continue;
      await replaceRoutingConfig(plan, plan.before, plan.after, operations, () => applied.push(plan));
    }
  } catch (error) {
    const failures = [];
    for (const plan of applied.reverse()) {
      try {
        await replaceRoutingConfig(plan, plan.after, plan.before, operations);
      } catch (rollbackError) {
        failures.push(rollbackError);
      }
    }
    const reason = errorMessage(error);
    if (failures.length) {
      throw new AggregateError([error, ...failures], `${reason}; rollback needs attention: ${failures.map(errorMessage).join("; ")}`, { cause: error });
    }
    throw new Error(`${reason}; earlier routing changes rolled back`, { cause: error });
  }
}
