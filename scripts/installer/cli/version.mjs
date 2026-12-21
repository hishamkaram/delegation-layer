import { readFile } from "node:fs/promises";
import { join } from "node:path";

export async function packageVersion(packageRoot) {
  const metadata = JSON.parse(await readFile(join(packageRoot, "package.json"), "utf8"));
  if (metadata.name !== "delegation-layer" || typeof metadata.version !== "string"
    || !/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?(?:\+[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?$/.test(metadata.version)) {
    throw new Error("Invalid delegation-layer package identity/version; cannot select an exact CLI release");
  }
  return metadata.version;
}
