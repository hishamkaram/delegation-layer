export function pickerAction(character, key, multiple) {
  if ((key.ctrl && key.name === "c") || key.name === "escape" || key.name === "q") return "cancel";
  if (key.name === "up" || key.name === "k") return "up";
  if (key.name === "down" || key.name === "j") return "down";
  if (multiple && (key.name === "space" || character === " ")) return "toggle";
  if (multiple && key.name === "a") return "all";
  if (multiple && key.name === "n") return "none";
  if (key.name === "return" || key.name === "enter") return "enter";
  return null;
}
