import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { join } from "node:path";
import { main as installCliMain } from "../../installer/cli/run.mjs";
import { repositoryRoot } from "../fixture/paths.mjs";

export async function testReleaseInstaller(root) {
  const cliCalls = [];
  const cliOutput = [];
  await installCliMain(["--version", "9.8.7", "--install-dir", join(root, "release install")], {
    packageRoot: repositoryRoot,
    environment: { PRESERVED_SETTING: "kept" },
    platform: "linux",
    errorOutput: { write: (value) => cliOutput.push(value) },
    spawnProcess: (command, argumentsList, options) => {
      cliCalls.push({ command, argumentsList, options });
      const child = new EventEmitter();
      queueMicrotask(() => child.emit("exit", 0, null));
      return child;
    },
  });
  assert.equal(cliCalls.length, 1);
  assert.equal(cliCalls[0].command, "sh");
  assert.deepEqual(cliCalls[0].argumentsList, [join(repositoryRoot, "install.sh")]);
  assert.equal(cliCalls[0].options.stdio, "inherit");
  assert.equal(cliCalls[0].options.env.PRESERVED_SETTING, "kept");
  assert.equal(cliCalls[0].options.env.DELEGATION_LAYER_VERSION, "9.8.7");
  assert.equal(cliCalls[0].options.env.DELEGATION_LAYER_INSTALL_DIR, join(root, "release install"));
  assert.deepEqual(cliOutput, []);

  const helpOutput = [];
  await installCliMain(["--help"], {
    packageRoot: repositoryRoot,
    errorOutput: { write: (value) => helpOutput.push(value) },
    spawnProcess: () => assert.fail("help must not launch the release installer"),
  });
  assert.match(helpOutput.join(""), /delegation-layer install-cli/);
  assert.equal(cliCalls.length, 1);
}
