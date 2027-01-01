import { appendFile, cp, mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { packageRoot } from "../fixture/package.mjs";

// Published packages differ from a checkout by their release checksums.
export async function makeRelease(root, version, { published = true, retired = [] } = {}) {
  const directory = join(root, `package-${version}-${published ? "published" : "checkout"}`);
  for (const path of ["package.json", "skills", "scripts/installer", "scripts/install-agent-integration.mjs"]) {
    await cp(join(packageRoot, path), join(directory, path), { recursive: true });
  }
  const manifest = join(directory, "package.json");
  await writeFile(manifest, JSON.stringify({ ...JSON.parse(await readFile(manifest, "utf8")), version }));
  for (const name of ["agent-integration", "delegate-upgrade"]) {
    await appendFile(join(directory, "skills", name, "SKILL.md"), `\nDocuments of release ${version}.\n`);
  }
  for (const name of retired) {
    const path = join(directory, "skills/delegate-upgrade", name);
    await mkdir(dirname(path), { recursive: true });
    await writeFile(path, `${name} of release ${version}`);
  }
  if (published) {
    await mkdir(join(directory, "release"));
    await writeFile(join(directory, "release/checksums.txt"), "checksums\n");
  }
  return directory;
}
