// A receipt describes the files that this installer wrote to a default global
// location. It is outside the skill tree and names the directory it describes.
import { createHash, randomUUID } from "node:crypto";
import { lstat, mkdir, open, readFile, rename, rm } from "node:fs/promises";
import { basename, dirname, join, relative } from "node:path";
import { packageVersion } from "../cli/version.mjs";
import { assertNoSymlinkComponents, existingPath } from "../filesystem.mjs";
import { harnesses } from "../harness/catalog.mjs";
import { skillFiles } from "../skill/source.mjs";
import { isDocument, receiptOutcome } from "./decision.mjs";
import { removeRetiredFiles } from "./retired.mjs";

function identity(stat) {
  return { device: String(stat.dev), inode: String(stat.ino) };
}

async function inventory(sourceDirectory, target, names) {
  const files = {};
  for (const name of names) {
    const path = join(target, name);
    await assertNoSymlinkComponents(path);
    const stat = await lstat(path, { bigint: true });
    if (!stat.isFile() || stat.nlink !== 1n || stat.uid !== BigInt(process.getuid())) {
      throw new Error("unowned skill file");
    }
    const mode = Number(stat.mode & 0o7777n);
    if (name === "scripts/delegate-routing-context.sh") {
      // Even an interpreted, non-executable-mode callback is metadata only.
      files[name] = { mode, ...identity(stat), changed: String(stat.ctimeNs) };
    } else {
      if (!isDocument(name, mode)) throw new Error("unexpected executable role");
      const data = await readFile(join(sourceDirectory, name));
      if (!data.equals(await readFile(path))) throw new Error(`installed skill file changed: ${name}`);
      files[name] = { mode, sha256: createHash("sha256").update(data).digest("hex") };
    }
  }
  return files;
}

async function readReceipt(path) {
  const stat = await existingPath(path);
  if (!stat) return undefined;
  if (!stat.isFile() || stat.nlink !== 1 || stat.uid !== process.getuid() || (stat.mode & 0o077)) {
    throw new Error("unverified integration receipt");
  }
  return readFile(path, "utf8");
}

// An interruption leaves the previous receipt. Readers ignore the staged name.
// delegate upgrade commits a receipt after its files and only over the one it
// read, so an unchanged receipt here means that its files cannot stay. An upgrade
// that commits between this check and the rename loses its receipt, not its
// files: updates then stay pending until the skill is installed again.
async function replaceReceipt(path, before, receipt) {
  const staged = `${path}.${randomUUID()}.stage`;
  try {
    const file = await open(staged, "wx", 0o600);
    try {
      await file.writeFile(JSON.stringify(receipt));
      await file.sync();
    } finally {
      await file.close();
    }
    if (await readReceipt(path) !== before) throw new Error("the receipt changed during installation");
    await rename(staged, path);
  } finally {
    await rm(staged, { force: true });
  }
}

export async function registerGlobalSkill({ sourceDirectory, target }, { home, fresh, force }, report) {
  const packageRoot = dirname(dirname(sourceDirectory));
  const name = basename(sourceDirectory);
  if (!harnesses.some(({ globalPath }) => join(home, ...globalPath, name) === target)) return;
  const item = relative(home, target);
  const directory = join(home, ".local/share/delegation-layer/integrations");
  const path = join(directory, item.replaceAll("/", "--") + ".json");
  try {
    // Raw source checkouts and old packages lack the candidate release binding.
    const checksums = await existingPath(join(packageRoot, "release/checksums.txt"));
    if (!checksums?.isFile()) return;
    const source = JSON.parse(await readFile(join(packageRoot, "package.json"), "utf8")).repository?.url;
    if (source !== "git+https://github.com/hishamkaram/delegation-layer.git") return;
    const installed = {
      schema: 1, scope: "global", source, target: item, version: await packageVersion(packageRoot),
      ...identity(await lstat(target, { bigint: true })),
    };
    const before = await readReceipt(path);
    const previous = before === undefined ? undefined : JSON.parse(before);
    const outcome = receiptOutcome(previous, installed, { fresh, force });
    if (outcome === "unregistered") {
      report(`${name} is not updated automatically. To register it, move ${target} away and install it without --force.`);
      return;
    }
    if (outcome === "review") throw new Error("integration receipt describes another installation");
    await assertNoSymlinkComponents(directory);
    await mkdir(directory, { recursive: true, mode: 0o700 });
    const root = await lstat(directory);
    if (!root.isDirectory() || root.uid !== process.getuid() || (root.mode & 0o077)) {
      throw new Error("integration receipts must be private");
    }
    const names = await skillFiles(sourceDirectory);
    const kept = await removeRetiredFiles(target, names, previous);
    await replaceReceipt(path, before, { ...installed, files: await inventory(sourceDirectory, target, names) });
    if (kept.length) {
      report(`Automatic updates pending for ${name}: the release does not contain ${kept.join(", ")}. Review and move them out of ${target}.`);
    }
  } catch (cause) {
    const detail = cause instanceof Error ? cause.message : "unknown filesystem failure";
    report(`Automatic updates pending for ${name}: ${detail}. Review the global skill and its update receipt: ${path}. To register it again, move both away and install without --force.`);
  }
}
