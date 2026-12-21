function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function validateHookConfig(config, path) {
  if (!isObject(config) || (config.hooks !== undefined && !isObject(config.hooks))) {
    throw new Error(`expected a JSON object with an optional hooks object: ${path}`);
  }
  for (const groups of Object.values(config.hooks ?? {})) {
    if (!Array.isArray(groups) || groups.some((group) => !isObject(group)
      || !Array.isArray(group.hooks) || group.hooks.some((hook) => !isObject(hook) || typeof hook.type !== "string"))) {
      throw new Error(`invalid hook configuration; no routing changes written: ${path}`);
    }
  }
}
