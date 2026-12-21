import { isAbsolute } from "node:path";
import { normalizeAbsolute } from "../paths.mjs";
import { error } from "../arguments/value.mjs";

export function parseInstallCliArguments(argumentsList, { platform }) {
  let version;
  let installDir;

  for (let index = 0; index < argumentsList.length; index += 1) {
    const argument = argumentsList[index];
    if (argument === "--version") {
      version = argumentsList[index + 1];
      index += 1;
      if (!version) return error("--version requires a value");
      continue;
    }
    if (argument === "--install-dir") {
      installDir = argumentsList[index + 1];
      index += 1;
      if (!installDir) return error("--install-dir requires a value");
      if (!isAbsolute(installDir)) return error("--install-dir must be an absolute path");
      continue;
    }
    if (argument === "--help" || argument === "-h") {
      return { kind: "help" };
    }
    return error(`unknown argument ${argument}`);
  }

  if (platform === "win32") {
    return error("the release installer supports Linux and macOS only");
  }
  return {
    kind: "options",
    options: { installDir: installDir ? normalizeAbsolute(installDir) : undefined, version },
  };
}
