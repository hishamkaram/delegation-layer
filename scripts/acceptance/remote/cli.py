"""Exercise a source-built Delegate pair through a real isolated SSH daemon.

This proves Linux container SSH/lifecycle integration with a finite Pi protocol
fixture. It does not prove a real provider account or native macOS behavior.
"""

from __future__ import annotations

import sys
from pathlib import Path

if __package__ in {None, ""}:
    _ENTRY_ROOT = str(Path(__file__).resolve().parents[3])
    sys.path[:] = [_ENTRY_ROOT, *(value for value in sys.path[1:] if value != _ENTRY_ROOT)]

import argparse
import json
import os
from scripts.acceptance.private_cli.installation import build_candidate_pair
from scripts.acceptance.remote.control import REPOSITORY
from scripts.acceptance.remote.control import checked
from scripts.acceptance.remote.scenarios import run_scenarios
from scripts.acceptance.remote.session import Exercise
from scripts.acceptance.remote.session import IMAGE
from scripts.acceptance.remote.wire import write_json


DOCKER_CONTEXT = Path(__file__).resolve().parent


def main() -> int:
    parser = argparse.ArgumentParser(prog='acceptance-remote', description=__doc__)
    parser.add_argument("--candidate", type=Path, required=True)
    parser.add_argument("--supervisor", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument(
        "--build",
        action="store_true",
        help="build the candidate pair directly from this checkout",
    )
    scenarios = parser.add_mutually_exclusive_group()
    scenarios.add_argument(
        "--ack-only",
        action="store_true",
        help="isolate both after-start acknowledgment-loss scenarios",
    )
    scenarios.add_argument(
        "--expiry-only",
        action="store_true",
        help="isolate the active-provider expiry scenario",
    )
    args = parser.parse_args()
    candidate = args.candidate.resolve()
    environment = dict(os.environ)
    args.output.resolve().parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    exercise = Exercise(
        candidate, args.output.resolve(), args.supervisor.resolve(), environment
    )
    failure = ""
    cleanup_failure = ""
    interrupted = False
    try:
        if args.build:
            candidate.mkdir(mode=0o700, parents=True)
            build_candidate_pair(REPOSITORY, candidate)
        checked(
            ["docker", "build", "-t", IMAGE, str(DOCKER_CONTEXT)],
            environment,
            timeout=300,
        )
        exercise.prepare()
        run_scenarios(exercise, expiry_only=args.expiry_only, ack_only=args.ack_only)
    except KeyboardInterrupt:
        interrupted = True
        failure = "acceptance interrupted"
    except Exception as error:
        failure = str(error)
    finally:
        try:
            exercise.cleanup()
        except KeyboardInterrupt:
            interrupted = True
            cleanup_failure = "cleanup interrupted"
        except Exception as error:
            cleanup_failure = str(error)
    receipt = {
        "scope": "Linux container SSH with finite Pi fixture",
        "candidate": str(candidate),
        "scenarios": exercise.scenarios,
        "observed_task_ids": exercise.tasks,
        "failure": failure,
        "cleanup_failure": cleanup_failure,
        "evidence_failure": "; ".join(exercise.evidence_failures),
        "canonical_closure": exercise.closure_verified,
        "container_removed": exercise.container_removed,
        "remaining_container": (exercise.container or exercise.container_name)
        if not exercise.container_removed
        else "",
        "unverified": ["real provider account", "native macOS", "logind logout policy"],
    }
    receipt_path = args.output.resolve() / "receipt.json"
    args.output.resolve().mkdir(mode=0o700, parents=True, exist_ok=True)
    write_json(receipt_path, receipt)
    print(json.dumps(receipt, sort_keys=True))
    if interrupted:
        return 130
    return 1 if (
        failure or cleanup_failure or exercise.evidence_failures
        or not exercise.closure_verified or not exercise.container_removed
    ) else 0


if __name__ == "__main__":
    raise SystemExit(main())
