import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { assertNoSymlinkComponents, existingPath } from "../filesystem.mjs";
import { skillConflict } from "./conflict.mjs";
import { skillFiles } from "./source.mjs";

async function skillTreeMatches(sourceDirectory, target, files) {
  for (const relative of files) {
    const destination = join(target, relative);
    await assertNoSymlinkComponents(destination);
    const stat = await existingPath(destination);
    if (!stat?.isFile() || stat.isSymbolicLink()) return false;
    const [source, existing] = await Promise.all([
      readFile(join(sourceDirectory, relative)),
      readFile(destination),
    ]);
    if (!source.equals(existing)) return false;
  }
  return true;
}

async function skillTreeHasExistingFiles(target, files) {
  for (const relative of files) {
    const destination = join(target, relative);
    await assertNoSymlinkComponents(destination);
    if (await existingPath(destination)) return true;
  }
  return false;
}

export async function inspectSkill({ sourceDirectory, target, force }) {
  await assertNoSymlinkComponents(target);
  const targetStat = await existingPath(target);
  if (targetStat?.isSymbolicLink()) {
    throw new Error(`target directory must not be a symlink: ${target}`);
  }
  if (targetStat && !targetStat.isDirectory()) {
    throw new Error(`target must be a directory: ${target}`);
  }

  const files = await skillFiles(sourceDirectory);
  for (const relative of files) {
    const destination = join(target, relative);
    await assertNoSymlinkComponents(destination);
    const stat = await existingPath(destination);
    if (stat && !stat.isFile()) throw new Error(`existing skill entry is not a regular file: ${destination}`);
  }
  if (!force && (await skillTreeMatches(sourceDirectory, target, files))) {
    return { files, matches: true };
  }
  if (!force && (await skillTreeHasExistingFiles(target, files))) {
    throw skillConflict(target);
  }
  return { files, matches: false };
}
