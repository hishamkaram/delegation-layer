import { doctorIssues, doctorRoles } from "./observations.mjs";

export function printDoctor(report, output) {
  output(`Doctor: root ${report.root.path} (${report.root.status}); installation ${report.installation.status}; compatibility not_checked.`);
  for (const [name, role] of Object.entries(report.installation.roles)) {
    // Only validated role facts are printed; additive provider/native output is not echoed.
    if (doctorRoles.includes(name)) output(`  ${name}: ${role.status} (${role.path})`);
  }
  output(`Supervisor: binding ${report.supervisor.binding}; liveness not_checked; active_work unknown.`);
  if (report.provider) output(`Provider ${report.provider.id}: ${report.provider.status}; authentication unknown.`);
  for (const issue of doctorIssues(report)) output(`  ${issue.area}: ${issue.code}; ${issue.next_step}`);
}
