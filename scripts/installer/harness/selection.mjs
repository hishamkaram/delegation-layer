export function defaultHarnessNames(detections) {
  const detected = detections
    .filter(({ harness, reasons }) => harness.name !== "universal" && reasons.length > 0)
    .map(({ harness }) => harness.name);
  return detected.length > 0 ? detected : ["universal"];
}

export function resolveInstallSelection({ force, harnessNames, scope, routing, cwd, home, detections }) {
  return {
    routing: routing ?? "skill-only",
    cwd,
    force,
    harnessNames: harnessNames ?? defaultHarnessNames(detections),
    home,
    scope: scope ?? "global",
  };
}
