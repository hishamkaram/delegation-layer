import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { mkdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import { installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";
import { noSkill } from "./fixture.mjs";

class TerminalInput extends EventEmitter {
  constructor(keys) { super(); this.isTTY = true; this.keys = keys; }
  setRawMode() {}
  pause() {}
  resume() { queueMicrotask(() => this.emit("keypress", "", { name: this.keys.shift() })); }
}

// Without this question a person who passes one flag silently gets no hooks.
async function testHooksQuestion(fixture) {
  const question = /How should external collaboration be routed\?/;
  const hooks = (f) => readFile(join(f.home, ".claude/settings.json"), "utf8");
  for (const [name, args, answers, asked, configured] of [
    ["scope-only", ["--scope", "global"], ["return"], true, true],
    ["harness-only", ["--harness", "claude"], ["return"], true, true],
    ["both-flags", ["--scope", "global", "--harness", "cursor,claude"], ["return"], true, true],
    ["declined", ["--harness", "claude"], ["down", "return"], true, false],
    ["yes", ["--harness", "claude", "--yes"], [], false, false],
    ["routing-given", ["--harness", "claude", "--routing", "skill-only"], [], false, false],
    ["no-hook-agent", ["--harness", "cursor,universal"], [], false, false],
    ["no-terminal", ["--harness", "claude"], null, false, false],
  ]) {
    const f = await fixture(`hooks-${name}`);
    await mkdir(join(f.home, ".claude"));
    await installed(f);
    const keys = answers && new TerminalInput(answers);
    if (keys) keys.resume = () => queueMicrotask(() => { for (const key of keys.keys.splice(0)) keys.emit("keypress", "", { name: key }); });
    const result = await run(f, args, { defaults: true, ...(keys ? { input: keys } : {}) });
    assert.equal(result.code, 0, `${name}: ${result.stderr}`);
    (asked ? assert.match : assert.doesNotMatch)(result.stdout, question, name);
    assert.doesNotMatch(result.stdout, /Where should the agent skill be installed|Which harnesses should/, name);
    if (configured) assert.match(await hooks(f), /SessionStart/, name);
    else await assert.rejects(hooks(f), { code: "ENOENT" }, name);
  }

  const cancelled = await fixture("hooks-cancelled");
  await installed(cancelled);
  const result = await run(cancelled, ["--harness", "claude"], { defaults: true, input: new TerminalInput(["q"]) });
  assert.equal(result.code, 0);
  assert.match(result.stdout, /Setup cancelled/);
  await noSkill(cancelled);
}

export async function testInteraction(fixture) {
  await testHooksQuestion(fixture);
  const cancellation = await fixture("cancellation");
  const cancelled = await run(cancellation, [], { defaults: true, input: new TerminalInput(["q"]) });
  assert.equal(cancelled.code, 0, cancelled.stderr);
  assert.match(cancelled.stdout, /Setup cancelled/);
  assert.doesNotMatch(cancelled.stdout, /Setup completed/);
  assert.equal(cancelled.calls.length, 0);
  await noSkill(cancellation);

  const interactive = await fixture("interactive");
  await mkdir(join(interactive.home, ".claude"));
  await installed(interactive);
  const interactiveDefaults = await run(interactive, [], { defaults: true, input: new TerminalInput(["return", "return", "return"]) });
  assert.equal(interactiveDefaults.code, 0, interactiveDefaults.stderr);
  const hookConfig = JSON.parse(await readFile(join(interactive.home, ".claude/settings.json"), "utf8"));
  assert.ok(hookConfig.hooks.SessionStart.length > 0);
}
