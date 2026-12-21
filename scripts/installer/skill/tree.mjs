import { constants, copyFile, mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import { assertNoSymlinkComponents, existingPath } from "../filesystem.mjs";
import { skillConflict } from "./conflict.mjs";

export async function copySkillTree(sourceDirectory, target, files, force) {
  for (const relative of files) {
    const destination = join(target, relative);
    await assertNoSymlinkComponents(destination);
    await mkdir(dirname(destination), { recursive: true });
    const stat = await existingPath(destination);
    if (stat?.isSymbolicLink()) {
      throw new Error(`existing skill file must not be a symlink: ${destination}`);
    }
    if (stat && !stat.isFile()) {
      throw new Error(`existing skill entry is not a regular file: ${destination}`);
    }
    if (stat && !force) throw skillConflict(target);
    try {
      await copyFile(join(sourceDirectory, relative), destination, force ? 0 : constants.COPYFILE_EXCL);
    } catch (error) {
      if (!force && error && typeof error === "object" && "code" in error && error.code === "EEXIST") {
        throw skillConflict(target, error);
      }
      throw error;
    }
  }
}
