import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { installerPath } from "../fixture/paths.mjs";
import { assertInstalled } from "./tree.mjs";

export async function testDestinationCollision(root, runChild) {
  const target = join(root, "concurrent-skill");
  const destination = join(target, "SKILL.md");
  const preload = join(root, "create-during-copy.mjs");
  // The real CLI has already observed absence. Preserve the competing file
  // through the native copy call, even if the earlier checks saw no conflict.
  await writeFile(preload, [
    'import fs from "node:fs/promises";',
    'import { syncBuiltinESMExports } from "node:module";',
    'const copy = fs.copyFile;',
    'fs.copyFile = async (source, path, ...options) => {',
    '  if (path === process.env.TEST_CONCURRENT_SKILL) {',
    '    await fs.writeFile(path, "competing skill", { flag: "wx" });',
    '    await fs.writeFile("competing-created", path, { flag: "wx" });',
    '  }',
    '  return copy(source, path, ...options);',
    '};',
    'syncBuiltinESMExports();',
    '',
  ].join("\n"));
  const result = runChild(process.execPath, ["--import", preload, installerPath, "--target", target], {
    cwd: root, encoding: "utf8", env: { ...process.env, TEST_CONCURRENT_SKILL: destination },
  });
  assert.equal(await readFile(join(root, "competing-created"), "utf8"), destination);
  assert.ok(await readFile(destination, "utf8") === "competing skill", "installer overwrote a competing skill");
  assert.equal(result.status, 1);
  assert.match(result.stderr, /use --force/);
  const authorized = runChild(process.execPath, [installerPath, "--target", target, "--force"], {
    cwd: root, encoding: "utf8",
  });
  assert.equal(authorized.status, 0, authorized.stderr);
  await assertInstalled(target);
}
