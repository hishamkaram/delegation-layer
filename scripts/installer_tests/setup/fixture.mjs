import assert from "node:assert/strict";
import { mkdir, readFile } from "node:fs/promises";
import { join } from "node:path";

export function setupFixtures(root) {
  async function fixture(name) {
    const directory = join(root, name);
    const home = join(directory, "home");
    const cwd = join(directory, "workspace");
    const bin = join(directory, "bin");
    await Promise.all([home, cwd, bin].map((path) => mkdir(path, { recursive: true })));
    return { directory, home, cwd, bin };
  }
  return fixture;
}

export async function noSkill(f) {
  await assert.rejects(readFile(join(f.home, ".claude/skills/agent-integration/SKILL.md")), { code: "ENOENT" });
}
