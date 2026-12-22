import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { run, script } from "./process.mjs";

const roles = ["delegate", "delegate-run", "pueue", "pueued"];

export async function makeArchive(root, version) {
  const archiveDirectory = join(root, "archive-source");
  await mkdir(archiveDirectory);
  const os = process.platform === "darwin" ? "Darwin" : "Linux";
  const arch = process.arch === "arm64" ? "arm64" : "amd64";
  const archiveName = `delegation-layer_${version}_${os}_${arch}.tar.gz`;
  const doctorSource = `#!${process.execPath}
const path = require('node:path');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const directory = path.dirname(process.argv[1]);
function selectRelease(bin) {
 const installed = path.join(path.dirname(bin), 'selected');
 fs.mkdirSync(installed,{recursive:true});
 fs.writeFileSync(path.join(installed,'delegate'), '#!'+process.execPath+'\\nprocess.stdout.write(JSON.stringify(process.argv.slice(2))); process.exitCode=Number(process.env.EXIT_CODE||0);\\n',{mode:0o755});
 if(!fs.existsSync(bin)) fs.symlinkSync(installed,bin);
}
if (process.argv[2] === '--npm-bootstrap') {
 const [bin,source,node,archive,sha,separator,...args]=process.argv.slice(3);
 assert.equal(bin,path.join(process.env.HOME,'.local/share/delegation-layer/installations/npm/bin'));
 assert.equal(source,process.env.EXPECT_LAUNCHER);
 assert.equal(node,process.execPath);
 assert.equal(archive,path.join(directory,${JSON.stringify(archiveName)}));
 assert.equal(require('node:crypto').createHash('sha256').update(fs.readFileSync(archive)).digest('hex'),sha);
 assert.equal(separator,'--');
 assert.equal(process.cwd(),process.env.EXPECT_CWD);
 process.stdout.write(JSON.stringify(args));
 if(process.env.BOOT_INPUT) {
  assert.equal(fs.readFileSync(0,'utf8'),process.env.BOOT_INPUT);
  if(args[0]==='version') process.exit(0);
  process.stderr.write('bootstrap refusal');
  process.exit(41);
 }
 selectRelease(bin);
 process.exit(0);
}
if (process.argv[2] === 'upgrade') {
 const digest = require('node:crypto').createHash('sha256');
 const [archive, sha, bin, channel] = ['--archive','--archive-sha256','--install-dir','--channel'].map(
  key => process.argv[process.argv.indexOf(key) + 1]);
 assert.equal(path.dirname(archive), directory);
 assert.equal(path.basename(archive), ${JSON.stringify(archiveName)});
 assert.equal(digest.update(fs.readFileSync(archive)).digest('hex'), sha);
 if (process.env.FAIL_ACTIVATION) process.exit(43);
 if (channel === 'shell') {
  assert.equal(bin, process.env.DELEGATION_LAYER_INSTALL_DIR);
  fs.writeFileSync(path.join(bin,'pueue'), '#!/bin/sh\\nexit 0\\n');
  fs.writeFileSync(path.join(process.env.HOME,'activated'), sha);
 } else {
  assert.equal(channel,'npm');
  assert.equal(bin,path.join(process.env.HOME,'.local/share/delegation-layer/installations/npm/bin'));
  const source = process.argv[process.argv.indexOf('--source') + 1];
  assert.equal(source,process.env.EXPECT_LAUNCHER);
  assert.equal(process.argv[process.argv.indexOf('--node') + 1],process.execPath);
  const options = process.argv.slice(process.argv.indexOf('--channel') + 2, process.argv.indexOf('--source'));
  assert.deepEqual(options,JSON.parse(process.env.EXPECT_OPTIONS || '[]'));
  selectRelease(bin);
 }
 process.exit(0);
}
const report = {
 schema_version:1,command:'doctor',root:{path:path.join(process.env.HOME,'state'),status:'not_initialized'},
 installation:{scope:'installation_bundle',verification:'filesystem_metadata',compatibility:'not_checked',status:'observed',roles:Object.fromEntries([['delegate','delegate'],['delegate_run','delegate-run'],['pueue','pueue'],['pueued','pueued']].map(([name,role])=>[name,{path:path.join(directory,role),status:'available'}]))},
 supervisor:{binding:'not_initialized',liveness:'not_checked',active_work:'unknown'},issues:[]
};
process.stdout.write(JSON.stringify(report));
`;
  for (const role of roles) await script(join(archiveDirectory, role), role === "delegate" ? doctorSource : "#!/bin/sh\nexit 0\n");
  const archive = join(root, archiveName);
  const tar = run("tar", ["-czf", archive, "-C", archiveDirectory, ...roles]);
  assert.equal(tar.status, 0, tar.stderr);
  // Distribution-archive integrity only; never hash an executable.
  const digest = createHash("sha256").update(await readFile(archive)).digest("hex");
  const checksums = join(root, "checksums.txt");
  await writeFile(checksums, `${digest}  ${archiveName}\n`);
  return { archiveName, archive, checksums };
}
