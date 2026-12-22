import assert from "node:assert/strict";
import { lstat, mkdtemp, readFile, readdir, readlink, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { entrypoint, packageRoot } from "../fixture/package.mjs";
import { run } from "./process.mjs";
import { releaseFixture } from "./race.mjs";

const { version } = JSON.parse(await readFile(join(packageRoot, "package.json"), "utf8"));
const root = await realpath(await mkdtemp(join(tmpdir(), "delegate-publication-test-")));
try {
  const scenario = await releaseFixture(root, version);

  for (const kind of ["file", "symlink", "directory"]) {
    const f = await scenario(`racing-${kind}`, kind);
    assert.equal(f.result.status, 1, f.result.stderr);
    assert.match(f.result.stderr, /Could not publish pueue .*destination already exists and was preserved/);
    assert.match(f.result.stderr, /Published roles: delegate-run/);
    assert.match(f.result.stdout, /Setup stopped at: exact-version CLI installation/);
    assert.doesNotMatch(f.result.stdout, /Setup completed/);
    if (kind === "file") assert.equal(await readFile(f.target, "utf8"), "foreign role");
    if (kind === "symlink") {
      assert.equal(await readlink(f.target), f.foreign);
      assert.equal(await readFile(f.foreign, "utf8"), "foreign symlink target");
    }
    if (kind === "directory") assert.deepEqual(await readdir(f.target), ["keep"]);
    assert.ok((await lstat(join(f.bin, "delegate-run"))).isFile(), "partial publication must be reported and retained");
    await assert.rejects(lstat(join(f.bin, "delegate")), { code: "ENOENT" });
    await assert.rejects(lstat(join(f.home, ".agents/skills/agent-integration")), { code: "ENOENT" });
    assert.ok((await readdir(f.bin)).every((name) => !name.startsWith(".delegation-layer-stage.")), "owned staging directory must be cleaned");
    const retry = run(process.execPath, [entrypoint, "setup", "--install-dir", f.bin, "--harness", "universal", "--yes", "--force"], { cwd: f.directory, env: f.env });
    assert.equal(retry.status, 1);
    assert.match(retry.stderr, /Partial CLI installation/);
  }

  const fresh = await scenario("fresh", "none");
  assert.equal(fresh.result.status, 0, fresh.result.stderr);
  assert.match(fresh.result.stdout, /Setup completed/);
  await writeFile(fresh.target, "old installation role");
  const refusal = run("sh", [join(packageRoot, "install.sh")], {
    cwd: fresh.directory, env: { ...fresh.env, DELEGATION_LAYER_VERSION: version, FAIL_ACTIVATION: "yes" },
  });
  assert.equal(refusal.status, 43, "shell replacement must surface the coordinator's refusal");
  assert.equal(await readFile(fresh.target, "utf8"), "old installation role", "refusal must not publish files");
  const legacyUpgrade = run(process.execPath, [entrypoint, "install-cli", "--version", version, "--install-dir", fresh.bin], { cwd: fresh.directory, env: fresh.env });
  assert.equal(legacyUpgrade.status, 0, legacyUpgrade.stderr);
  assert.equal(await readFile(fresh.target, "utf8"), "#!/bin/sh\nexit 0\n", "ordinary install-cli must retain its upgrade behavior");
  assert.match(await readFile(join(fresh.home, "activated"), "utf8"), /^[a-f0-9]{64}$/);
  console.log("CLI publication race checks passed (file, symlink, directory, fresh install, legacy upgrade).");
} finally {
  await rm(root, { recursive: true, force: true });
}
