export function error(message) {
  return { kind: "error", message };
}

export function requiredValue(argumentsList, index) {
  const value = argumentsList[index + 1];
  return value && !value.startsWith("--") ? value : null;
}
