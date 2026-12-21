import { readFile } from "node:fs/promises";

export const readJSON = async (path) => JSON.parse(await readFile(path, "utf8"));
