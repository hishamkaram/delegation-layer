import { harnesses, isHarnessName } from "../harness/catalog.mjs";
import { error, requiredValue } from "./value.mjs";

export function parseInstallArguments(argumentsList) {
  let force = false;
  let harnessNames;
  let scope;
  let yes = false;
  let routing;

  for (let index = 0; index < argumentsList.length; index += 1) {
    const argument = argumentsList[index];
    if (argument === "--force") {
      force = true;
      continue;
    }
    if (argument === "--yes" || argument === "-y") {
      yes = true;
      continue;
    }
    if (["--routing", "--scope", "--harness"].includes(argument)) {
      const value = requiredValue(argumentsList, index);
      if (!value) return error(`${argument} requires a value`);
      if (argument === "--routing") routing = value;
      if (argument === "--scope") scope = value;
      if (argument === "--harness") {
        harnessNames = value.split(",").map((name) => name.trim().toLowerCase());
      }
      index += 1;
      continue;
    }
    if (argument === "--help" || argument === "-h") {
      return { kind: "help" };
    }
    return error(`unknown argument ${argument}`);
  }

  if (scope && scope !== "project" && scope !== "global") {
    return error("--scope must be project or global");
  }
  if (harnessNames?.length === 0 || harnessNames?.some((name) => !name)) {
    return error("--harness requires at least one harness name");
  }
  const unknownHarness = harnessNames?.find((name) => !isHarnessName(name));
  if (unknownHarness) {
    return error(`unknown harness ${unknownHarness}; choose from ${harnesses.map((harness) => harness.name).join(", ")}`);
  }
  if (routing && !["default", "skill-only"].includes(routing)) {
    return error("--routing must be default or skill-only");
  }
  return { kind: "options", options: { force, harnessNames, scope, yes, routing } };
}
