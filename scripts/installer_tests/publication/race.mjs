import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { entrypoint } from "../fixture/package.mjs";
import { run, script } from "./process.mjs";
import { makeArchive } from "./archive.mjs";

export async function releaseFixture(root, version) {
  const originalPath = process.env.PATH ?? "/usr/bin:/bin";
  const { archiveName, archive, checksums } = await makeArchive(root, version);

  async function scenario(name, raceKind) {
    const directory = join(root, name);
    const home = join(directory, "home");
    const bin = join(directory, "bin");
    const shim = join(directory, "shim");
    await Promise.all([home, bin, shim].map((path) => mkdir(path, { recursive: true })));
    const target = join(bin, "pueue");
    const foreign = join(directory, "foreign-target");
    await writeFile(foreign, "foreign symlink target");
    await script(join(shim, "curl"), `#!${process.execPath}
const fs = require('node:fs');
const args = process.argv.slice(2);
const destination = args[args.indexOf('-o') + 1];
const url = args[args.length - 1];
const base = ${JSON.stringify(`https://github.com/hishamkaram/delegation-layer/releases/download/v${version}/`)};
if (url === base + ${JSON.stringify(archiveName)}) {
 const kind = ${JSON.stringify(raceKind)};
 if (kind === 'file') fs.writeFileSync(${JSON.stringify(target)}, 'foreign role');
 if (kind === 'symlink') fs.symlinkSync(${JSON.stringify(foreign)}, ${JSON.stringify(target)});
 if (kind === 'directory') { fs.mkdirSync(${JSON.stringify(target)}); fs.writeFileSync(${JSON.stringify(join(target, "keep"))}, 'foreign directory'); }
 fs.copyFileSync(${JSON.stringify(archive)}, destination);
} else if (url === base + 'checksums.txt') fs.copyFileSync(${JSON.stringify(checksums)}, destination);
else { process.stderr.write('Unexpected release request'); process.exitCode = 1; }
`);
    const env = {
      ...process.env, HOME: home, DELEGATION_LAYER_HOME: home,
      DELEGATION_LAYER_INSTALL_DIR: bin, DELEGATION_LAYER_VERSION: "v0.0.0",
      PATH: `${shim}:${originalPath}`, CLAUDE_CONFIG_DIR: "", CODEX_HOME: "",
    };
    const result = run(process.execPath, [entrypoint, "setup", "--install-dir", bin, "--harness", "universal", "--routing", "skill-only", "--yes"], { cwd: directory, env });
    return { directory, home, bin, target, foreign, env, result };
  }

  return scenario;
}
