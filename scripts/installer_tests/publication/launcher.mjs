import assert from "node:assert/strict";
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { makeArchive } from "./archive.mjs";
import { run, script } from "./process.mjs";

const root = await realpath(await mkdtemp(join(tmpdir(), "delegate npm launcher ")));
try {
  const source = join(root, "package");
  const home = join(root, "home");
  const shim = join(root, "shim");
  const prefix = join(root, "prefix");
  await mkdir(home);
  await mkdir(shim);
  const env = {
    HOME: home, PATH: `${shim}:${process.env.PATH}`, TMPDIR: root,
    npm_config_offline: "true", npm_config_cache: join(root, "cache"),
    npm_config_userconfig: join(root, "user.npmrc"), npm_config_globalconfig: join(root, "global.npmrc"),
  };
  const command = (program, args, overrides = {}) => run(program, args, { cwd: root, env: { ...env, ...overrides } });
  const unpack = command("tar", ["-xzf", process.argv[2]]);
  assert.equal(unpack.status, 0, unpack.stderr);
  const { version } = JSON.parse(await readFile(join(source, "package.json"), "utf8"));
  const { checksums, archiveName, archive } = await makeArchive(root, version);
  await mkdir(join(source, "release"));
  await writeFile(join(source, "release/checksums.txt"), await readFile(checksums));
  const packed = command("npm", ["pack", "--ignore-scripts", source]);
  assert.equal(packed.status, 0, packed.stderr);
  const install = command("npm", ["install", "--global", "--prefix", prefix, "--no-audit", "--ignore-scripts", join(root, packed.stdout.trim())]);
  assert.equal(install.status, 0, install.stderr);
  const launcher = join(prefix, "bin", "delegate");
  env.EXPECT_LAUNCHER = await realpath(launcher);
  env.EXPECT_CWD = root;
  env.DELEGATION_LAYER_VERSION = "0.0.0";
  env.DELEGATION_LAYER_INSTALL_DIR = join(root, "foreign");
  await script(join(shim, "curl"), `#!${process.execPath}
const fs = require('node:fs');
const args = process.argv.slice(2);
const expected = ${JSON.stringify(`https://github.com/hishamkaram/delegation-layer/releases/download/v${version}/${archiveName}`)};
if (args.at(-1) !== expected || process.env.NO_DOWNLOAD) process.exit(8);
fs.copyFileSync(${JSON.stringify(archive)}, args[args.indexOf('-o') + 1]);
`);
  const wrapper = command(join(prefix, "bin/delegation-layer"), ["install-cli", "--help"]);
  assert.equal(wrapper.status, 0, wrapper.stderr);
  assert.match(wrapper.stderr, /delegation-layer install-cli/);
  const enroll = command(join(prefix, "bin/delegation-layer"), [
    "install", "--harness", "universal", "--scope", "global", "--yes", "--routing", "skill-only",
  ]);
  assert.equal(enroll.status, 0, enroll.stderr);
  const registry = join(home, ".local/share/delegation-layer/integrations");
  for (const item of ["agent-integration", "delegate-upgrade"]) {
    const record = JSON.parse(await readFile(join(registry, `.agents--skills--${item}.json`), "utf8"));
    assert.equal(record.version, version);
    assert.equal(record.scope, "global");
    assert.equal(record.target, `.agents/skills/${item}`);
    assert.match(record.files["SKILL.md"].sha256, /^[0-9a-f]{64}$/);
    if (item === "agent-integration") {
      const callback = record.files["scripts/delegate-routing-context.sh"];
      assert.equal(callback.sha256, undefined);
      assert.ok(callback.inode && callback.changed);
    }
  }
  const input = "caller stdin\n";
  for (const original of [[], ["version"], ["upgrade", "--tasks=wait", "--json", "--root", join(root, "custom root")],
    ["upgrade", "--ask"], ["dispatch", "--brief", "relative file"]]) {
    const result = run(launcher, original, { cwd: root, input, env: { ...env, BOOT_INPUT: input } });
    assert.equal(result.status, original[0] === "version" ? 0 : 41, result.stderr);
    assert.deepEqual(JSON.parse(result.stdout), original);
    if (result.status !== 0) assert.match(result.stderr, /bootstrap refusal/);
  }
  const fresh = command(launcher, ["upgrade"]);
  assert.equal(fresh.status, 0, fresh.stderr);
  assert.deepEqual(JSON.parse(fresh.stdout), ["upgrade"]);
  const args = ["status", "--json", "unchanged argument"];
  const passive = command(launcher, args, { NO_DOWNLOAD: "yes", EXIT_CODE: "7" });
  assert.equal(passive.status, 7, passive.stderr);
  assert.deepEqual(JSON.parse(passive.stdout), args);
  const refused = command(launcher, ["--activate-package"], { FAIL_ACTIVATION: "yes" });
  assert.equal(refused.status, 43, refused.stderr);
  const activate = command(launcher, ["--activate-package"]);
  assert.equal(activate.status, 0, activate.stderr);
  assert.equal(activate.stdout, "");
  for (const options of [["--tasks=wait", "--json", "--root", join(root, "configured state")], ["--ask"]]) {
    const policy = command(launcher, ["--activate-package", ...options], { EXPECT_OPTIONS: JSON.stringify(options) });
    assert.equal(policy.status, 0, policy.stderr);
  }
  for (const options of [["--tasks=manual", "--ask"], ["--root", "relative"], ["--tasks=unsupported"], ["--source", root]]) {
    const rejected = command(launcher, ["--activate-package", ...options], { NO_DOWNLOAD: "yes" });
    assert.equal(rejected.status, 1);
    assert.match(rejected.stderr, /package activation option|absolute path/);
  }
  await writeFile(archive, "unexpected download");
  const wrongArchive = command(launcher, ["--activate-package"]);
  assert.equal(wrongArchive.status, 1, wrongArchive.stderr);
  assert.match(wrongArchive.stderr, /checksum verification failed/);
  const stillSelected = command(launcher, ["version"], { NO_DOWNLOAD: "yes" });
  assert.equal(stillSelected.status, 0, stillSelected.stderr);
  assert.deepEqual(JSON.parse(stillSelected.stdout), ["version"]);
  console.log("Packed npm launcher passed with scripts disabled, private prefix, offline package and local release.");
} finally {
  await rm(root, { force: true, recursive: true });
}
