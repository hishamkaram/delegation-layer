export function skillConflict(target, cause) {
  return new Error(`skill files already exist; use --force to replace them: ${target}`, { cause });
}
