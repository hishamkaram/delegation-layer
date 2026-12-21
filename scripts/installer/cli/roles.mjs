export const entryRole = "delegate";
const dependencies = ["delegate-run", "pueue", "pueued"];
export const bundleRoles = Object.freeze([entryRole, ...dependencies]);
// Publish the entry point last, after all three companion binaries.
export const publicationOrder = Object.freeze([...dependencies, entryRole]);
