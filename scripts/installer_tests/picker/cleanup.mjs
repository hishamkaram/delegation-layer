import assert from "node:assert/strict";
import { pickOptions } from "../../installer/picker/terminal.mjs";
import { FakeInput, FakeOutput } from "../fixture/terminal.mjs";

export async function testTerminalCleanup() {
  const input = new FakeInput([[
    ["", { name: "down" }],
    ["", { name: "enter" }],
  ]]);
  const output = new FakeOutput();
  const selected = await pickOptions({
    initialValues: ["global"],
    options: [{ value: "global", label: "Global" }, { value: "project", label: "Project" }],
    title: "Scope",
    input,
    output,
  });
  assert.equal(selected, "project");
  assert.deepEqual(input.rawModes, [true, false]);
  assert.equal(input.resumeCount, 1);
  assert.equal(input.pauseCount, 1);
  assert.equal(input.listenerCount("keypress"), 0);
  assert.ok(output.writes.some((write) => write.includes("\u001b[?25l")));
  assert.ok(output.writes.some((write) => write.includes("\u001b[?25h")));

  const failedInput = new FakeInput();
  const failedOutput = new FakeOutput({ throwAtWrite: 2 });
  await assert.rejects(
    pickOptions({
      options: [{ value: "one", label: "One" }],
      title: "Render failure",
      input: failedInput,
      output: failedOutput,
    }),
    /render failed/,
  );
  assert.deepEqual(failedInput.rawModes, [true, false]);
  assert.equal(failedInput.pauseCount, 1);
  assert.equal(failedInput.listenerCount("keypress"), 0);
  assert.ok(failedOutput.writes.at(-1).includes("\u001b[?25h"));
}
