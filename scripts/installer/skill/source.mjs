import { lstat, readdir } from "node:fs/promises";
import { join } from "node:path";

export async function skillFiles(directory, relative = "") {
  const entries = await readdir(join(directory, relative), { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const child = join(relative, entry.name);
    const path = join(directory, child);
    const stat = await lstat(path);
    if (stat.isSymbolicLink()) {
      throw new Error(`skill source or destination must not contain symlinks: ${path}`);
    }
    if (stat.isDirectory()) {
      files.push(...(await skillFiles(directory, child)));
      continue;
    }
    if (!stat.isFile()) throw new Error(`skill entry must be a regular file: ${path}`);
    files.push(child);
  }
  return files.sort();
}

export async function validateSkillSource(sourceDirectory) {
  const files = await skillFiles(sourceDirectory);
  if (!files.includes("SKILL.md")) {
    throw new Error(`skill package is missing SKILL.md: ${sourceDirectory}`);
  }
  return files;
}
