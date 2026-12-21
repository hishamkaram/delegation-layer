import assert from "node:assert/strict";
import { createPickerState, transitionPicker } from "../../installer/picker/state.mjs";

export function testPickerState() {
  let state = createPickerState({ initialValues: ["claude"], multiple: true });
  state = transitionPicker(state, "down", ["claude", "codex"]).state;
  state = transitionPicker(state, "toggle", ["claude", "codex"]).state;
  assert.deepEqual(state.selectedValues, ["claude", "codex"]);
  state = transitionPicker(state, "none", ["claude", "codex"]).state;
  const empty = transitionPicker(state, "enter", ["claude", "codex"]);
  assert.equal(empty.done, false);
  assert.match(empty.state.error, /Select at least one harness/);
  const selected = transitionPicker(empty.state, "all", ["claude", "codex"]);
  assert.deepEqual(transitionPicker(selected.state, "enter", ["claude", "codex"]).value, ["claude", "codex"]);

  const single = createPickerState({});
  const wrapped = transitionPicker(single, "up", ["global", "project"]);
  assert.equal(wrapped.state.index, 1);
  assert.equal(transitionPicker(wrapped.state, "enter", ["global", "project"]).value, "project");
}
