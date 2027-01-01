// Installed hook commands are matched by this exact spelling, so it cannot change.
export function shellQuote(value) {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

// One word for a person to paste into zsh, bash or fish. fish reads \ inside
// single quotes and the others do not, so quotes and backslashes stay outside.
export function shellWord(value) {
  return /^[A-Za-z0-9_./:-]+$/.test(value) ? value : `'${value.replace(/['\\]/g, (character) => `'\\${character}'`)}'`;
}
