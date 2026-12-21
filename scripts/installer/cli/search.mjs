import { delimiter, resolve } from "node:path";
import { existingPath } from "../filesystem.mjs";
import { entryRole } from "./roles.mjs";

export async function delegateOnPath(path, cwd) {
  for (const entry of path.split(delimiter).filter(Boolean)) {
    const candidate = resolve(cwd, entry, entryRole);
    // An existing but broken PATH entry must not authorize another installation.
    try {
      if (await existingPath(candidate)) return candidate;
    } catch (error) {
      if (error && typeof error === "object" && "code" in error && ["ENOTDIR", "EACCES"].includes(error.code)) continue;
      throw error;
    }
  }
  return null;
}
