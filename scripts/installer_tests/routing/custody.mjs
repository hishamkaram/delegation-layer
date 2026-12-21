import assert from "node:assert/strict";
import { mkdir, open, readFile, readdir, rename, writeFile } from "node:fs/promises";
import { basename, join } from "node:path";
import { applyRouting } from "../../installer/routing/store.mjs";

export async function testStageCustody(root) {
  const retained = [];
  for (const phase of ["exclusive-open", "after-rename"]) {
    const directory = join(root, phase);
    await mkdir(directory);
    const path = join(directory, "settings.json");
    const plan = { path, before: null, after: '{"updated":true}', mode: 0o600 };
    const other = "independently created file";
    let occupied;
    const attempt = applyRouting([plan], {
      open: async (name, ...args) => {
        if (phase === "exclusive-open" && name.startsWith(path + ".delegation-layer-stage-")) {
          await writeFile(name, other, { flag: "wx" });
          occupied = name;
        }
        return open(name, ...args);
      },
      rename: async (source, target) => {
        await rename(source, target);
        await writeFile(source, other, { flag: "wx" });
        occupied = source;
      },
    });
    if (phase === "exclusive-open") {
      await assert.rejects(attempt, (error) => error.cause?.code === "EEXIST");
      await assert.rejects(readFile(path), { code: "ENOENT" });
    } else {
      await attempt;
      assert.equal(await readFile(path, "utf8"), plan.after);
    }
    assert.ok(occupied);
    const names = await readdir(directory);
    assert.ok(!names.includes("settings.json.delegation-layer.lock"));
    if (names.includes(basename(occupied))) {
      assert.equal(await readFile(occupied, "utf8"), other);
      retained.push(phase);
    }
  }
  assert.deepEqual(retained, ["exclusive-open", "after-rename"]);
}
