// Files that an earlier release installed and the current release dropped.
import { createHash } from "node:crypto";
import { lstat, readFile, readdir, rename, rmdir, unlink } from "node:fs/promises";
import { dirname, join, sep } from "node:path";
import { claimedContent, isRetiredDirectory } from "./decision.mjs";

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

async function contentHash(path) {
  return createHash("sha256").update(await readFile(path)).digest("hex");
}

async function identity(path) {
  const { dev, ino } = await lstat(path, { bigint: true });
  return `${dev}:${ino}`;
}

// Where case does not count, a file and its directories keep the spelling of an
// earlier release when a new one is written to them.
async function respell(target, files) {
  for (const { name } of await extraEntries(target, files)) {
    const file = files.find((file) => file.toLowerCase() === name.toLowerCase());
    if (!file || await identity(join(target, file)) !== await identity(join(target, name))) continue;
    const old = name.split(sep);
    let parent = target;
    for (const [index, part] of file.split(sep).entries()) {
      if (part !== old[index]) await rename(join(parent, old[index]), join(parent, part));
      parent = join(parent, part);
    }
  }
}

// Returns the entries that stay because the previous receipt does not claim them.
export async function removeRetiredFiles(target, files, previous) {
  await respell(target, files);
  const kept = [];
  // A disk can keep the old spelling, so a name alone never makes an installed file retired.
  const installed = new Set(await Promise.all(files.map((name) => identity(join(target, name)))));
  for (const { name, file, empty } of await extraEntries(target, files)) {
    const path = join(target, name);
    const claimed = file ? claimedContent(previous, name, (await lstat(path)).mode) : undefined;
    if (empty && isRetiredDirectory(previous, name)) {
      await rmdir(path);
    } else if (claimed && !installed.has(await identity(path)) && await contentHash(path) === claimed) {
      await unlink(path);
    } else {
      kept.push(name);
      continue;
    }
    await removeEmptyParents(target, name);
  }
  return kept.sort();
}
