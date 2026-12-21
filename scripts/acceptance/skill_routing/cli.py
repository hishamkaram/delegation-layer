#!/usr/bin/env python3
"""Capture natural-prompt skill selection. Transcripts require evidence-backed review.

Ordinary routing keeps the normal profile and competing integrations. Diagnosis
handoffs instead use invocation-local isolation to bound paid work. Only
disposable workspaces receive the candidate skill; no user setup is edited.
Opt-in prepared contexts also control the native Codex shell for this fixture.
"""

import sys
from pathlib import Path

if __package__ in {None, ""}:
    _ENTRY_ROOT = str(Path(__file__).resolve().parents[3])
    sys.path[:] = [_ENTRY_ROOT, *(value for value in sys.path[1:] if value != _ENTRY_ROOT)]

import argparse
import json
import scripts.acceptance.skill_routing.upgrade as upgrade_fixture
from scripts.acceptance.skill_routing.attempt import run_case
from scripts.acceptance.skill_routing.pairs import paired_scenarios
from scripts.acceptance.skill_routing.records import read_json
from scripts.acceptance.skill_routing.source import CASES
from scripts.acceptance.skill_routing.source import REPO
from scripts.acceptance.skill_routing.summary import summarize


def main():
    parser = argparse.ArgumentParser(prog='acceptance-skill-routing', description=__doc__)
    parser.add_argument("--harness", choices=("codex", "claude", "hermes"), required=True)
    parser.add_argument("--model")
    parser.add_argument("--suite", choices=("delegation", "upgrade"), default="delegation")
    parser.add_argument("--delegate-bin", type=Path, default=REPO / "bin/delegate")
    parser.add_argument("--routing-context", action="store_true",
                        help="exercise candidate context hooks; Codex trust is vetted only for this invocation")
    parser.add_argument("--prepared-context", action="store_true",
                        help="use a fixture-controlled candidate context; require native identity/read evidence")
    parser.add_argument("--plugin-first-fetch", action="store_true",
                        help="Claude only: fetch the candidate archive from an owned loopback fixture")
    parser.add_argument("--plugin-startup-profile", type=Path,
                        help="existing dedicated Claude test profile; authentication remains operator-owned")
    parser.add_argument("--plugin-startup-state", choices=("loaded", "not-loaded", "either"), default="either",
                        help="expected observed state; not-loaded never establishes routing readiness")
    parser.add_argument("--mode", choices=("routing", "live"), default="routing")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--split", choices=("development", "validation", "all"), default="all")
    parser.add_argument("--case", action="append", default=[])
    parser.add_argument("--repetitions", type=int, default=3)
    parser.add_argument("--summarize", action="store_true")
    parser.add_argument("--budget-seconds", type=int, default=180)
    args = parser.parse_args()
    if args.routing_context and args.harness == "hermes":
        parser.error("Hermes currently supports skill-only acceptance")
    if args.prepared_context and (not args.routing_context or args.harness == "hermes" or args.suite != "delegation"):
        parser.error("prepared context requires delegation-suite Claude/Codex with --routing-context")
    if args.plugin_first_fetch:
        if args.harness != "claude" or not args.prepared_context or args.plugin_startup_profile is None:
            parser.error("first-fetch requires prepared Claude and --plugin-startup-profile")
    elif args.plugin_startup_profile is not None or args.plugin_startup_state != "either":
        parser.error("plugin startup controls require --plugin-first-fetch")
    if args.suite == "upgrade" and (args.harness != "codex" or args.mode != "routing" or args.routing_context):
        parser.error("upgrade suite requires Codex routing without context hooks; other harness containment is unverified")
    suite = upgrade_fixture.cases() if args.suite == "upgrade" else read_json(CASES)["cases"]
    paired_scenarios(suite)
    names = {c["name"] for c in suite}
    if args.repetitions < 1 or args.budget_seconds < 1 or set(args.case) - names:
        parser.error("positive repetitions and known case names are required")
    cases = [c for c in suite if (args.split == "all" or c["split"] == args.split)
             and (not args.case or c["name"] in args.case)]
    if args.mode != "routing":
        if args.case and any("team_scenario" in case for case in cases):
            parser.error("Team discovery cases require --mode routing")
        cases = [case for case in cases if "team_scenario" not in case]
    if args.prepared_context:
        if args.case and any("paired_case_id" in case for case in cases):
            parser.error("prepared context does not apply to paired diagnosis cases")
        cases = [case for case in cases if "paired_case_id" not in case]
    if args.harness != "codex" or args.mode != "routing" or not args.routing_context:
        if args.case and any("paired_case_id" in case for case in cases):
            parser.error("paired diagnosis requires Codex routing with candidate context")
        cases = [case for case in cases if "paired_case_id" not in case]
    if not cases:
        parser.error("selection contains no cases")
    output = args.output.resolve()
    if args.summarize:
        report = summarize(output=output, cases=cases, repetitions=args.repetitions, harness=args.harness,
            mode=args.mode, model=args.model, budget=args.budget_seconds, routing_context=args.routing_context,
            delegate_bin=args.delegate_bin, prepared_context=args.prepared_context,
            plugin_first_fetch=args.plugin_first_fetch, plugin_startup_profile=args.plugin_startup_profile,
            plugin_startup_state=args.plugin_startup_state)
        print(json.dumps(report, indent=2))
        return {"passed": 0, "failed": 1, "blocked": 2}[report["status"]]
    output.mkdir(parents=True, exist_ok=False, mode=0o700)
    for case in cases:
        for repetition in range(1, args.repetitions + 1):
            receipt = run_case(output=output, harness=args.harness, model=args.model, case=case, repetition=repetition,
                mode=args.mode, budget=args.budget_seconds, routing_context=args.routing_context,
                delegate_bin=args.delegate_bin, prepared_context=args.prepared_context,
                plugin_first_fetch=args.plugin_first_fetch, plugin_startup_profile=args.plugin_startup_profile,
                plugin_startup_state=args.plugin_startup_state)
            if receipt.get("reason") == "supervisor_cleanup_unproven":
                return 1
    # Executing a harness is not proof of routing success.
    return 2


if __name__ == "__main__":
    sys.exit(main())
