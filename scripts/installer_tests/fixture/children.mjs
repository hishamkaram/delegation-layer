import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { rm } from "node:fs/promises";

export function fixtureChildren() {
  let unresolvedChild = false;

  function runChild(executable, args, options) {
    const result = spawnSync(executable, args, { timeout: 30_000, killSignal: "SIGKILL", ...options });
    if (result.pid > 0 && result.status === null && result.signal === null) unresolvedChild = true;
    assert.ifError(result.error);
    assert.equal(result.signal, null, "fixture child terminated by a signal");
    assert.notEqual(result.status, null, "fixture child has no observed exit");
    return result;
  }

  async function cleanup(root, label) {
    if (unresolvedChild) console.error(`Retained ${label} fixture with unresolved child: ${root}`);
    else await rm(root, { force: true, recursive: true });
  }

  return { runChild, cleanup };
}
