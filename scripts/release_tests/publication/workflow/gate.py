"""Trusted publication job and proof retention requirements."""

import re

from scripts.release_tests.publication.workflow.steps import workflow_job, PUBLICATION_JOB, PUBLISH_STEP, RECEIPT_STEP, PUBLISH_COMMAND, conditions, job_steps, step_script


# Retired tag-push, rebuild, repack, attestation and post-publication install or behavior work.
RETIRED = ("push:", "tags:", "setup-go", "make ", "goreleaser", "npm pack", "npm publish", "npm install",
           "gh release", "attest", "id-token", "release-consumer.yml", "publish-homebrew-formula.sh",
           "validate_native_release.py", "fetch-pueue-assets.sh", "archive-smoke")


STATUS_OVERRIDE = re.compile(r"\b(?:always|failure|cancelled)\(\)|!\s*success\(\)")


def publication_gate_violations(source: str) -> list[str]:
    """Name every way the one publication effect could run late, conditionally or beside other work.

    Only the receipt upload may run after a failure; it writes no destination.
    """
    violations = []
    jobs = re.findall(r"(?m)^  ([a-z][a-z0-9-]*):\n", "\n" + source.split("\njobs:\n", 1)[1])
    if jobs != [PUBLICATION_JOB]:
        violations.append(f"jobs are not exactly {PUBLICATION_JOB}")
        return violations
    body = workflow_job(source, PUBLICATION_JOB)
    header = body.split("\n    steps:\n", 1)[0]
    if re.search(r"(?m)^    continue-on-error:", header) or any(
            STATUS_OVERRIDE.search(condition) for condition in conditions(header, 4)):
        violations.append("publish: job status override")
    steps = job_steps(body)
    if PUBLISH_STEP not in steps:
        return [*violations, "publish: publication step missing"]
    step = steps[PUBLISH_STEP]
    if step_script(step) != PUBLISH_COMMAND:
        violations.append("publish: publication step is not the trusted CLI")
    if conditions(step, 8) or re.search(r"(?m)^        continue-on-error:", step):
        violations.append("publish: publication step is conditional or tolerates failure")
    names = list(steps)
    if names[names.index(PUBLISH_STEP) + 1:] != [RECEIPT_STEP]:
        violations.append("publish: work follows the publication step")
    for name in names[:names.index(PUBLISH_STEP)]:
        if "run:" in steps[name] or not any(setup in steps[name] for setup in (
                "actions/checkout@", "actions/setup-python@", "actions/setup-node@")):
            violations.append(f"publish: {name} precedes publication but is not setup")
    retired = [token for token in RETIRED if token in source]
    if retired:
        violations.append("retired release work present: " + ",".join(retired))
    return violations
