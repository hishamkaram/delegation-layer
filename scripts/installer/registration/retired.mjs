// Files that an earlier release installed and the current release dropped.
import { createHash } from "node:crypto";
import { lstat, readFile, readdir, rmdir, unlink } from "node:fs/promises";
import { dirname, join } from "node:path";
import { isRetired, isRetiredDirectory } from "./decision.mjs";

// Every source directory holds a file, so an empty directory is an extra entry.
async function extraEntries(target, files, relative = "") {
  const entries = await readdir(join(target, relative), { withFileTypes: true });
  if (relative && !entries.length) return [{ name: relative, empty: true }];
  const extras = [];
  for (const entry of entries) {
    const name = join(relative, entry.name);
    if (entry.isDirectory()) extras.push(...await extraEntries(target, files, name));
    else if (!files.includes(name)) extras.push({ name, file: entry.isFile() });
  }
  return extras;
}

async function removeEmptyParents(target, name) {
  for (let parent = dirname(name); parent !== "."; parent = dirname(parent)) {
    if ((await readdir(join(target, parent))).length) return;
    await rmdir(join(target, parent));
  }
}

async function identity(path) {
  const { dev, ino } = await lstat(path, { bigint: true });
  return `${dev}:${ino}`;
}

// Returns the entries that stay because the previous receipt does not claim them.
export async function removeRetiredFiles(target, files, previous) {
  const kept = [];
  // Where case does not count, a file can carry the spelling of an earlier release.
  const installed = new Set(await Promise.all(files.map((name) => identity(join(target, name)))));
  for (const { name, file, empty } of await extraEntries(target, files)) {
    const path = join(target, name);
    const sha256 = file ? createHash("sha256").update(await readFile(path)).digest("hex") : undefined;
    if (empty && isRetiredDirectory(previous, name)) {
      await rmdir(path);
    } else if (isRetired(previous, name, sha256) && !installed.has(await identity(path))) {
      await unlink(path);
    } else {
      kept.push(name);
      continue;
    }
    await removeEmptyParents(target, name);
  }
  return kept.sort();
}
