// Codex skips new or changed hooks until the person trusts them.
export function needsHookTrust({ name, status }) {
  return name === "codex" && status === "configured";
}
