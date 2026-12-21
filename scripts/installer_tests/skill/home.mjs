import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { installerPath } from "../fixture/paths.mjs";
import { assertInstalled } from "./tree.mjs";

export async function testEntryWithoutResolvableHome(root, runChild) {
  const preloadPath = join(root, "throw-homedir.mjs");
  await writeFile(preloadPath, [
    'import os from "node:os";',
    'import { syncBuiltinESMExports } from "node:module";',
    'os.homedir = () => { throw new Error("forced home lookup failure"); };',
    "syncBuiltinESMExports();",
    "",
  ].join("\n"));
  const environment = { ...process.env };
  delete environment.DELEGATION_LAYER_HOME;
  const runWithoutHome = (argumentsList) => runChild(process.execPath, [
    "--import",
    preloadPath,
    installerPath,
    ...argumentsList,
  ], { cwd: root, encoding: "utf8", env: environment });

  const target = join(root, "entry-legacy-target");
  const legacy = runWithoutHome(["--target", target]);
  assert.equal(legacy.status, 0, legacy.stderr);
  await assertInstalled(target);

  const cliHelp = runWithoutHome(["install-cli", "--help"]);
  assert.equal(cliHelp.status, 0, cliHelp.stderr);
  assert.equal(cliHelp.stdout, "");
  assert.equal(cliHelp.stderr, "Usage: delegation-layer install-cli [--version VERSION] [--install-dir ABSOLUTE_DIR]\n");

  const install = runWithoutHome([
    "install", "--scope", "global", "--harness", "claude", "--yes", "--routing", "skill-only",
  ]);
  assert.equal(install.status, 1);
  assert.equal(install.stdout, "");
  assert.equal(install.stderr, "Error: forced home lookup failure\n");
}
