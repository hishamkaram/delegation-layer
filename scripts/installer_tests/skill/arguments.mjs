import assert from "node:assert/strict";
import { join, resolve, sep } from "node:path";
import { parseInstallArguments } from "../../installer/arguments/install.mjs";
import { parseLegacyArguments } from "../../installer/arguments/legacy.mjs";

export function testTargets(root) {
  for (const target of [root, root + sep, join(root, "target") + sep, join(root, "target", "..", "other")]) {
    assert.deepEqual(parseLegacyArguments(["--target", target]), {
      kind: "options", options: { force: false, target: resolve(target) },
    });
  }
}

export function testFlags(root) {
  assert.deepEqual(
    parseInstallArguments(["--scope", "project", "--harness", "Claude,Codex", "-y", "--force", "--routing", "default"]),
    {
      kind: "options",
      options: {
        force: true,
        harnessNames: ["claude", "codex"],
        scope: "project",
        yes: true,
        routing: "default",
      },
    },
  );
  assert.deepEqual(parseLegacyArguments(["--target", join(root, "legacy flags"), "--force"]), {
    kind: "options",
    options: { force: true, target: join(root, "legacy flags") },
  });
}
