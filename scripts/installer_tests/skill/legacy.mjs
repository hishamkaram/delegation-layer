import assert from "node:assert/strict";
import { mkdir, readFile, symlink, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { assertInstalled } from "./tree.mjs";

export async function testLegacy(root, runInstaller, { project, home, bin }) {
  const legacyTarget = join(root, "legacy-target");
  const legacy = runInstaller(["--target", legacyTarget], { cwd: project, home, path: bin });
  assert.equal(legacy.status, 0, legacy.stderr);
  await assertInstalled(legacyTarget);

  const nestedConflictTarget = join(root, "nested-conflict-target");
  await mkdir(join(nestedConflictTarget, "references"), { recursive: true });
  const nestedConflictFile = join(nestedConflictTarget, "references", "result-handling.md");
  await writeFile(nestedConflictFile, "local customization\n");
  const nestedConflict = runInstaller(["--target", nestedConflictTarget], { cwd: project, home, path: bin });
  assert.equal(nestedConflict.status, 1);
  assert.match(nestedConflict.stderr, /use --force/);
  assert.equal(await readFile(nestedConflictFile, "utf8"), "local customization\n");

  const symlinkTarget = join(root, "symlink-target");
  const outside = join(root, "outside");
  await mkdir(symlinkTarget, { recursive: true });
  await mkdir(outside, { recursive: true });
  await symlink(outside, join(symlinkTarget, "references"), "dir");
  const symlinkInstall = runInstaller(["--target", symlinkTarget], { cwd: project, home, path: bin });
  assert.equal(symlinkInstall.status, 1);
  assert.match(symlinkInstall.stderr, /must not contain symlink components/);
}
