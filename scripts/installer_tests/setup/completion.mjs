import assert from "node:assert/strict";
import { mkdir, readFile, readdir, symlink, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { makeRelease } from "../registration/release.mjs";
import { shellWord } from "./subject.mjs";
import { doctorReport, installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";

const prompt = "Use Delegate (agent-integration) to run a separate read-only CLI session on this project (10m budget): summarize its purpose and the 3 most important files, then return the collected result.";
const checkFailed = "   If it does not, make sure that your shell can read that startup file, and that no later line in it changes PATH.\n";
const observations = /available|not_initialized|not_checked|active_work|Manual PATH step|Detected harnesses/;

function assertEnding(result, pathNote) {
  assert.equal(result.code, 0, result.stderr);
  assert.equal(result.stderr, "");
  assert.match(result.stdout, /^Package: delegation-layer \d+\.\d+\.\d+\nSelected CLI: /);
  assert.ok(result.stdout.includes(`(${pathNote})\nSetup completed.\n`), result.stdout);
  assert.match(result.stdout, /No task was launched\. Skill loading, hooks and provider login are not verified yet\./);
  assert.ok(result.stdout.endsWith(`\n\n${prompt}\n`), "the prompt must be the last line");
  assert.doesNotMatch(result.stdout, observations);
}

// A PATH answer is a promise about what the person will see, so each state has its own words.
async function testPathStates(fixture) {
  const ready = await fixture("completion-ready");
  await installed(ready);
  const onPath = await run(ready);
  assertEnding(onPath, "on PATH");
  assert.doesNotMatch(onPath.stdout, /command -v delegate|new terminal|startup file/i);
  assert.match(onPath.stdout, /1\. Restart or resume Claude Code\./);
  assert.ok(onPath.stdout.includes(`Full details: ${join(ready.bin, "delegate")} doctor --json\n`));

  const missing = await fixture("completion missing");
  await installed(missing);
  await writeFile(join(missing.home, ".zshrc"), "unchanged");
  const before = await readdir(missing.home);
  const offPath = await run(missing, ["--install-dir", missing.bin], { environment: { PATH: "", SHELL: "/bin/zsh" } });
  assertEnding(offPath, "not on PATH");
  assert.match(offPath.stdout, /1\. Add Delegate to PATH\.\n {3}If this terminal runs zsh:\n/);
  assert.ok(offPath.stdout.includes(`\n     export PATH='${missing.bin}':"$PATH"\n`));
  assert.match(offPath.stdout, /For new zsh terminals:\n {5}printf .*>> "\$\{ZDOTDIR:-\$HOME\}\/\.zshrc"\n/);
  assert.ok(offPath.stdout.includes(`check that \`command -v delegate\` prints ${join(missing.bin, "delegate")}.\n${checkFailed}`));
  assert.match(offPath.stdout, /2\. Start Claude Code from that new terminal\./);
  assert.equal(await readFile(join(missing.home, ".zshrc"), "utf8"), "unchanged");
  assert.deepEqual((await readdir(missing.home)).filter((name) => !before.includes(name)), [".claude"], "setup must not write a shell file");

  const unknownShell = await run(missing, ["--install-dir", missing.bin], { environment: { PATH: "", SHELL: "/bin/tcsh" } });
  assertEnding(unknownShell, "not on PATH");
  assert.ok(unknownShell.stdout.includes(`Put ${missing.bin} first on PATH in the startup file of your shell.`));
  assert.ok(unknownShell.stdout.includes(checkFailed));
  assert.doesNotMatch(unknownShell.stdout, /export PATH|set -gx/);

  const colon = await fixture("completion:colon");
  await installed(colon);
  const unusable = await run(colon, ["--install-dir", colon.bin], { environment: { PATH: "", SHELL: "/bin/zsh" } });
  assertEnding(unusable, "not on PATH");
  assert.match(unusable.stdout, /1\. Choose another CLI directory\. PATH cannot hold /);
  assert.doesNotMatch(unusable.stdout, /export PATH|new terminal/);

  // A linked home directory or a linked file is the same installation under another name.
  const linked = await fixture("completion-linked");
  await installed(linked);
  await symlink(linked.bin, join(linked.directory, "linked-bin"));
  await mkdir(join(linked.directory, "links"));
  await symlink(join(linked.bin, "delegate"), join(linked.directory, "links/delegate"));
  for (const entry of ["linked-bin", "links"]) {
    const same = await run(linked, ["--install-dir", linked.bin], { environment: { PATH: join(linked.directory, entry) } });
    assertEnding(same, "on PATH");
    assert.doesNotMatch(same.stdout, /Choose one Delegate|Only removing/);
  }
  // Shells skip these, so setup cannot say which CLI they will run.
  const skipped = (name) => join(linked.directory, name);
  await Promise.all(["broken", "folder/delegate", "plain"].map((name) => mkdir(skipped(name), { recursive: true })));
  await symlink(skipped("nothing"), skipped("broken/delegate"));
  await writeFile(skipped("plain/delegate"), "not a program");
  for (const entry of ["broken", "folder", "plain"]) {
    const unclear = await run(linked, ["--install-dir", linked.bin], { environment: { PATH: skipped(entry) } });
    assertEnding(unclear, "PATH could not be checked");
    assert.ok(unclear.stdout.includes(checkFailed));
    assert.doesNotMatch(unclear.stdout, /Choose one Delegate/);
  }

  const shadowed = await fixture("completion-shadowed");
  await installed(shadowed);
  const other = join(shadowed.directory, "other");
  await installed({ bin: other });
  const second = await run(shadowed, ["--install-dir", shadowed.bin], { environment: { PATH: `${other}:${shadowed.bin}`, SHELL: "/usr/bin/fish" } });
  assertEnding(second, "another delegate is first on PATH");
  assert.ok(second.stdout.includes(`PATH finds ${join(other, "delegate")} first, so your agents will use that one.`));
  assert.match(second.stdout, /To keep it, rerun setup without --install-dir/);
  assert.ok(second.stdout.includes(checkFailed));
  assert.ok(second.stdout.includes(`This puts every program in ${shadowed.bin} first, not only delegate`));
  assert.ok(second.stdout.includes(`If this terminal runs fish:\n     set -gx PATH ${shadowed.bin} $PATH\n`));
}

// Codex runs commands in zsh or bash, so its running server misses a PATH line in any other shell.
async function testCodexServer(fixture) {
  const f = await fixture("completion-codex-server");
  await installed(f);
  const restart = /codex app-server daemon restart/;
  const offPath = (harness, SHELL) => run(f, ["--yes", "--harness", harness, "--install-dir", f.bin], { defaults: true, environment: { PATH: "", SHELL } });
  for (const shell of ["/usr/bin/fish", "/bin/tcsh"]) assert.match((await offPath("codex", shell)).stdout, restart, shell);
  assert.doesNotMatch((await offPath("claude", "/usr/bin/fish")).stdout, restart);
  for (const shell of ["/bin/zsh", "/bin/bash"]) assert.doesNotMatch((await offPath("codex", shell)).stdout, restart, shell);
  const onPath = await run(f, ["--yes", "--harness", "codex"], { defaults: true, environment: { SHELL: "/usr/bin/fish" } });
  assert.doesNotMatch(onPath.stdout, restart);
}

async function testAgents(fixture) {
  const codex = await fixture("completion-codex");
  await installed(codex);
  const guide = /Codex may ask for approval .*https:\/\/github\.com\/hishamkaram\/delegation-layer\/blob\/main\/skills\/agent-integration\/examples\/codex-lead\.md/;
  const hooks = await run(codex, ["--yes", "--harness", "claude,codex,cursor", "--routing", "default"], { defaults: true });
  assertEnding(hooks, "on PATH");
  assert.match(hooks.stdout, /Routing: Claude Code hooks configured; Codex hooks configured; Cursor has no hook support, skill only/);
  assert.match(hooks.stdout, /Restart or resume Claude Code, Codex, and Cursor\./);
  assert.match(hooks.stdout, /review and trust the Delegate hooks when it asks, or run \/hooks\./);
  assert.match(hooks.stdout, guide);

  const skillOnly = await run(codex, ["--yes", "--harness", "codex"], { defaults: true });
  assertEnding(skillOnly, "on PATH");
  assert.match(skillOnly.stdout, /Routing: skill only; existing hook settings were not changed/);
  assert.match(skillOnly.stdout, guide);
  assert.doesNotMatch(skillOnly.stdout, /trust the Delegate hooks/);

  const claudeHooks = await run(codex, ["--yes", "--harness", "claude", "--routing", "default"], { defaults: true });
  assertEnding(claudeHooks, "on PATH");
  assert.match(claudeHooks.stdout, /Routing: Claude Code hooks configured\n/);
  assert.doesNotMatch(claudeHooks.stdout, /Codex/);

  const universal = await run(codex, ["--yes", "--harness", "universal"], { defaults: true });
  assertEnding(universal, "on PATH");
  assert.match(universal.stdout, /Restart or resume your agent\./);
  assert.doesNotMatch(universal.stdout, /Codex/);
}

// Setup can succeed while something still needs the person, so a short ending must keep it.
async function testAttention(fixture, root) {
  const scheduler = await fixture("completion-scheduler");
  const issue = (area) => ({ area, code: `${area}_code`, next_step: `Repair the ${area}.` });
  await installed(scheduler, { payload: doctorReport(scheduler.bin, {
    issues: [issue("installation")], scheduler: { compatibility: "newer_schema", verification: "read_only", issues: [issue("scheduler")] },
  }) });
  const advisory = await run(scheduler);
  assertEnding(advisory, "on PATH");
  assert.match(advisory.stdout, /Needs your attention:\n {2}installation: installation_code; Repair the installation\.\n {2}scheduler: scheduler_code; Repair the scheduler\.\n/);

  const registration = await fixture("completion-registration");
  await installed(registration);
  await mkdir(join(registration.home, ".claude/skills/delegate-upgrade"), { recursive: true });
  await writeFile(join(registration.home, ".claude/skills/delegate-upgrade/SKILL.md"), "older copy");
  const published = await run(registration, ["--force"], { packageRoot: await makeRelease(root, "0.20.0") });
  assertEnding(published, "on PATH");
  assert.match(published.stdout, /Needs your attention:\n {2}agent-integration is not updated automatically\..*\n {2}delegate-upgrade is not updated automatically\./);
}

async function testProviderCommand(fixture) {
  const f = await fixture("completion-provider");
  const provider = { id: "claude:print", status: "static_ready", executable: "/p", authentication: "unknown", verification: "static_preflight" };
  await installed(f, { payload: doctorReport(f.bin, { provider }) });
  const cwd = join(f.directory, "a project");
  const result = await run(f, ["--provider", "claude:print", "--cwd", cwd]);
  assert.equal(result.code, 0, result.stderr);
  assert.ok(result.stdout.includes(`Full details: ${join(f.bin, "delegate")} doctor --json --provider claude:print --cwd ${shellWord(cwd)}\n`));
  assert.match(result.stdout, /First-task example/);
  assert.ok(!result.stdout.includes(prompt), "the recipe replaces the prompt");
}

export async function testCompletion(fixture, root) {
  await testPathStates(fixture);
  await testCodexServer(fixture);
  await testAgents(fixture);
  await testAttention(fixture, root);
  await testProviderCommand(fixture);
}
