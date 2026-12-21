import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { chmod, writeFile } from "node:fs/promises";

export function run(executable, args, options = {}) {
  const result = spawnSync(executable, args, { encoding: "utf8", ...options });
  assert.ifError(result.error);
  assert.equal(result.signal, null, "fixture child must close naturally");
  return result;
}

export async function script(path, content) {
  await writeFile(path, content);
  await chmod(path, 0o755);
}
