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

// A dropped file is the installer's to remove only while the receipt describes
// its content. sha256 is undefined for anything that is not a regular file.
export function isRetired(previous, name, sha256) {
  return sha256 !== undefined && previous?.files?.[name]?.sha256 === sha256;
}

// An empty directory is the installer's to remove if the receipt has files in it.
export function isRetiredDirectory(previous, name) {
  return Object.keys(previous?.files ?? {}).some((file) => file.startsWith(`${name}/`));
}
