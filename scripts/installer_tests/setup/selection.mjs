import assert from "node:assert/strict";
import { chmod, lstat, mkdir, symlink, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { shellQuote } from "./subject.mjs";
import { doctorReport, executable, installed } from "./doctor.mjs";
import { run } from "./invocation.mjs";
import { noSkill } from "./fixture.mjs";
import { packageRoot } from "../fixture/package.mjs";

export async function testCliSelection(fixture, root) {
  const environmentSelection = await fixture("environment-selection");
  const environmentBin = join(environmentSelection.directory, "environment-bin");
  await executable(join(environmentBin, "delegate"), `process.stdout.write(${JSON.stringify(JSON.stringify(doctorReport(root)))});`);
  await executable(join(environmentSelection.bin, "delegate"), "throw new Error('PATH must not win');");
  const envSelected = await run(environmentSelection, [], { environment: { DELEGATION_LAYER_INSTALL_DIR: environmentBin } });
  assert.equal(envSelected.code, 0, envSelected.stderr);
  assert.ok(envSelected.stdout.includes(`Selected CLI: ${join(environmentBin, "delegate")}`));
  await installed(environmentSelection);
  const explicitSelected = await run(environmentSelection, ["--install-dir", environmentSelection.bin], { environment: { DELEGATION_LAYER_INSTALL_DIR: environmentBin } });
  assert.equal(explicitSelected.code, 0, explicitSelected.stderr);
  assert.ok(explicitSelected.stdout.includes(`Selected CLI: ${join(environmentSelection.bin, "delegate")}`));

  const defaultSelection = await fixture("default-selection");
  const defaultBin = join(defaultSelection.home, ".local/bin");
  await executable(join(defaultBin, "delegate"), `process.stdout.write(${JSON.stringify(JSON.stringify(doctorReport(defaultBin)))});`);
  const defaultSelected = await run(defaultSelection);
  assert.equal(defaultSelected.code, 0, defaultSelected.stderr);
  assert.ok(defaultSelected.stdout.includes(`Selected CLI: ${join(defaultBin, "delegate")}`));

  const pathEntries = await fixture("path-entries");
  await installed(pathEntries);
  await executable(join(pathEntries.cwd, "delegate"), "throw new Error('empty PATH must not select cwd');");
  const notDirectory = join(pathEntries.directory, "not-a-directory");
  await writeFile(notDirectory, "regular PATH entry");
  const inaccessible = join(pathEntries.directory, "inaccessible");
  await mkdir(inaccessible);
  await executable(join(inaccessible, "delegate"), "throw new Error('unavailable PATH entry');");
  await chmod(inaccessible, 0);
  try {
    // Elevated users can traverse mode-000 directories; exercise EACCES on
    // ordinary contributor/CI accounts, and still cover ENOTDIR on every host.
    const deniedEntry = process.getuid?.() === 0 ? "" : inaccessible;
    const unusualPath = `:${notDirectory}:${deniedEntry}::${pathEntries.bin}:`;
    const pathSelected = await run(pathEntries, [], { environment: { PATH: unusualPath } });
    assert.equal(pathSelected.code, 0, pathSelected.stderr);
    assert.ok(pathSelected.stdout.includes(`Selected CLI: ${join(pathEntries.bin, "delegate")}`));
    const temporary = join(pathEntries.directory, "node_modules/.bin");
    await mkdir(temporary, { recursive: true });
    await symlink(join(packageRoot, "scripts/installer/cli/launch.mjs"), join(temporary, "delegate"));
    const throughNpx = await run(pathEntries, [], { environment: { PATH: `${temporary}:${pathEntries.bin}` } });
    assert.equal(throughNpx.code, 0, throughNpx.stderr);
    assert.ok(throughNpx.stdout.includes(`Selected CLI: ${join(pathEntries.bin, "delegate")}`));
    const explicitDespitePath = await run(pathEntries, ["--install-dir", pathEntries.bin], { environment: { PATH: `${notDirectory}:${deniedEntry}` } });
    assert.equal(explicitDespitePath.code, 0, explicitDespitePath.stderr);
  } finally {
    await chmod(inaccessible, 0o700);
  }
  await executable(join(defaultSelection.cwd, "delegate"), "throw new Error('unset PATH must not select cwd');");
  for (const path of [undefined, ""]) {
    const withoutPath = await run(defaultSelection, [], { environment: { PATH: path, DELEGATION_LAYER_INSTALL_DIR: "" } });
    assert.equal(withoutPath.code, 0, withoutPath.stderr);
    assert.ok(withoutPath.stdout.includes(`Selected CLI: ${join(defaultBin, "delegate")}`));
  }

  const advisoryPath = await fixture("advisory-path");
  await installed(advisoryPath);
  const loopEntry = join(advisoryPath.directory, "loop");
  await symlink("loop", loopEntry);
  const longEntry = join(advisoryPath.directory, "x".repeat(512));
  for (const [name, entry, code] of [["loop", loopEntry, "ELOOP"], ["long", longEntry, "ENAMETOOLONG"]]) {
    await assert.rejects(lstat(join(entry, "delegate")), { code }, "the fixture must produce the requested native PATH observation failure");
    for (const useEnvironment of [false, true]) {
      const result = await run(advisoryPath, useEnvironment ? [] : ["--install-dir", advisoryPath.bin], {
        environment: { PATH: `${entry}:${advisoryPath.bin}`, ...(useEnvironment ? { DELEGATION_LAYER_INSTALL_DIR: advisoryPath.bin } : {}) },
      });
      assert.equal(result.code, 0, result.stderr);
      assert.ok(result.stdout.includes(`Selected CLI: ${join(advisoryPath.bin, "delegate")}`));
      assert.match(result.stdout, /Current PATH selection: unknown \(PATH inspection unavailable\)/);
      assert.ok(result.stdout.includes(`${shellQuote(join(advisoryPath.bin, "delegate"))} doctor --json`));
      assert.doesNotMatch(result.stderr + result.stdout, /ELOOP|ENAMETOOLONG/);
      assert.equal(result.calls.length, 0);
    }
    const automatic = await fixture(`automatic-path-${name}`);
    await installed(automatic);
    const failed = await run(automatic, [], { environment: { PATH: `${entry}:${automatic.bin}` } });
    assert.equal(failed.code, 1, "automatic selection must not infer a fallback from unobservable PATH");
    assert.equal(failed.calls.length, 0);
    await noSkill(automatic);
  }

  for (const role of ["delegate-run", "pueue", "pueued"]) {
    const partial = await fixture(`partial-${role}`);
    await symlink(join(partial.directory, "missing"), join(partial.bin, role));
    const result = await run(partial, ["--install-dir", partial.bin]);
    assert.equal(result.code, 1);
    assert.match(result.stderr, new RegExp(`existing roles: ${role}`));
    assert.equal(result.calls.length, 0);
    await noSkill(partial);
  }
  const broken = await fixture("broken-path");
  await symlink(join(broken.directory, "missing"), join(broken.bin, "delegate"));
  const blockedPath = await run(broken);
  assert.equal(blockedPath.code, 1);
  assert.match(blockedPath.stderr, /Selected Delegate is unusable/);
  assert.equal(blockedPath.calls.length, 0);

  const shadowed = await fixture("shadowed");
  const selected = join(shadowed.directory, "selected");
  await executable(join(selected, "delegate"), `process.stdout.write(${JSON.stringify(JSON.stringify(doctorReport(selected)))});`);
  await executable(join(shadowed.bin, "delegate"), "throw new Error('wrong CLI selected');");
  const shadow = await run(shadowed, ["--install-dir", selected]);
  assert.equal(shadow.code, 0, shadow.stderr);
  assert.match(shadow.stdout, /Manual PATH step/);
  assert.ok(shadow.stdout.includes(`Selected CLI: ${join(selected, "delegate")}`));
}
