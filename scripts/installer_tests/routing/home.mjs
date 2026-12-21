import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { runInstaller as runInteractiveInstaller } from "../../installer/application.mjs";
import { FakeInput, FakeOutput } from "../fixture/terminal.mjs";
import { repositoryRoot } from "../fixture/paths.mjs";

export async function testLazyHomeResolution(cwd, root) {
  const homeCalls = [];
  const resolveHome = () => {
    homeCalls.push("called");
    throw new Error("home lookup failed");
  };
  const invoke = (argumentsList, { output = new FakeOutput(), errorOutput = new FakeOutput(), installCliMain } = {}) =>
    runInteractiveInstaller({
      argumentsList,
      packageRoot: repositoryRoot,
      cwd,
      resolveHome,
      environment: { PATH: "" },
      platform: "linux",
      input: new FakeInput(),
      output,
      errorOutput,
      installCliMain: installCliMain ?? (async () => {}),
    });

  const installErrors = new FakeOutput();
  assert.equal(await invoke(
    ["install", "--scope", "global", "--harness", "claude", "--yes", "--routing", "skill-only"],
    { errorOutput: installErrors },
  ), 1);
  assert.deepEqual(installErrors.writes, ["Error: home lookup failed\n"]);
  assert.equal(homeCalls.length, 1);

  const routingErrors = new FakeOutput();
  assert.equal(await invoke(["routing", "status", "--harness", "claude"], { errorOutput: routingErrors }), 1);
  assert.deepEqual(routingErrors.writes, ["Error: home lookup failed\n"]);
  assert.equal(homeCalls.length, 2);

  const usageErrors = new FakeOutput();
  assert.equal(await invoke(["install", "--routing", "invalid"], { errorOutput: usageErrors }), 2);
  assert.equal(homeCalls.length, 2, "invalid arguments must not resolve home");

  const helpOutput = new FakeOutput();
  assert.equal(await invoke(["install", "--help"], { output: helpOutput }), 0);
  assert.match(helpOutput.writes.join(""), /Usage:/);
  assert.equal(homeCalls.length, 2, "help must not resolve home");

  const target = join(root, "lazy-home-target");
  assert.equal(await invoke(["--target", target]), 0);
  await readFile(join(target, "SKILL.md"));
  assert.equal(homeCalls.length, 2, "legacy target installation must not resolve home");

  let installCliCalls = 0;
  assert.equal(await invoke(["install-cli", "--help"], {
    installCliMain: async () => { installCliCalls += 1; },
  }), 0);
  assert.equal(installCliCalls, 1);
  assert.equal(homeCalls.length, 2, "install-cli must not resolve home");
}
