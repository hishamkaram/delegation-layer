import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { runSetupDoctor } from "./subject.mjs";
import { executable } from "./doctor.mjs";

export async function testOverflow(fixture) {
  const overflow = await fixture("overflow");
  const marker = join(overflow.directory, "natural-exit");
  await executable(join(overflow.bin, "delegate"), `const fs = require('node:fs'); const chunk = Buffer.alloc(65536, 120); for (let i=0;i<24;i++) { fs.writeSync(1, chunk); fs.writeSync(2, chunk); } fs.writeFileSync(${JSON.stringify(marker)}, 'closed');`);
  await assert.rejects(runSetupDoctor({ executable: join(overflow.bin, "delegate"), providerArguments: [], environment: process.env }), /exceeded the 1 MiB limit/);
  assert.equal(await readFile(marker, "utf8"), "closed", "overflow must drain both streams to natural child completion");
}
