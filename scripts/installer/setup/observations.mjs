export const doctorRoles = Object.freeze(["delegate", "delegate_run", "pueue", "pueued"]);
export const upgradeGuidance = "Upgrade Delegate using its original installation method to a release supporting doctor schema 1; setup never overwrites an existing CLI.";

function object(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function string(value) {
  return typeof value === "string";
}

function oneOf(value, choices) {
  return choices.includes(value);
}

function issueList(issues) {
  return Array.isArray(issues) && issues.length <= 100
    && issues.every((issue) => object(issue) && string(issue.code) && string(issue.area) && string(issue.next_step));
}

// Scheduler issues never change the doctor exit status, so a successful setup
// can carry them. Older releases do not report a scheduler.
export function doctorIssues(report) {
  return [...report.issues, ...(report.scheduler?.issues ?? [])];
}

export function validateDoctorReport(report, providerArguments) {
  const validRoot = object(report?.root) && string(report.root.path)
    && oneOf(report.root.status, ["not_initialized", "present", "observation_incomplete"]);
  const installation = report?.installation;
  const validInstallation = object(installation) && installation.scope === "installation_bundle"
    && installation.verification === "filesystem_metadata" && installation.compatibility === "not_checked"
    && oneOf(installation.status, ["observed", "blocked", "observation_incomplete"])
    && object(installation.roles) && doctorRoles.every((name) => {
      const role = installation.roles[name];
      return object(role) && string(role.path) && oneOf(role.status, ["available", "missing", "unusable", "observation_incomplete"]);
    });
  const supervisor = report?.supervisor;
  const validSupervisor = object(supervisor) && supervisor.liveness === "not_checked" && supervisor.active_work === "unknown"
    && oneOf(supervisor.binding, ["not_initialized", "binding_absent", "present", "observation_incomplete"]);
  const provider = report?.provider;
  const providerIndex = providerArguments.indexOf("--provider");
  const validProvider = providerIndex < 0 ? provider === undefined : object(provider)
    && provider.id === providerArguments[providerIndex + 1] && string(provider.executable)
    && provider.authentication === "unknown" && provider.verification === "static_preflight"
    && oneOf(provider.status, ["static_ready", "blocked", "observation_incomplete"]);
  const validIssues = issueList(report?.issues)
    && (report.scheduler === undefined || (object(report.scheduler) && issueList(report.scheduler.issues)));
  if (!object(report) || report.schema_version !== 1 || report.command !== "doctor"
    || !validRoot || !validInstallation || !validSupervisor || !validProvider || !validIssues) {
    throw new Error(`Unsupported or malformed doctor report. ${upgradeGuidance}`);
  }
  return report;
}
