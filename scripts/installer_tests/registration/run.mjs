import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { chmod, lstat, mkdir, mkdtemp, readFile, readdir, realpath, rename, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { skillFiles } from "../../installer/skill/source.mjs";
import { fixtureChildren } from "../fixture/children.mjs";
import { readJSON } from "../fixture/json.mjs";
import { makeRelease } from "./release.mjs";

const names = ["agent-integration", "delegate-upgrade"];
const callback = "scripts/delegate-routing-context.sh";
const notice = /Automatic updates pending for delegate-upgrade/;
const unregistered = /delegate-upgrade is not updated automatically.*install it without --force/;
const { runChild, cleanup } = fixtureChildren();
const root = await realpath(await mkdtemp(join(tmpdir(), "delegate-registration-test-")));

const skill = (home, name = "delegate-upgrade") => join(home, ".agents/skills", name);
const registry = (home) => join(home, ".local/share/delegation-layer/integrations");
const receipt = (home, name = "delegate-upgrade") => join(registry(home), `.agents--skills--${name}.json`);

function install(release, home, options = [], node = []) {
  return runChild(process.execPath, [
    ...node, join(release, "scripts/install-agent-integration.mjs"),
    "install", "--harness", "universal", "--scope", "global", "--yes", "--routing", "skill-only", ...options,
  ], { cwd: root, encoding: "utf8", env: { ...process.env, HOME: home, DELEGATION_LAYER_HOME: home, CLAUDE_CONFIG_DIR: "", CODEX_HOME: "" } });
}

function installed(release, home, options) {
  const result = install(release, home, options);
  assert.equal(result.status, 0, result.stderr);
  return result.stdout;
}

async function assertDescribesDisk(home, version) {
  for (const name of names) {
    const record = await readJSON(receipt(home, name));
    const directory = await lstat(skill(home, name), { bigint: true });
    assert.equal(record.version, version);
    assert.deepEqual([record.device, record.inode], [String(directory.dev), String(directory.ino)]);
    assert.deepEqual(Object.keys(record.files).sort(), await skillFiles(skill(home, name)));
    for (const [file, stamp] of Object.entries(record.files)) {
      const path = join(skill(home, name), file);
      const stat = await lstat(path, { bigint: true });
      assert.equal(stamp.mode, Number(stat.mode & 0o7777n), file);
      if (file === callback) assert.deepEqual([stamp.inode, stamp.changed], [String(stat.ino), String(stat.ctimeNs)]);
      else assert.equal(stamp.sha256, createHash("sha256").update(await readFile(path)).digest("hex"), file);
    }
    assert.equal((await lstat(receipt(home, name))).mode & 0o777, 0o600);
  }
  assert.deepEqual((await readdir(registry(home))).filter((name) => name.endsWith(".json")).sort(), names.map((name) => `.agents--skills--${name}.json`));
}

async function enrolledHome(name, release) {
  const home = join(root, name);
  await mkdir(home);
  installed(release, home);
  return home;
}

async function testReplacementRenewsReceipt(older, newer) {
  const home = await enrolledHome("replaced", older);
  await assertDescribesDisk(home, "0.20.0");
  await writeFile(join(skill(home), "SKILL.md"), "local edit that --force replaces");
  assert.doesNotMatch(installed(newer, home, ["--force"]), /pending/);
  await assertDescribesDisk(home, "0.21.0");
  installed(older, home, ["--force"]);
  await assertDescribesDisk(home, "0.20.0");
}

async function testEmptiedDirectoryRenewsReceipt(older, newer) {
  const home = await enrolledHome("emptied", older);
  for (const name of names) {
    for (const entry of await readdir(skill(home, name))) await rm(join(skill(home, name), entry), { recursive: true });
  }
  assert.doesNotMatch(installed(newer, home), /pending/);
  await assertDescribesDisk(home, "0.21.0");
}

async function testUnregisteredSkillStaysUnregistered(older, newer) {
  const home = await enrolledHome("unregistered", older);
  await rm(registry(home), { recursive: true });
  for (const [release, options] of [[older, []], [newer, ["--force"]]]) {
    assert.match(installed(release, home, options), unregistered);
    await assert.rejects(lstat(registry(home)), { code: "ENOENT" });
  }
}

async function testRetiredFiles(older, newer) {
  const home = await enrolledHome("retired", older);
  assert.doesNotMatch(installed(newer, home, ["--force"]), /pending/);
  await assertDescribesDisk(home, "0.21.0");
  await assert.rejects(lstat(join(skill(home), "retired")), { code: "ENOENT" });

  const edited = await enrolledHome("retired-edited", older);
  await writeFile(join(skill(edited), "references/retired.md"), "local edit");
  await writeFile(join(skill(edited), "own.md"), "own file");
  await mkdir(join(skill(edited), "own-directory"));
  const output = installed(newer, edited, ["--force"]);
  assert.match(output, notice);
  assert.match(output, /own-directory, own\.md, references\/retired\.md/);
  assert.doesNotMatch(output, /notes\.md/);
  assert.equal(await readFile(join(skill(edited), "references/retired.md"), "utf8"), "local edit");
  assert.equal(await readFile(join(skill(edited), "own.md"), "utf8"), "own file");
  await rm(join(skill(edited), "references/retired.md"));
  await rm(join(skill(edited), "own.md"));
  await rm(join(skill(edited), "own-directory"), { recursive: true });
  await assertDescribesDisk(edited, "0.21.0");
}

// The installer neither reads nor removes what may be a program or someone else's.
async function testOnlyClaimedDocumentsAreRead(older, newer) {
  const home = await enrolledHome("retired-unread", older);
  await writeFile(join(skill(home), "private"), "unreadable", { mode: 0o000 });
  await chmod(join(skill(home), "references/retired.md"), 0o755);
  assert.match(installed(newer, home, ["--force"]), /does not contain private, references\/retired\.md\./);
  await rm(join(skill(home), "private"));
  await rm(join(skill(home), "references/retired.md"));
  await assertDescribesDisk(home, "0.21.0");
}

// Case does not count on every disk, and the new file is then the old one.
async function testRespelledFilesGetTheNewSpelling(older) {
  const release = await makeRelease(root, "0.22.0");
  const source = (release) => join(release, "skills/delegate-upgrade");
  await writeFile(join(source(release), "references/Retired.md"), await readFile(join(source(older), "references/retired.md")));
  await mkdir(join(source(release), "Retired/Deep"), { recursive: true });
  await writeFile(join(source(release), "Retired/Deep/notes.md"), "new notes");
  const home = await enrolledHome("respelled", older);
  assert.doesNotMatch(installed(release, home, ["--force"]), /pending/);
  await assertDescribesDisk(home, "0.22.0");
  assert.doesNotMatch(installed(release, home), /pending/);
}

async function testInterruptedRemovalGoesOn(older, newer) {
  const preload = join(root, "exit-before-rmdir.mjs");
  await writeFile(preload, [
    'import fs from "node:fs/promises";',
    'import { syncBuiltinESMExports } from "node:module";',
    "fs.rmdir = async () => process.exit(9);",
    "syncBuiltinESMExports();",
    "",
  ].join("\n"));
  const home = await enrolledHome("interrupted-removal", older);
  assert.equal(install(newer, home, ["--force"], ["--import", preload]).status, 9);
  assert.deepEqual(await readdir(join(skill(home), "retired/deep")), []);
  assert.doesNotMatch(installed(newer, home), /pending/);
  await assert.rejects(lstat(join(skill(home), "retired")), { code: "ENOENT" });
  await assertDescribesDisk(home, "0.21.0");
}

async function testCheckoutKeepsReceipt(older, checkout) {
  const home = await enrolledHome("checkout", older);
  const claim = await readFile(receipt(home), "utf8");
  installed(checkout, home, ["--force"]);
  assert.equal(await readFile(receipt(home), "utf8"), claim);
}

async function testSuccessor(older, newer) {
  const home = await enrolledHome("successor", older);
  const claim = await readFile(receipt(home), "utf8");
  // Keep the old directory so that the filesystem cannot reuse its identity.
  await rename(skill(home), join(home, "removed"));
  await mkdir(skill(home));
  await writeFile(join(skill(home), "SKILL.md"), "installed by the person");
  assert.match(installed(newer, home, ["--force"]), notice);
  assert.equal(await readFile(receipt(home), "utf8"), claim, "an old receipt enrolled a successor");
  for (const name of names) await rm(skill(home, name), { recursive: true });
  assert.doesNotMatch(installed(newer, home), /pending/);
  await assertDescribesDisk(home, "0.21.0");
}

async function testUnverifiedReceiptIsPreserved(older, newer) {
  const home = await enrolledHome("unverified", older);
  const path = receipt(home);
  const valid = await readFile(path, "utf8");
  const foreign = join(home, "foreign.json");
  await writeFile(foreign, valid, { mode: 0o600 });
  const cases = {
    malformed: () => writeFile(path, "{", { mode: 0o600 }),
    "other target": () => writeFile(path, JSON.stringify({ ...JSON.parse(valid), target: ".claude/skills/delegate-upgrade" }), { mode: 0o600 }),
    "readable by others": async () => { await writeFile(path, valid); await chmod(path, 0o644); },
    symlink: () => symlink(foreign, path),
    directory: () => mkdir(path),
  };
  for (const [name, arrange] of Object.entries(cases)) {
    await rm(path, { force: true, recursive: true });
    await arrange();
    const before = await lstat(path, { bigint: true });
    assert.match(installed(newer, home, ["--force"]), notice, name);
    const after = await lstat(path, { bigint: true });
    assert.deepEqual([after.ino, after.mode, after.mtimeNs], [before.ino, before.mode, before.mtimeNs], name);
  }
  assert.equal(await readFile(foreign, "utf8"), valid);
}

async function testInterruptionKeepsOldClaim(older, newer) {
  const preload = join(root, "exit-before-receipt.mjs");
  await writeFile(preload, [
    'import fs from "node:fs/promises";',
    'import { syncBuiltinESMExports } from "node:module";',
    "const rename = fs.rename;",
    "fs.rename = async (from, to) => {",
    '  if (to.endsWith("delegate-upgrade.json")) process.exit(9);',
    "  return rename(from, to);",
    "};",
    "syncBuiltinESMExports();",
    "",
  ].join("\n"));
  const home = await enrolledHome("interrupted", older);
  const claim = await readFile(receipt(home), "utf8");
  assert.equal(install(newer, home, ["--force"], ["--import", preload]).status, 9);
  assert.match(await readFile(join(skill(home), "SKILL.md"), "utf8"), /Documents of release 0\.21\.0/);
  assert.equal(await readFile(receipt(home), "utf8"), claim);
  const repeated = installed(newer, home);
  assert.match(repeated, /already installed/);
  assert.doesNotMatch(repeated, /pending/);
  await assertDescribesDisk(home, "0.21.0");

  const first = join(root, "interrupted-first");
  await mkdir(first);
  assert.equal(install(newer, first, [], ["--import", preload]).status, 9);
  assert.match(installed(newer, first), unregistered);
  await assert.rejects(lstat(receipt(first)), { code: "ENOENT" });
}

async function testConcurrentUpgradeKeepsItsReceipt(newer) {
  const home = await enrolledHome("concurrent", newer);
  const preload = join(root, "commit-during-install.mjs");
  await writeFile(preload, [
    'import fs from "node:fs/promises";',
    'import { syncBuiltinESMExports } from "node:module";',
    "const open = fs.open;",
    "fs.open = async (path, ...options) => {",
    '  if (path.includes("delegate-upgrade.json.")) await fs.writeFile(path.replace(/\\.[^.]+\\.stage$/, ""), "upgraded");',
    "  return open(path, ...options);",
    "};",
    "syncBuiltinESMExports();",
    "",
  ].join("\n"));
  const result = install(newer, home, [], ["--import", preload]);
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, notice);
  assert.equal(await readFile(receipt(home), "utf8"), "upgraded");
}

try {
  const older = await makeRelease(root, "0.20.0", { retired: ["references/retired.md", "retired/deep/notes.md"] });
  const newer = await makeRelease(root, "0.21.0");
  const checkout = await makeRelease(root, "0.21.0", { published: false });
  await testReplacementRenewsReceipt(older, newer);
  await testEmptiedDirectoryRenewsReceipt(older, newer);
  await testUnregisteredSkillStaysUnregistered(older, newer);
  await testRetiredFiles(older, newer);
  await testOnlyClaimedDocumentsAreRead(older, newer);
  await testRespelledFilesGetTheNewSpelling(older);
  await testInterruptedRemovalGoesOn(older, newer);
  await testCheckoutKeepsReceipt(older, checkout);
  await testSuccessor(older, newer);
  await testUnverifiedReceiptIsPreserved(older, newer);
  await testInterruptionKeepsOldClaim(older, newer);
  await testConcurrentUpgradeKeepsItsReceipt(newer);
  console.log("Global skill receipts describe installed files and keep unverified claims.");
} finally {
  await cleanup(root, "registration");
}
