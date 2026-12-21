"""Require actual Go guard execution inside the normal suite on each host."""

from collections.abc import Iterable
import json
import sys


MODULE = "github.com/hishamkaram/delegation-layer"
MAIN = MODULE + "/internal/app"
BASE = {
    MODULE + "/internal/architecture": (
        "TestDurabilityArchitecture",
        "TestDurabilityArchitectureFixtures",
        "TestDurabilityArchitectureRegistryProblems",
    ),
    MODULE + "/internal/organization": ("TestPackageFamilies", "TestCohesionAndNativeVariants"),
    MODULE + "/cmd/check-organization": ("TestCandidatePlacement",),
}
APP = {
    MAIN: ("TestGoroutineLeakGuard",),
    MAIN + "/testsupport/nativecli": ("TestGoroutineLeakGuard",),
}


def verify(lines: Iterable[str], partition: str = "all") -> None:
    """Require a run, a pass and package completion for each selected guard."""
    if partition not in {"all", "app", "base"}:
        raise ValueError(f"unknown Go suite partition: {partition}")
    required = {"base": BASE, "app": APP, "all": BASE | APP}[partition]
    pending = {(package, test) for package, tests in required.items() for test in tests}
    active: set[tuple[str, str]] = set()
    passed: set[str] = set()
    failed = False
    for line in lines:
        event = json.loads(line)
        if not isinstance(event, dict):
            raise ValueError("invalid go test event")
        action = event.get("Action")
        name = event.get("Test")
        package = event.get("Package")
        if action in {"fail", "build-fail"}:
            failed = True
            print("FAIL", package or event.get("ImportPath"), name or "", file=sys.stderr)
        if action == "build-output" or (action == "output" and (
                not name or event.get("OutputType") in {"error", "error-continue"})):
            sys.stdout.write(event["Output"])
        if package not in required:
            continue
        if not name and action == "pass":
            if package in passed or any(owner == package for owner, _ in pending):
                failed = True
            passed.add(package)
        if name not in required[package]:
            continue
        key = (package, name)
        if action == "run" and key in pending and key not in active:
            active.add(key)
        elif action == "pass" and key in active:
            active.remove(key)
            pending.remove(key)
            print("PASS", package, name)
        elif action in {"run", "pass", "skip"}:
            failed = True
    missing = required.keys() - passed
    if pending or missing or failed:
        raise ValueError(f"Go suite failed or missing guard evidence: {sorted(pending)}, {sorted(missing)}")


if __name__ == "__main__":
    try:
        if len(sys.argv) > 2:
            raise ValueError("expected at most one suite partition")
        verify(sys.stdin, sys.argv[1] if len(sys.argv) == 2 else "all")
    except (OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(str(error))
