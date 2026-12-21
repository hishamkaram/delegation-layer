import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { mkdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import { installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";
import { noSkill } from "./fixture.mjs";

export async function testInteraction(fixture) {
  class TerminalInput extends EventEmitter {
    constructor(keys) { super(); this.isTTY = true; this.keys = keys; }
    setRawMode() {}
    pause() {}
    resume() { queueMicrotask(() => this.emit("keypress", "", { name: this.keys.shift() })); }
  }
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
