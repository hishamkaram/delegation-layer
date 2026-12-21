import { upgradeGuidance, validateDoctorReport } from "./observations.mjs";

export class DoctorRequestRejectedError extends Error {
  constructor() {
    super("Doctor command/request rejected; check the provider options, or upgrade Delegate using its original installation method if doctor is unsupported. No skill or routing writes were started.");
  }
}

export function doctorOutcome(result, providerArguments) {
  if (result.code === 2 && !result.signal && result.text.trim() === "") {
    // An invalid request and an older CLI can have the same exit/empty-output
    // shape. Do not guess which occurred or echo unrestricted native stderr.
    throw new DoctorRequestRejectedError();
  }
  let report;
  try {
    report = JSON.parse(result.text);
  } catch {
    throw new Error(`Selected Delegate did not return doctor JSON. ${upgradeGuidance}`);
  }
  validateDoctorReport(report, providerArguments);
  return { ...result, report };
}
