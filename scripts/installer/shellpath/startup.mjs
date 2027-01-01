import { access } from "node:fs/promises";
import { join } from "node:path";

// A login bash stops at the first of these that exists, even when it cannot read
// that file. Creating an earlier one would switch off a later one, so a new file
// must be the last.
const loginFiles = [".bash_profile", ".bash_login", ".profile"];

export async function bashLoginFile(home) {
  for (const name of loginFiles) {
    try {
      await access(join(home, name));
      return name;
    } catch (error) {
      // Bash goes on only when there is no file, which includes a link to nothing.
      if (error?.code !== "ENOENT") return name;
    }
  }
  return loginFiles.at(-1);
}
