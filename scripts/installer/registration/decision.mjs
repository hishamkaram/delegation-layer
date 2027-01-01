// Decides who may set the update receipt of a global skill after its files were
// installed. A receipt belongs to the directory it names, never to a successor.
const registration = Object.freeze(["schema", "scope", "source", "target"]);
const directory = Object.freeze(["device", "inode"]);

const matches = (previous, installed, fields) => fields.every((field) => previous?.[field] === installed[field]);

// previous is undefined when no receipt exists. "review" keeps the receipt:
// its old claim no longer matches the files, so updates stay pending.
export function receiptOutcome(previous, installed, { fresh, force }) {
  const enrolls = fresh && !force;
  if (previous === undefined) return enrolls ? "write" : "unregistered";
  if (!matches(previous, installed, registration)) return "review";
  return enrolls || matches(previous, installed, directory) ? "write" : "review";
}

// Only documents are read. Anything else in a skill can be a program.
export function isDocument(name, mode) {
  return !(mode & 0o111) && /\.(?:md|json)$/.test(name);
}

// A dropped document is the installer's to remove only while it has the content
// that the receipt claims for it. A callback has no such claim, so it stays.
export function claimedContent(previous, name, mode) {
  return isDocument(name, mode) ? previous?.files?.[name]?.sha256 : undefined;
}

// An empty directory is the installer's to remove if the receipt has files in it.
export function isRetiredDirectory(previous, name) {
  return Object.keys(previous?.files ?? {}).some((file) => file.startsWith(`${name}/`));
}
