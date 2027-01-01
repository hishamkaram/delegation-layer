import assert from "node:assert/strict";
import { readFile, stat } from "node:fs/promises";
import { join } from "node:path";
import { doctorReport, executable, installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";
import { noSkill } from "./fixture.mjs";

export async function testReady(fixture) {
  const matching = await fixture("matching");
  const additive = doctorReport(matching.bin);
  additive.future_field = { allowed: true };
  additive.scheduler = {
    compatibility: "newer_schema", verification: "read_only",
    issues: [{ area: "scheduler", code: "newer_schema", next_step: "Use a compatible build." }],
  };
  additive.installation.roles.future_role = { arbitrary: "additive" };
  await installed(matching, { payload: additive });
  const success = await run(matching);
  assert.equal(success.code, 0, success.stderr);
  assert.match(success.stdout, /Setup completed/);
  assert.match(success.stdout, /scheduler: newer_schema; Use a compatible build\./);
  assert.doesNotMatch(success.stdout, / dispatch /);
  assert.equal(success.calls.length, 0);
  const skill = join(matching.home, ".claude/skills/agent-integration/SKILL.md");
  const first = await stat(skill);
  const repeat = await run(matching);
  assert.equal(repeat.stdout, success.stdout, "a second run must report the same result");
  assert.equal((await stat(skill)).ino, first.ino, "a second run must keep the matching skill");
}

export async function testRejected(fixture, root) {
  for (const [name, payload, code] of [
    ["unsupported", { schema_version: 2 }, 0],
    ["malformed-fields", { ...doctorReport(root), supervisor: {} }, 0],
    ["malformed-scheduler", { ...doctorReport(root), scheduler: { issues: [{ code: 1 }] } }, 0],
    ["nonzero", doctorReport(root), 1],
    ["blocked", doctorReport(root), 2],
  ]) {
    const f = await fixture(name);
    await installed(f, { payload, code });
    const result = await run(f, ["--routing", "default"]);
    assert.equal(result.code, 1, name);
    await noSkill(f);
    await assert.rejects(readFile(join(f.home, ".claude/settings.json")), { code: "ENOENT" });
  }

  for (const initiallyInstalled of [true, false]) {
    const rejected = await fixture(`rejected-request-${initiallyInstalled}`);
    const rejectedSource = "process.stderr.write('private native diagnostic must not be echoed'); process.exitCode = 2;";
    if (initiallyInstalled) await executable(join(rejected.bin, "delegate"), rejectedSource);
    const result = await run(rejected, ["--provider", "bad:profile", "--cwd", rejected.cwd, "--routing", "default", "--install-dir", rejected.bin], {
      install: async () => executable(join(rejected.bin, "delegate"), rejectedSource),
    });
    assert.equal(result.code, 2, result.stderr);
    assert.match(result.stderr, /Doctor command\/request rejected/);
    assert.match(result.stderr, /check the provider options/);
    assert.match(result.stderr, /if doctor is unsupported/);
    assert.match(result.stderr, /Usage: delegation-layer setup/);
    assert.doesNotMatch(result.stderr + result.stdout, /private native diagnostic/);
    assert.ok(result.stdout.includes(`Completed: ${initiallyInstalled ? "none" : "CLI installation"}`));
    await noSkill(rejected);
    await assert.rejects(readFile(join(rejected.home, ".claude/settings.json")), { code: "ENOENT" });
  }

  const contradictory = [
    ["installation-blocked", (report) => { report.installation.status = "blocked"; }],
    ["installation-incomplete", (report) => { report.installation.status = "observation_incomplete"; }],
    ["missing-role", (report) => { report.installation.roles.delegate_run.status = "missing"; }],
    ["root-incomplete", (report) => { report.root.status = "observation_incomplete"; }],
    ["binding-incomplete", (report) => { report.supervisor.binding = "observation_incomplete"; }],
    ["provider-blocked", (report) => { report.provider.status = "blocked"; }],
    ["provider-incomplete", (report) => { report.provider.status = "observation_incomplete"; }],
    ["provider-id-mismatch", (report) => { report.provider.id = "another:profile"; }],
  ];
  for (const [name, change] of contradictory) {
    const f = await fixture(name);
    const providerReport = { id: "claude:print", status: "static_ready", executable: "/installed/provider", authentication: "unknown", verification: "static_preflight" };
    const payload = doctorReport(f.bin, { provider: providerReport });
    change(payload);
    await installed(f, { payload, code: 0 });
    const result = await run(f, ["--provider", "claude:print", "--cwd", f.cwd, "--routing", "default"]);
    assert.equal(result.code, 1, name);
    assert.match(result.stderr, name === "provider-id-mismatch" ? /malformed doctor report/ : /exit status conflicts/);
    await noSkill(f);
    await assert.rejects(readFile(join(f.home, ".claude/settings.json")), { code: "ENOENT" });
  }
}
