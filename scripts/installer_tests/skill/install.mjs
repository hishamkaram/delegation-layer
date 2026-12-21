import assert from "node:assert/strict";
import { chmod, mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { assertInstalled } from "./tree.mjs";

export async function testInstallation(root, runInstaller) {
  const project = join(root, "project");
  const home = join(root, "home");
  const bin = join(root, "bin");
  const fallbackProject = join(root, "fallback-project");
  const fallbackHome = join(root, "fallback-home");
  await mkdir(join(project, ".claude"), { recursive: true });
  await mkdir(bin, { recursive: true });
  await mkdir(home, { recursive: true });
  await mkdir(fallbackProject, { recursive: true });
  await mkdir(fallbackHome, { recursive: true });
  const claude = join(bin, "claude");
  await writeFile(claude, "#!/bin/sh\nexit 0\n");
  await chmod(claude, 0o755);

  const detected = runInstaller(["install"], { cwd: project, home, path: bin });
  assert.equal(detected.status, 0, detected.stderr);
  assert.match(detected.stdout, /detected: project \.claude/);
  assert.match(detected.stdout, /using global scope/);
  await assertInstalled(join(home, ".claude", "skills", "agent-integration"));

  const projectInstall = runInstaller(["install", "--scope", "project", "--harness", "claude", "--yes"], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(projectInstall.status, 0, projectInstall.stderr);
  await assertInstalled(join(project, ".claude", "skills", "agent-integration"));

  const idempotent = runInstaller(["install", "--scope", "project", "--harness", "claude"], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(idempotent.status, 0, idempotent.stderr);
  assert.match(idempotent.stdout, /Skill already installed/);

  const globalInstall = runInstaller(["install", "--scope", "global", "--harness", "pi"], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(globalInstall.status, 0, globalInstall.stderr);
  await assertInstalled(join(home, ".pi", "agent", "skills", "agent-integration"));

  const fallback = runInstaller(["install", "--yes"], {
    cwd: fallbackProject,
    home: fallbackHome,
    path: join(root, "empty-bin"),
  });
  assert.equal(fallback.status, 0, fallback.stderr);
  await assertInstalled(join(fallbackHome, ".agents", "skills", "agent-integration"));

  const changedSkill = join(project, ".claude", "skills", "agent-integration", "SKILL.md");
  await writeFile(changedSkill, "local change\n");
  const refusedOverwrite = runInstaller(["install", "--scope", "project", "--harness", "claude"], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(refusedOverwrite.status, 1);
  assert.match(refusedOverwrite.stderr, /use --force/);

  const forcedOverwrite = runInstaller(["install", "--scope", "project", "--harness", "claude", "--force"], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(forcedOverwrite.status, 0, forcedOverwrite.stderr);
  await assertInstalled(join(project, ".claude", "skills", "agent-integration"));

  return { project, home, bin };
}

export function testInvalidHarness(runInstaller, { project, home, bin }) {
  const invalidHarness = runInstaller(["install", "--harness", "unknown"], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(invalidHarness.status, 2);
  assert.match(invalidHarness.stderr, /unknown harness unknown/);

  const emptyHarness = runInstaller(["install", "--harness", ","], {
    cwd: project,
    home,
    path: bin,
  });
  assert.equal(emptyHarness.status, 2);
  assert.match(emptyHarness.stderr, /at least one harness name/);
}
