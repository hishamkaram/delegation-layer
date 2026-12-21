export function renderPicker({ error, index, multiple, options, selectedValues, title }, output) {
  const selected = new Set(selectedValues);
  const lines = [title, ""];
  options.forEach((option, optionIndex) => {
    const current = optionIndex === index;
    const marker = multiple ? (selected.has(option.value) ? "[x]" : "[ ]") : "";
    const cursor = current ? "❯" : " ";
    const color = current ? "\u001b[36m" : "";
    const reset = current ? "\u001b[0m" : "";
    lines.push(`${color}${cursor} ${marker ? `${marker} ` : ""}${option.label}${reset}`);
    if (option.description) lines.push(`      ${option.description}`);
  });
  lines.push("");
  lines.push(multiple
    ? "↑↓ move  Space select  Enter continue  a all  n none  q cancel"
    : "↑↓ move  Enter select  q cancel");
  if (error) lines.push(`\u001b[31m${error}\u001b[0m`);
  output.write(`\u001b[2J\u001b[H${lines.join("\n")}\n`);
}
