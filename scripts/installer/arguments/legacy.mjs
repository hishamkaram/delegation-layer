import { isAbsolute } from "node:path";
import { normalizeAbsolute } from "../paths.mjs";
import { error, requiredValue } from "./value.mjs";

export function parseLegacyArguments(argumentsList) {
  let target;
  let force = false;

  for (let index = 0; index < argumentsList.length; index += 1) {
    const argument = argumentsList[index];
    if (argument === "--force") {
      force = true;
      continue;
    }
    if (argument === "--target") {
      target = requiredValue(argumentsList, index);
      if (!target) return error("--target requires a value");
      index += 1;
      continue;
    }
    if (argument === "--help" || argument === "-h") {
      return { kind: "help" };
    }
    return error(`unknown argument ${argument}`);
  }

  if (!target) return error("--target is required");
  if (!isAbsolute(target)) return error("--target must be an absolute path");
  return { kind: "options", options: { force, target: normalizeAbsolute(target) } };
}
