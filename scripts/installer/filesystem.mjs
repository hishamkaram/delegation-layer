import { lstat } from "node:fs/promises";
import { dirname, resolve } from "node:path";

export async function existingPath(path) {
  try {
    return await lstat(path);
  } catch (error) {
    if (error && typeof error === "object" && "code" in error && error.code === "ENOENT") {
      return null;
    }
    throw error;
  }
}

export async function assertNoSymlinkComponents(path) {
  let current = resolve(path);
  while (true) {
    const stat = await existingPath(current);
    if (stat?.isSymbolicLink()) {
      throw new Error(`skill destination must not contain symlink components: ${current}`);
    }
    const parent = dirname(current);
    if (parent === current) return;
    current = parent;
  }
}
