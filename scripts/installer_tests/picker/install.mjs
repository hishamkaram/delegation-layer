import assert from "node:assert/strict";
import { mkdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import { runInstaller as runInteractiveInstaller } from "../../installer/application.mjs";
import { FakeInput, FakeOutput } from "../fixture/terminal.mjs";
import { repositoryRoot } from "../fixture/paths.mjs";
import { readJSON } from "../fixture/json.mjs";

export async function testInteractiveOptions(root) {
  const interactiveProject = join(root, "interactive-project");
  const interactiveHome = join(root, "interactive-home");
  await mkdir(join(interactiveProject, ".claude"), { recursive: true });
  await mkdir(interactiveHome, { recursive: true });
  const interactiveInput = new FakeInput([
    [["", { name: "down" }], ["", { name: "enter" }]],
    [["", { name: "enter" }]],
    [["", { name: "enter" }]],
  ]);
  const interactiveOutput = new FakeOutput();
  const interactiveErrors = new FakeOutput();
  const interactiveExit = await runInteractiveInstaller({
    argumentsList: ["install"],
    packageRoot: repositoryRoot,
    cwd: interactiveProject,
    home: interactiveHome,
    environment: { PATH: "", DELEGATION_LAYER_HOME: interactiveHome },
    platform: "linux",
    input: interactiveInput,
    output: interactiveOutput,
    errorOutput: interactiveErrors,
    installCliMain: async () => {},
  });
  assert.equal(interactiveExit, 0, interactiveErrors.writes.join(""));
  await readFile(join(interactiveProject, ".claude/skills/agent-integration/SKILL.md"));
  const interactiveRouting = await readJSON(join(interactiveProject, ".claude/settings.local.json"));
  assert.equal(interactiveRouting.hooks.SessionStart.length, 1);
  assert.equal(interactiveRouting.hooks.SubagentStart.length, 1);
  assert.deepEqual(interactiveInput.rawModes, [true, false, true, false, true, false]);
  assert.equal(interactiveInput.pauseCount, 3);
}
