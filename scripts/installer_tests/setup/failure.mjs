import assert from "node:assert/strict";
import { chmod, mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { makeRelease } from "../registration/release.mjs";
import { doctorReport, installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";

const stopped = (step, completed) => `Setup stopped at: ${step}. Completed: ${completed}. Remaining steps were not completed; no global rollback was attempted.\n`;

// The expected text is what setup printed before its success message became short.
function doctorText(bin) {
  return [
    `Doctor: root ${join(bin, "state")} (not_initialized); installation observed; compatibility not_checked.`,
    ...[["delegate", "delegate"], ["delegate_run", "delegate-run"], ["pueue", "pueue"], ["pueued", "pueued"]]
      .map(([role, file]) => `  ${role}: available (${join(bin, file)})`),
    "Supervisor: binding not_initialized; liveness not_checked; active_work unknown.",
  ];
}

function assertDetails(stdout, lines, ending) {
  assert.ok(stdout.includes(`${lines.join("\n")}\n${ending}`), stdout);
  assert.ok(stdout.endsWith(ending));
  assert.doesNotMatch(stdout, /Setup completed/);
}

export async function testFailureDetails(fixture, root) {
  const blocked = await fixture("failure-blocked");
  const provider = { id: "claude:print", status: "blocked", executable: "", authentication: "unknown", verification: "static_preflight" };
  await installed(blocked, { code: 2, payload: doctorReport(blocked.bin, {
    provider,
    issues: [{ area: "supervisor", code: "supervisor_installation_differs", next_step: "Follow the upgrade workflow." }],
    scheduler: { issues: [{ area: "scheduler", code: "migration_required", next_step: "Migrate it." }] },
  }) });
  const doctor = await run(blocked, ["--install-dir", blocked.bin, "--provider", "claude:print", "--cwd", blocked.cwd], { environment: { PATH: "" } });
  assert.equal(doctor.code, 1);
  assert.match(doctor.stderr, /^Error: Doctor did not complete successfully \(exit 2\)/);
  assertDetails(doctor.stdout, [
    `Manual PATH step: put ${blocked.bin} before other Delegate installations on PATH. Current PATH selection: none. Until PATH is verified, use this absolute command for passive checks: '${join(blocked.bin, "delegate")}' doctor --json`,
    ...doctorText(blocked.bin),
    "Provider claude:print: blocked; authentication unknown.",
    "  supervisor: supervisor_installation_differs; Follow the upgrade workflow.",
    "  scheduler: migration_required; Migrate it.",
  ], stopped("doctor", "none"));
  assert.ok(doctor.stdout.includes(`Selected CLI: ${join(blocked.bin, "delegate")} (not on PATH)\n`));

  const detected = await fixture("failure-detected");
  await installed(detected, { code: 2 });
  await mkdir(join(detected.home, ".claude"));
  const automatic = await run(detected, ["--yes"], { defaults: true });
  assert.equal(automatic.code, 1);
  assert.match(automatic.stdout, /^Detected harnesses:\n(?: {2}\d+\. .+\n)+Doctor: /m);
  assert.match(automatic.stdout, /^ {2}\d+\. Claude Code \(detected: .+\)$/m);

  const failedInstall = await fixture("failure-install");
  const install = await run(failedInstall, ["--install-dir", failedInstall.bin], { install: async () => { throw new Error("private"); } });
  assert.equal(install.code, 1);
  assert.match(install.stderr, /^Error: Could not install matching CLI release/);
  assert.match(install.stdout, /^Package: delegation-layer /);
  assert.ok(install.stdout.endsWith(stopped("exact-version CLI installation", "none")));

  const conflict = await fixture("failure-conflict");
  const skill = join(conflict.home, ".claude/skills/agent-integration/SKILL.md");
  await installed(conflict, { before: `const fs = require('node:fs'); fs.mkdirSync(${JSON.stringify(dirname(skill))}, {recursive:true}); fs.writeFileSync(${JSON.stringify(skill)}, 'concurrent content');` });
  const late = await run(conflict);
  assert.equal(late.code, 1);
  assert.match(late.stderr, /^Error: skill files already exist/);
  assertDetails(late.stdout, doctorText(conflict.bin), stopped("refreshed skill and routing validation", "doctor observations"));

  // Routing fails after the skills are written, so those writes must be visible.
  // Root ignores the directory mode that makes the settings write fail.
  if (process.getuid() === 0) return;
  const routing = await fixture("failure-routing");
  await installed(routing);
  const configuration = join(routing.home, ".claude");
  await mkdir(join(configuration, "skills"), { recursive: true });
  await chmod(configuration, 0o500);
  const partial = await run(routing, ["--routing", "default"]);
  await chmod(configuration, 0o700);
  assert.equal(partial.code, 1);
  assert.match(partial.stderr, /^Error: .*EACCES/);
  const names = ["agent-integration", "delegate-upgrade"];
  const target = (name) => join(configuration, "skills", name);
  assertDetails(partial.stdout, [
    ...doctorText(routing.bin), ...names.map((name) => `Installed ${name} skill: ${join(target(name), "SKILL.md")}`),
  ], stopped("routing installation", `doctor observations; ${names.map((name) => `skill ${target(name)}`).join("; ")}`));

  // The same late failure must also keep what setup said about automatic updates.
  const unregistered = await fixture("failure-unregistered");
  await installed(unregistered);
  const settings = join(unregistered.home, ".claude");
  await mkdir(join(settings, "skills/delegate-upgrade"), { recursive: true });
  await writeFile(join(settings, "skills/delegate-upgrade/SKILL.md"), "older copy");
  await chmod(settings, 0o500);
  const unfinished = await run(unregistered, ["--force", "--routing", "default"], { packageRoot: await makeRelease(root, "0.21.0") });
  await chmod(settings, 0o700);
  assert.equal(unfinished.code, 1);
  for (const name of names) assert.match(unfinished.stdout, new RegExp(`^${name} is not updated automatically\\.`, "m"));
}
