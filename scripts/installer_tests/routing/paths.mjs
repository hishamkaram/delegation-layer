import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { readJSON } from "../fixture/json.mjs";

export async function testPaths({ root, project, run, install, success }) {
  const custom = { CLAUDE_CONFIG_DIR: join(root, "custom claude"), CODEX_HOME: join(root, "custom codex") };
  success(run(install, custom));
  await readFile(join(custom.CLAUDE_CONFIG_DIR, "skills/agent-integration/SKILL.md"));
  assert.equal((await readJSON(join(custom.CODEX_HOME, "hooks.json"))).hooks.SessionStart.length, 1);
  success(run(["routing", "disable"], custom));
  success(run(["install", "--scope", "project", "--harness", "claude,codex", "--routing", "default"]));
  await readFile(join(project, ".claude/settings.local.json"));
  await readFile(join(project, ".codex/hooks.json"));
  success(run(["routing", "disable", "--scope", "project"]));
  for (const host of ["universal", "cursor", "gemini", "opencode", "pi", "hermes"]) {
    assert.match(success(run(["install", "--scope", "project", "--harness", host, "--routing", "default"])).stdout, /unsupported-host/);
  }
  assert.notEqual(run(["install", "--routing", "typo"]).status, 0);
  assert.notEqual(run(["routing", "invalid"]).status, 0);
}
