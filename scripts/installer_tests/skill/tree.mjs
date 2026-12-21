import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import { repositoryRoot } from "../fixture/paths.mjs";

const sourceDirectory = join(repositoryRoot, "skills", "agent-integration");

export async function assertInstalled(target) {
  async function files(directory, relative = "") {
    const entries = await readdir(join(directory, relative), { withFileTypes: true });
    const result = [];
    for (const entry of entries) {
      const child = join(relative, entry.name);
      if (entry.isDirectory()) {
        result.push(...(await files(directory, child)));
      } else {
        result.push(child);
      }
    }
    return result.sort();
  }

  const sourceFiles = await files(sourceDirectory);
  const installedFiles = await files(target);
  assert.deepEqual(installedFiles, sourceFiles);
  for (const relative of sourceFiles) {
    const installed = await readFile(join(target, relative));
    const source = await readFile(join(sourceDirectory, relative));
    assert.deepEqual(installed, source, relative);
  }
}
