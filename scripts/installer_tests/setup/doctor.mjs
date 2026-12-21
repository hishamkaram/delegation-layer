import { chmod, mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";

export function doctorReport(directory, overrides = {}) {
  return {
    schema_version: 1,
    command: "doctor",
    root: { path: join(directory, "state"), status: "not_initialized" },
    installation: {
      scope: "installation_bundle", verification: "filesystem_metadata", compatibility: "not_checked", status: "observed",
      roles: Object.fromEntries([["delegate", "delegate"], ["delegate_run", "delegate-run"], ["pueue", "pueue"], ["pueued", "pueued"]].map(([key, role]) => [key, { path: join(directory, role), status: "available" }])),
    },
    supervisor: { binding: "not_initialized", liveness: "not_checked", active_work: "unknown" },
    issues: [],
    ...overrides,
  };
}

export async function executable(path, source) {
  await mkdir(dirname(path), { recursive: true });
  await writeFile(path, `#!${process.execPath}\n${source}\n`);
  await chmod(path, 0o755);
}

export async function installed(f, { payload = doctorReport(f.bin), code = 0, before = "" } = {}) {
  await executable(join(f.bin, "delegate"), `${before}\nprocess.stdout.write(${JSON.stringify(JSON.stringify(payload))}); process.exitCode = ${code};`);
}
