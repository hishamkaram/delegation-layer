import { emitKeypressEvents } from "node:readline";
import { createPickerState, transitionPicker } from "./state.mjs";
import { pickerAction } from "./keys.mjs";
import { renderPicker } from "./render.mjs";

export function pickOptions({ initialValues = [], multiple = false, options, title, input, output }) {
  if (!input.isTTY || !output.isTTY || typeof input.setRawMode !== "function") return null;

  return new Promise((resolve, reject) => {
    let state = createPickerState({ initialValues, multiple });
    let settled = false;

    const cleanup = () => {
      const failures = [];
      try { input.off("keypress", onKeypress); } catch (error) { failures.push(error); }
      try { input.setRawMode(false); } catch (error) { failures.push(error); }
      try { input.pause(); } catch (error) { failures.push(error); }
      try { output.write("\u001b[?25h\u001b[0m"); } catch (error) { failures.push(error); }
      if (failures.length) {
        const details = failures.map((failure) => failure instanceof Error ? failure.message : String(failure));
        throw new Error(`terminal cleanup failed: ${details.join("; ")}`);
      }
    };

    const finish = (value) => {
      if (settled) return;
      settled = true;
      try {
        cleanup();
        resolve(value);
      } catch (error) {
        reject(error);
      }
    };

    const fail = (error) => {
      if (settled) return;
      settled = true;
      try {
        cleanup();
      } catch (cleanupError) {
        const reason = error instanceof Error ? error.message : String(error);
        const cleanupReason = cleanupError instanceof Error ? cleanupError.message : String(cleanupError);
        reject(new Error(`${reason}; ${cleanupReason}`));
        return;
      }
      reject(error);
    };

    const draw = () => renderPicker({ ...state, options, title }, output);
    const onKeypress = (character, key = {}) => {
      try {
        const action = pickerAction(character, key, multiple);
        if (!action) return;

        const result = transitionPicker(state, action, options.map((option) => option.value));
        state = result.state;
        if (result.done) {
          finish(result.value);
        } else {
          draw();
        }
      } catch (error) {
        fail(error);
      }
    };

    try {
      emitKeypressEvents(input);
      input.setRawMode(true);
      input.resume();
      input.on("keypress", onKeypress);
      output.write("\u001b[?25l");
      draw();
    } catch (error) {
      fail(error);
    }
  });
}
