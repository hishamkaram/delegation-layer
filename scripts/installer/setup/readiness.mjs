import { doctorRoles } from "./observations.mjs";

export function requireSetupReadiness(doctor) {
  if (doctor.code !== 0 || doctor.signal) throw new Error(`Doctor did not complete successfully (${doctor.signal ?? `exit ${doctor.code}`}); skill and routing writes were not started. Upgrade an unsupported CLI using its original installation method.`);
  if (doctor.report.installation.status !== "observed" || doctorRoles.some((name) => doctor.report.installation.roles[name].status !== "available")
    || doctor.report.root.status === "observation_incomplete" || doctor.report.supervisor.binding === "observation_incomplete"
    || (doctor.report.provider && doctor.report.provider.status !== "static_ready")) {
    throw new Error("Doctor exit status conflicts with its required observations; no skill or routing writes were started.");
  }
}
