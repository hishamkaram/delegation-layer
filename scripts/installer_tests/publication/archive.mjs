import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { run, script } from "./process.mjs";

const roles = ["delegate", "delegate-run", "pueue", "pueued"];

export async function makeArchive(root, version) {
  const archiveDirectory = join(root, "archive-source");
  await mkdir(archiveDirectory);
  const doctorSource = `#!${process.execPath}
const path = require('node:path');
const directory = path.dirname(process.argv[1]);
const report = {
 schema_version:1,command:'doctor',root:{path:path.join(process.env.HOME,'state'),status:'not_initialized'},
 installation:{scope:'installation_bundle',verification:'filesystem_metadata',compatibility:'not_checked',status:'observed',roles:Object.fromEntries([['delegate','delegate'],['delegate_run','delegate-run'],['pueue','pueue'],['pueued','pueued']].map(([name,role])=>[name,{path:path.join(directory,role),status:'available'}]))},
 supervisor:{binding:'not_initialized',liveness:'not_checked',active_work:'unknown'},issues:[]
};
process.stdout.write(JSON.stringify(report));
`;
  for (const role of roles) await script(join(archiveDirectory, role), role === "delegate" ? doctorSource : "#!/bin/sh\nexit 0\n");
  const os = process.platform === "darwin" ? "Darwin" : "Linux";
  const arch = process.arch === "arm64" ? "arm64" : "amd64";
  const archiveName = `delegation-layer_${version}_${os}_${arch}.tar.gz`;
  const archive = join(root, archiveName);
  const tar = run("tar", ["-czf", archive, "-C", archiveDirectory, ...roles]);
  assert.equal(tar.status, 0, tar.stderr);
  // Distribution-archive integrity only; never hash an executable.
  const digest = createHash("sha256").update(await readFile(archive)).digest("hex");
  const checksums = join(root, "checksums.txt");
  await writeFile(checksums, `${digest}  ${archiveName}\n`);
  return { archiveName, archive, checksums };
}
