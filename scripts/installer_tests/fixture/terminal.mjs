import { EventEmitter } from "node:events";

export class FakeInput extends EventEmitter {
  constructor(eventSequences = []) {
    super();
    this.isTTY = true;
    this.eventSequences = eventSequences;
    this.rawModes = [];
    this.resumeCount = 0;
    this.pauseCount = 0;
  }

  setRawMode(enabled) { this.rawModes.push(enabled); }
  resume() {
    const events = this.eventSequences[this.resumeCount] ?? [];
    this.resumeCount += 1;
    queueMicrotask(() => events.forEach(([character, key]) => this.emit("keypress", character, key)));
  }
  pause() { this.pauseCount += 1; }
}

export class FakeOutput {
  constructor({ throwAtWrite } = {}) {
    this.isTTY = true;
    this.writes = [];
    this.throwAtWrite = throwAtWrite;
  }

  write(value) {
    this.writes.push(value);
    if (this.writes.length === this.throwAtWrite) throw new Error("render failed");
    return true;
  }
}
