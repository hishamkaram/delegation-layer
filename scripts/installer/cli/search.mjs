import { readlink } from "node:fs/promises";
import { basename, delimiter, dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { existingPath } from "../filesystem.mjs";
import { entryRole } from "./roles.mjs";

export async function delegateOnPath(path, cwd) {
  for (const entry of path.split(delimiter).filter(Boolean)) {
    const candidate = resolve(cwd, entry, entryRole);
    // An existing but broken PATH entry must not authorize another installation.
    try {
      const info = await existingPath(candidate);
      if (!info) continue;
      // npm exec prepends its own temporary .bin to PATH. That symlink
      // disappears with the npm cache and cannot be the user's setup target.
      if (info.isSymbolicLink() && basename(dirname(candidate)) === ".bin"
        && resolve(dirname(candidate), await readlink(candidate)) === fileURLToPath(new URL("./launch.mjs", import.meta.url))) continue;
      return candidate;
    } catch (error) {
      if (error && typeof error === "object" && "code" in error && ["ENOTDIR", "EACCES"].includes(error.code)) continue;
      throw error;
    }
  }
  return null;
}
