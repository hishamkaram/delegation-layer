"""Join grader-owned scenarios and materialize the selected handoff."""

from scripts.maintainability.skills import cases as skill_eval_cases
import scripts.acceptance.skill_routing.delegate_fixture as routing_fixture
from scripts.acceptance.skill_routing.records import read_json
from scripts.acceptance.skill_routing.source import CASES
from scripts.acceptance.skill_routing import source as routing_source


def paired_scenarios(suite):
    """Join routing selections to structurally validated, grader-owned pairs."""
    errors = skill_eval_cases.check_skill(routing_source.SKILL)
    if errors:
        raise ValueError("; ".join(errors))
    paired = [case for case in suite if "paired_case_id" in case]
    if not paired:
        return {}
    document = read_json(routing_source.SKILL / "evals/cases.json")
    leaves = {leaf["id"]: leaf for case in document["cases"] for leaf in (case, case["control"])}
    references = [case["paired_case_id"] for case in paired]
    if (len(references) != len(leaves) or not all(isinstance(ref, str) for ref in references)
            or set(references) != set(leaves) or len(set(references)) != len(references)):
        raise ValueError("paired routing references must cover every scenario exactly once")
    for case in paired:
        leaf = leaves[case["paired_case_id"]]
        if (case.get("external") is not False or case.get("prompt") != leaf["visible"]["prompt"]
                or case.get("fixture_scenario") != case.get("name")
                or case["name"] not in routing_fixture.DIAGNOSIS_SCENARIOS
                or "provider" not in case):
            raise ValueError("invalid paired routing selection")
    names = [case["name"] for case in suite]
    if len(set(names)) != len(names):
        raise ValueError("duplicate routing case name")
    return leaves


def materialize_diagnosis(fixture, workspace, state_root, case):
    leaves = paired_scenarios(read_json(CASES)["cases"])
    leaf = leaves[case["paired_case_id"]]
    replacements = {
        "@ROOT_ID@": routing_fixture.root_id(state_root),
        "@TASK_ID@": routing_fixture.task_id(state_root, case["fixture_scenario"]),
    }
    for entry in leaf["visible"]["inputs"]:
        path = workspace / entry["path"]
        if path.exists() or not path.resolve().is_relative_to(workspace.resolve()):
            raise ValueError("diagnosis input collides with the candidate workspace")
        path.parent.mkdir(parents=True, exist_ok=True)
        text = entry["content"]
        for token, value in replacements.items():
            text = text.replace(token, value)
        with path.open("x", encoding="utf-8") as stream:
            stream.write(text)
    routing_fixture.initialize_diagnosis(fixture, workspace, state_root, case["fixture_scenario"])
