import assert from "node:assert/strict";
import { chmod, mkdir, readFile, stat, writeFile } from "node:fs/promises";
import { join } from "node:path";

export async function testRollback(root, run, install) {
  const otherHome = join(root, "rollback");
  const rollbackClaudeDirectory = join(otherHome, ".claude");
  await mkdir(join(otherHome, ".codex"), { recursive: true });
  await mkdir(rollbackClaudeDirectory, { recursive: true });
  const rollbackClaudePath = join(rollbackClaudeDirectory, "settings.json");
  const rollbackClaudeOriginal = JSON.stringify({
    unrelated: { preserve: true },
    hooks: { Stop: [{ hooks: [{ type: "command", command: "echo existing" }] }] },
  });
  await writeFile(rollbackClaudePath, rollbackClaudeOriginal);
  await chmod(rollbackClaudePath, 0o640);
  await writeFile(join(otherHome, ".codex/hooks.json.delegation-layer.lock"), "occupied");
  const rollback = run(install, { DELEGATION_LAYER_HOME: otherHome });
  assert.notEqual(rollback.status, 0);
  assert.match(rollback.stderr, /rolled back/);
  assert.equal(
    await readFile(rollbackClaudePath, "utf8"),
    rollbackClaudeOriginal,
    "rollback must restore the existing user config exactly",
  );
  assert.equal((await stat(rollbackClaudePath)).mode & 0o777, 0o640);
  const absentRollbackHome = join(root, "rollback-absent");
  const absentRollbackClaudePath = join(absentRollbackHome, ".claude", "settings.json");
  await mkdir(join(absentRollbackHome, ".codex"), { recursive: true });
  await writeFile(join(absentRollbackHome, ".codex/hooks.json.delegation-layer.lock"), "occupied");
  const absentRollback = run(install, { DELEGATION_LAYER_HOME: absentRollbackHome });
  assert.notEqual(absentRollback.status, 0);
  assert.match(absentRollback.stderr, /rolled back/);
  await assert.rejects(readFile(absentRollbackClaudePath), { code: "ENOENT" });
}
