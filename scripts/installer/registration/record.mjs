// A receipt enrolls only newly created default global installations. It is
// outside the skill tree, so an uninstalled skill cannot enroll its successor.
import { createHash } from "node:crypto";
import { lstat, mkdir, open, readFile } from "node:fs/promises";
import { basename, dirname, join, relative } from "node:path";
import { packageVersion } from "../cli/version.mjs";
import { assertNoSymlinkComponents, existingPath } from "../filesystem.mjs";
import { harnesses } from "../harness/catalog.mjs";
import { skillFiles } from "../skill/source.mjs";

function identity(stat) {
  return { device: String(stat.dev), inode: String(stat.ino) };
}

async function inventory(sourceDirectory, target) {
  const files = {};
  for (const name of await skillFiles(sourceDirectory)) {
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
      if ((mode & 0o111) || !/\.(?:md|json)$/.test(name)) throw new Error("unexpected executable role");
      const data = await readFile(join(sourceDirectory, name));
      files[name] = { mode, sha256: createHash("sha256").update(data).digest("hex") };
    }
  }
  return files;
}

export async function registerGlobalSkill({ sourceDirectory, target }, home, report) {
  const packageRoot = dirname(dirname(sourceDirectory));
  const name = basename(sourceDirectory);
  if (!harnesses.some(({ globalPath }) => join(home, ...globalPath, name) === target)) return;
  try {
    // Raw source checkouts and old packages lack the candidate release binding.
    const checksums = await existingPath(join(packageRoot, "release/checksums.txt"));
    if (!checksums?.isFile()) return;
    const source = JSON.parse(await readFile(join(packageRoot, "package.json"), "utf8")).repository?.url;
    if (source !== "git+https://github.com/hishamkaram/delegation-layer.git") return;
    const item = relative(home, target);
    const directory = join(home, ".local/share/delegation-layer/integrations");
    await assertNoSymlinkComponents(directory);
    await mkdir(directory, { recursive: true, mode: 0o700 });
    const root = await lstat(directory);
    if (!root.isDirectory() || root.uid !== process.getuid() || (root.mode & 0o077)) {
      throw new Error("integration receipts must be private");
    }
    const receipt = {
      schema: 1, scope: "global", source, target: item, version: await packageVersion(packageRoot),
      ...identity(await lstat(target, { bigint: true })), files: await inventory(sourceDirectory, target),
    };
    const file = await open(join(directory, item.replaceAll("/", "--") + ".json"), "wx", 0o600);
    try {
      await file.writeFile(JSON.stringify(receipt));
      await file.sync();
    } finally {
      await file.close();
    }
  } catch {
    report(`Automatic updates pending for ${name}. Review ownership of the global skill and its update receipt.`);
  }
}
