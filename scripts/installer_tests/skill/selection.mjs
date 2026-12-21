import assert from "node:assert/strict";
import { join } from "node:path";
import { harnesses } from "../../installer/harness/catalog.mjs";
import { routingPath } from "../../installer/routing/path.mjs";
import { targetFor } from "../../installer/harness/target.mjs";

export function testHarnessTargets(root) {
  const claudeHarness = harnesses.find((harness) => harness.name === "claude");
  assert.ok(claudeHarness);
  for (const cwd of [join(root, "first project"), join(root, "second project")]) {
    assert.equal(targetFor(claudeHarness, "global", cwd, root, { CLAUDE_CONFIG_DIR: "relative claude" }),
      join(cwd, "relative claude", "skills", "agent-integration"));
    assert.equal(routingPath("claude", { scope: "global", cwd, home: root, claudeConfigDir: "relative claude" }),
      join(cwd, "relative claude", "settings.json"));
    assert.equal(routingPath("codex", { scope: "global", cwd, home: root, codexHome: "relative codex" }),
      join(cwd, "relative codex", "hooks.json"));
  }
}
