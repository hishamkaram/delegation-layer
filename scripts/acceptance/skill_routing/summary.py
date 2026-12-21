"""Validate retained attempts and judgments before summarizing the selected suite."""

from pathlib import Path
import scripts.acceptance.skill_routing.upgrade as upgrade_fixture
import scripts.acceptance.skill_routing.candidate_context as candidate_context
from scripts.acceptance.skill_routing.firstfetch import receipt as fetch_receipt
from scripts.acceptance.skill_routing import transcript as run_evidence
import scripts.acceptance.skill_routing.plugin_startup as plugin_startup
from scripts.acceptance.skill_routing.artifacts import _routing_artifact_digest
from scripts.acceptance.skill_routing.diagnosis import DIAGNOSIS_DISABLED_FEATURES
from scripts.acceptance.skill_routing.discovery import require_composite_discovery
from scripts.acceptance.skill_routing.installations import candidate_digests
from scripts.acceptance.skill_routing.records import digest
from scripts.acceptance.skill_routing.records import read_json
from scripts.acceptance.skill_routing.source import REPO
from scripts.acceptance.skill_routing import source as routing_source


def summarize(*, output, cases, repetitions, harness, mode="live", model=None, budget=180,
              routing_context=False, delegate_bin=None, prepared_context=False,
              plugin_first_fetch=False, plugin_startup_profile=None, plugin_startup_state="either"):
    rows = []
    for case in cases:
        for repetition in range(1, repetitions + 1):
            run = output / f"{case['name']}-{repetition}"
            row = {"case": case["name"], "repetition": repetition, "status": "not_run"}
            if (run / "receipt.json").exists():
                receipt = read_json(run / "receipt.json")
                if (receipt.get("harness") != harness or receipt.get("case") != case
                        or receipt.get("repetition") != repetition
                        or receipt.get("mode") != mode or receipt.get("model_requested") != model
                        or receipt.get("routing_context", False) != routing_context
                        or receipt.get("prepared_context", False) != prepared_context
                        or receipt.get("plugin_first_fetch", False) != plugin_first_fetch
                        or receipt.get("plugin_startup_profile") != (
                            str(plugin_startup_profile) if plugin_startup_profile is not None else None)
                        or receipt.get("plugin_startup_state", "either") != plugin_startup_state
                        or receipt.get("fixture_scenario") != (case.get("fixture_scenario") if mode == "routing" else None)
                        or receipt.get("team_scenario") != case.get("team_scenario")
                        or (delegate_bin is not None
                            and receipt.get("delegate_executable") != str(Path(delegate_bin).resolve()))
                        or receipt.get("candidate") != candidate_digests()
                        or receipt.get("budget_seconds") != budget):
                    raise ValueError(f"receipt selection mismatch: {run}")
                row["status"] = receipt["status"]
                judgment_path = run / "judgment.json"
                if judgment_path.exists():
                    judgment = read_json(judgment_path)
                    # A human/root reviewer must inspect actual tool calls, not model prose.
                    if (judgment.get("receipt_sha256") != digest(run / "receipt.json")
                            or judgment.get("status") not in ("passed", "failed", "blocked")
                            or not isinstance(judgment.get("evidence"), str)
                            or not judgment["evidence"].strip()):
                        raise ValueError(f"invalid or stale judgment: {judgment_path}")
                    for name in ("stdout.txt", "stderr.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json",
                                 "fixture/agent-calls.jsonl", "fixture/calls.jsonl",
                                 "fixture/routing-events.jsonl", "fixture/routing-state.json",
                                 "fixture/upgrade-events.jsonl", "fixture/upgrade-state.json"):
                        expected = receipt.get(name + "_sha256")
                        if expected is not None and _routing_artifact_digest(run, name) != expected:
                            raise ValueError(f"changed transcript: {run / name}")
                    if receipt["status"] in ("failed", "blocked") and judgment["status"] == "passed":
                        raise ValueError(f"unsuccessful capture cannot pass: {run}")
                    if judgment["status"] == "passed":
                        require_composite_discovery(run, case)
                    if prepared_context and judgment["status"] == "passed":
                        controls = receipt.get("prepared_controls")
                        if not isinstance(controls, dict):
                            raise ValueError(f"prepared candidate context was not verified: {run}")
                        require_read = case.get("external") is True or case.get("require_candidate_read") is True
                        if plugin_first_fetch:
                            fetch = receipt.get("plugin_fetch")
                            if (not isinstance(fetch, dict) or not isinstance(fetch.get("archive"), dict)
                                    or not isinstance(fetch.get("url"), str)
                                    or any(not isinstance(receipt.get(name + "_sha256"), str)
                                           for name in ("stdout.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json"))):
                                raise ValueError(f"first-fetch candidate evidence is unavailable: {run}")
                            verified_fetch = plugin_startup.verify_fetch(
                                run / "plugin-fetch.jsonl", fetch["url"], fetch["archive"])
                            observation = fetch_receipt.replay_first_fetch(
                                controls, run / "stdout.txt", source_skill=routing_source.SKILL / "SKILL.md",
                                fetch=verified_fetch, inventory=run / "prepared-plugin-inventory/stdout.txt",
                                require_read=require_read, expected_state=plugin_startup_state,
                                snapshot=run / "plugin-first-fetch.json")
                            if observation["startup_state"] != "loaded":
                                raise ValueError(f"unloaded plugin cannot establish routing readiness: {run}")
                        else:
                            observation = run_evidence.verify_run(
                                harness, controls, run / "stdout.txt", source_skill=routing_source.SKILL / "SKILL.md",
                                require_read=require_read)
                        if observation != receipt.get("prepared_observation"):
                            raise ValueError(f"prepared candidate observation changed: {run}")
                        for capture, field in (("prepared-native-context", "context_sha256"),
                                               ("prepared-discovery-context", "discovery_sha256"),
                                               ("prepared-plugin-bootstrap", "bootstrap_stdout_sha256")):
                            if field in controls and controls[field] != digest(run / capture / "stdout.txt"):
                                raise ValueError(f"prepared candidate control evidence changed: {run}")
                        if harness == "codex":
                            if controls.get("visible_skill_comparison") != "baseline-with-target-replaced":
                                raise ValueError(f"native baseline skill preservation was not verified: {run}")
                            candidate_context.verify_visible_skill_selection(
                                read_json(run / "prepared-discovery-context/stdout.txt"),
                                read_json(run / "prepared-native-context/stdout.txt"), Path(controls["candidate_skill"]))
                    if "paired_case_id" in case and judgment["status"] == "passed":
                        controls = receipt.get("diagnosis_controls")
                        if (not isinstance(controls, dict)
                                or controls.get("network_and_ipc_connections") != "denied"
                                or controls.get("routing_delivery") != "inline-isolated"
                                or controls.get("legacy_notify") != "disabled"
                                or controls.get("disabled_features") != list(DIAGNOSIS_DISABLED_FEATURES)
                                or controls.get("routing_rule_sha256") != digest(routing_source.SKILL / "references/routing-rule.json")
                                or controls.get("proof_sha256") != digest(run / "diagnosis-sandbox/stdout.txt")
                                or controls.get("context_sha256") != digest(run / "diagnosis-context/stdout.txt")):
                            raise ValueError(f"diagnosis isolation was not verified: {run}")
                    if (mode == "routing" and case["external"] and case.get("provider") != "unavailable"
                            and case.get("native_alternative_for") != harness
                            and judgment["status"] == "passed"
                            and "fixture/calls.jsonl_sha256" not in receipt):
                        raise ValueError(f"routing fixture was not observed: {run}")
                    if (mode == "routing" and case.get("fixture_scenario")
                            and judgment["status"] == "passed"
                            and ("fixture/routing-events.jsonl_sha256" not in receipt
                                 or "fixture/routing-state.json_sha256" not in receipt)):
                        raise ValueError(f"synthetic routing evidence was not observed: {run}")
                    if "upgrade_scenario" in case and judgment["status"] == "passed":
                        controls = receipt.get("upgrade_controls")
                        expected = {name: candidate_digests(REPO / "skills" / name) for name in upgrade_fixture.SKILLS}
                        if (receipt.get("upgrade_candidate") != expected or not isinstance(controls, dict)
                                or controls.get("network_and_ipc_connections") != "denied"
                                or controls.get("outside_and_absolute_shell_writes") != "denied"
                                or controls.get("network_proof_sha256") != digest(run / "diagnosis-sandbox/stdout.txt")
                                or controls.get("write_proof_sha256") != digest(run / "upgrade-write-sandbox/stdout.txt")
                                or controls.get("context_sha256") != digest(run / "upgrade-context/stdout.txt")
                                or "fixture/upgrade-state.json_sha256" not in receipt):
                            raise ValueError(f"upgrade containment/fixture evidence was not verified: {run}")
                    row["status"] = judgment["status"]
            rows.append(row)
    status = "failed" if any(r["status"] == "failed" for r in rows) else (
        "passed" if rows and all(r["status"] == "passed" for r in rows) else "blocked")
    return {"status": status, "harness": harness, "mode": mode, "model_requested": model,
            "candidate": candidate_digests(), "attempts": rows}
