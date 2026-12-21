import assert from "node:assert/strict";
import { mkdtemp, realpath, stat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fixtureChildren } from "../fixture/children.mjs";
import { installerPath } from "../fixture/paths.mjs";
import { testReleaseInstaller } from "../cli/launch.mjs";
import { testEntryWithoutResolvableHome } from "./home.mjs";
import { testDestinationCollision } from "./collision.mjs";
import { testFlags, testTargets } from "./arguments.mjs";
import { testHarnessTargets } from "./selection.mjs";
import { testInstallation, testInvalidHarness } from "./install.mjs";
import { testLegacy } from "./legacy.mjs";
import { testUpgradeBundle } from "./upgrade.mjs";

const { runChild, cleanup } = fixtureChildren();

if (process.platform !== "win32") {
  const sourcePath = await realpath(installerPath);
  for (const entrypoint of [sourcePath, join(dirname(sourcePath), "installer/cli/run.mjs")]) {
    assert.equal((await stat(entrypoint)).mode & 0o111, 0o111, `Installer is not executable: ${entrypoint}`);
  }
}

function runInstaller(args, { cwd, home, path, input = "" }) {
  const result = runChild(process.execPath, [installerPath, ...args], {
    cwd,
    encoding: "utf8",
    env: {
      ...process.env,
      DELEGATION_LAYER_HOME: home,
      CLAUDE_CONFIG_DIR: "",
      CODEX_HOME: "",
      PATH: path,
    },
    input,
  });
  return result;
}

const root = await realpath(await mkdtemp(join(tmpdir(), "delegation-layer-installer-")));
try {
  await testEntryWithoutResolvableHome(root, runChild);
  await testDestinationCollision(root, runChild);
  testTargets(root);
  testHarnessTargets(root);
  testFlags(root);
  await testReleaseInstaller(root);
  const installation = await testInstallation(root, runInstaller);
  await testLegacy(root, runInstaller, installation);
  testInvalidHarness(runInstaller, installation);
  await testUpgradeBundle(root, runInstaller, installation);
  console.log("Agent integration installer behavior checks passed.");
} finally {
  await cleanup(root, "installer");
}
