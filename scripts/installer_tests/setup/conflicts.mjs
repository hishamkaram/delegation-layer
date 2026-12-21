import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";

export async function testWriteConflicts(fixture) {
  const conflict = await fixture("conflict");
  const skillPath = join(conflict.home, ".claude/skills/agent-integration/SKILL.md");
  await mkdir(dirname(skillPath), { recursive: true });
  await writeFile(skillPath, "user content");
  const conflictResult = await run(conflict, ["--install-dir", conflict.bin]);
  assert.equal(conflictResult.code, 1);
  assert.equal(conflictResult.calls.length, 0, "skill conflict must precede CLI installation");
  await installed(conflict);
  assert.equal((await run(conflict, ["--force"])).code, 0);

  const malformedRouting = await fixture("malformed-routing");
  await mkdir(join(malformedRouting.home, ".claude"));
  await writeFile(join(malformedRouting.home, ".claude/settings.json"), "{");
  const invalidRouting = await run(malformedRouting, ["--install-dir", malformedRouting.bin, "--routing", "default"]);
  assert.equal(invalidRouting.code, 1);
  assert.equal(invalidRouting.calls.length, 0);

  const race = await fixture("refresh");
  const raceSkill = join(race.home, ".claude/skills/agent-integration/SKILL.md");
  await installed(race, { before: `require('node:fs').mkdirSync(${JSON.stringify(dirname(raceSkill))}, {recursive:true}); require('node:fs').writeFileSync(${JSON.stringify(raceSkill)}, 'concurrent content');` });
  assert.equal((await run(race)).code, 1);
  assert.equal(await readFile(raceSkill, "utf8"), "concurrent content");
}
