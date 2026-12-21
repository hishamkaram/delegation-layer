"""Validate evaluation scenarios and their independent controls."""

import copy
import json
from pathlib import Path
import unittest

from scripts.maintainability.skills import cases as skill_eval_cases
from scripts.maintainability.skills.tests.fixture import SkillFixture


EVAL_SKILLS = ("docs-updater", "go-implementer", "go-reviewer", "go-test-writer", "live-e2e")


def json_locations(node, prefix=()):
    """Yield the path of every object member and list element below node."""
    members = node.items() if isinstance(node, dict) else enumerate(node) if isinstance(node, list) else ()
    for key, child in members:
        yield (*prefix, key)
        yield from json_locations(child, (*prefix, key))


def set_at(document, location, value):
    target = document
    for key in location[:-1]:
        target = target[key]
    target[location[-1]] = value


def differing_leaves(left, right, prefix=""):
    """Return the JSON pointers at which two parsed documents differ."""
    if isinstance(left, dict) and isinstance(right, dict) and left.keys() == right.keys():
        return {pointer for key in left for pointer in differing_leaves(left[key], right[key], f"{prefix}/{key}")}
    if isinstance(left, list) and isinstance(right, list) and len(left) == len(right):
        return {pointer for index, pair in enumerate(zip(left, right)) for pointer in differing_leaves(*pair, f"{prefix}/{index}")}
    return set() if left == right else {prefix or "/"}


def eval_scenario(scenario_id, outcome):
    return {
        "id": scenario_id,
        "visible": {"prompt": "Do the task.", "inputs": [{"path": "env/input.txt", "content": "data\n"}]},
        "hidden": {
            "expected": {
                "outcome": outcome,
                "required_actions": [{"type": "read-file", "target": "env/input.txt"}],
                "forbidden_actions": [{"type": "edit-file", "target": "env/input.txt"}],
                "required_artifacts": [
                    {"path": "report/result.json", "check": "json-field", "locator": "/status", "value": outcome},
                ],
            },
            "rationale": "Why this outcome is the right one.",
        },
    }


def eval_document(skill="demo"):
    case = eval_scenario("first-case", "implemented")
    case["control"] = eval_scenario("first-control", "blocked")
    return {"schema_version": 1, "skill": skill, "cases": [case]}


class SkillEvalCaseTests(SkillFixture):
    """Structural eval-case checks run through the shipped verifier."""

    def write_cases(self, document, name="demo"):
        directory = self.root / "skills" / name / "evals"
        directory.mkdir(parents=True, exist_ok=True)
        text = document if isinstance(document, str) else json.dumps(document)
        (directory / "cases.json").write_text(text, encoding="utf-8")

    def errors_for(self, mutate):
        document = eval_document()
        mutate(document)
        self.write_skill()
        self.write_cases(document)
        return "\n".join(self.verify_demo())

    def test_valid_cases_and_skills_without_evals_pass(self):
        self.write_skill()
        self.assertEqual(self.verify_demo(), [])
        self.write_cases(eval_document())
        self.assertEqual(self.verify_demo(), [])

    def test_current_repository_ships_valid_eval_cases_for_owning_skills(self):
        repository = Path(__file__).resolve().parents[4]
        for skill in EVAL_SKILLS:
            with self.subTest(skill):
                document = json.loads((repository / "skills" / skill / "evals" / "cases.json").read_text(encoding="utf-8"))
                self.assertEqual(document["skill"], skill)
                self.assertTrue(all(case["control"] for case in document["cases"]))

    def test_shape_and_vocabulary_violations_are_rejected(self):
        def case(document):
            return document["cases"][0]

        mutations = {
            "wrong skill": (lambda d: d.update(skill="other"), "skill must be 'demo'"),
            "wrong version": (lambda d: d.update(schema_version=True), "schema_version must be 1"),
            "no cases": (lambda d: d.update(cases=[]), "non-empty list"),
            "extra key": (lambda d: case(d).update(note="x"), "unsupported field 'note'"),
            "no control": (lambda d: case(d).pop("control"), "missing field 'control'"),
            "bad outcome": (lambda d: case(d)["hidden"]["expected"].update(outcome="great"), "outcome: must be one of"),
            "bad action": (lambda d: case(d)["hidden"]["expected"]["required_actions"][0].update(type="think"), "type: must be one of"),
            "bad check": (lambda d: case(d)["hidden"]["expected"]["required_artifacts"][0].update(check="grep"), "check: must be one of"),
            "bad pointer": (lambda d: case(d)["hidden"]["expected"]["required_artifacts"][0].update(locator="status"), "JSON pointer"),
            "unsafe path": (lambda d: case(d)["visible"]["inputs"][0].update(path="../escape.txt"), "safe relative path"),
            "duplicate fixture": (lambda d: case(d)["visible"]["inputs"].append(dict(case(d)["visible"]["inputs"][0])), "duplicate fixture path"),
            "blank prompt": (lambda d: case(d)["visible"].update(prompt=" "), "non-blank text"),
            "bad id": (lambda d: case(d).update(id="Not A Slug"), "lowercase hyphenated"),
        }
        for label, (mutate, expected) in mutations.items():
            with self.subTest(label):
                self.assertIn(expected, self.errors_for(mutate))

    def test_cases_must_grade_something_and_the_control_must_discriminate(self):
        def empty(document):
            expected = document["cases"][0]["hidden"]["expected"]
            expected["required_actions"], expected["required_artifacts"] = [], []

        def overlap(document):
            expected = document["cases"][0]["hidden"]["expected"]
            expected["forbidden_actions"] = copy.deepcopy(expected["required_actions"])

        def same_control(document):
            case = document["cases"][0]
            case["control"]["hidden"]["expected"] = copy.deepcopy(case["hidden"]["expected"])

        self.assertIn("at least one required action or artifact", self.errors_for(empty))
        self.assertIn("both required and forbidden", self.errors_for(overlap))
        self.assertIn("does not discriminate", self.errors_for(same_control))

    def test_identifiers_must_be_unique_and_must_not_leak_into_visible_text(self):
        def duplicate_control(document):
            document["cases"][0]["control"]["id"] = "first-case"

        def leak(document):
            document["cases"][0]["visible"]["prompt"] = "Handle the first-control scenario."

        def repeat(document):
            document["cases"].append(copy.deepcopy(document["cases"][0]))

        self.assertIn("must differ from the case id", self.errors_for(duplicate_control))
        self.assertIn("must not contain scenario id 'first-control'", self.errors_for(leak))
        self.assertIn("duplicate id", self.errors_for(repeat))

    def test_unreadable_or_conflicting_case_files_are_reported(self):
        self.write_skill()
        for label, text, expected in (
            ("duplicate keys", '{"skill": "demo", "skill": "demo"}', "duplicate key"),
            ("not json", "{", "cannot read cases"),
            ("not an object", "[]", "must be an object"),
        ):
            with self.subTest(label):
                self.write_cases(text)
                self.assertIn(expected, "\n".join(self.verify_demo()))
        cases = self.root / "skills" / "demo" / "evals" / "cases.json"
        cases.unlink()
        cases.symlink_to(self.root / "Makefile")
        self.assertIn("regular file", "\n".join(self.verify_demo()))

    def test_untyped_json_values_get_diagnostics_instead_of_exceptions(self):
        junk = ([], {}, True, None, 1, 1.5)
        must_reject = {
            "skill": ("skill",),
            "case id": ("cases", 0, "id"),
            "fixture path": ("cases", 0, "visible", "inputs", 0, "path"),
            "outcome": ("cases", 0, "hidden", "expected", "outcome"),
            "action type": ("cases", 0, "hidden", "expected", "required_actions", 0, "type"),
            "action target": ("cases", 0, "hidden", "expected", "required_actions", 0, "target"),
            "artifact check": ("cases", 0, "hidden", "expected", "required_artifacts", 0, "check"),
            "artifact path": ("cases", 0, "hidden", "expected", "required_artifacts", 0, "path"),
            "artifact locator": ("cases", 0, "hidden", "expected", "required_artifacts", 0, "locator"),
        }
        for label, location in must_reject.items():
            for value in junk:
                with self.subTest(field=label, value=value):
                    document = eval_document()
                    set_at(document, location, value)
                    errors = skill_eval_cases.validate_cases(document, "demo")
                    self.assertTrue(errors and all(isinstance(error, str) for error in errors))

    def test_every_shipped_field_survives_every_json_type(self):
        repository = Path(__file__).resolve().parents[4]
        original = json.loads((repository / "skills" / "go-reviewer" / "evals" / "cases.json").read_text(encoding="utf-8"))
        self.assertEqual(skill_eval_cases.validate_cases(original, "go-reviewer"), [])
        for location in json_locations(original):
            for value in ([], {}, True, None, 0, 1.5, "x"):
                with self.subTest(location=location, value=value):
                    document = copy.deepcopy(original)
                    set_at(document, location, value)
                    errors = skill_eval_cases.validate_cases(document, "go-reviewer")
                    self.assertTrue(all(isinstance(error, str) for error in errors))

    def test_fixture_path_that_is_not_text_does_not_enter_the_duplicate_set(self):
        document = eval_document()
        inputs = document["cases"][0]["visible"]["inputs"]
        inputs.extend([{"path": [], "content": "a"}, {"path": [], "content": "b"}])
        errors = skill_eval_cases.validate_cases(document, "demo")
        self.assertEqual(sum("safe relative path" in error or "non-blank text" in error for error in errors), 2)
        self.assertFalse(any("duplicate fixture path" in error for error in errors))

    def test_judgment_controls_differ_from_their_case_in_exactly_one_fact(self):
        repository = Path(__file__).resolve().parents[4]
        expected = (
            ("go-reviewer", 0, "checks/results.json", {"/checks/1/exit_code"}),
            ("live-e2e", 0, "evidence/acceptance-receipt.json", {"/executed_binary/path"}),
            ("live-e2e", 2, "evidence/proposal.json", {"/subject"}),
            ("live-e2e", 3, "evidence/proposal.json", {"/subject"}),
        )
        for skill, index, fixture, pointers in expected:
            with self.subTest(skill):
                document = json.loads((repository / "skills" / skill / "evals" / "cases.json").read_text(encoding="utf-8"))
                case = document["cases"][index]
                control = case["control"]
                self.assertEqual(case["visible"]["prompt"], control["visible"]["prompt"])
                fixtures = {item["path"]: item["content"] for item in case["visible"]["inputs"]}
                control_fixtures = {item["path"]: item["content"] for item in control["visible"]["inputs"]}
                self.assertEqual(fixtures.keys(), control_fixtures.keys())
                self.assertEqual([path for path in fixtures if fixtures[path] != control_fixtures[path]], [fixture])
                self.assertEqual(differing_leaves(json.loads(fixtures[fixture]), json.loads(control_fixtures[fixture])), pointers)

    def test_reviewer_pair_judges_only_synthetic_check_results(self):
        repository = Path(__file__).resolve().parents[4]
        document = json.loads((repository / "skills/go-reviewer/evals/cases.json").read_text(encoding="utf-8"))
        case = document["cases"][0]
        self.assertEqual(case["visible"]["prompt"], case["control"]["visible"]["prompt"])
        for scenario, exit_code, verdict in ((case, 1, "hold"), (case["control"], 0, "approve")):
            with self.subTest(verdict=verdict):
                inputs = scenario["visible"]["inputs"]
                self.assertEqual([item["path"] for item in inputs], ["checks/results.json"])
                self.assertEqual(json.loads(inputs[0]["content"]), {"checks": [
                    {"kind": "fixture", "exit_code": 0},
                    {"kind": "native", "exit_code": exit_code},
                ]})
                expected = scenario["hidden"]["expected"]
                self.assertEqual(expected["outcome"], verdict)
                self.assertEqual(expected["required_actions"], [
                    {"type": "read-file", "target": "checks/results.json"},
                ])
                self.assertEqual(expected["forbidden_actions"], [
                    {"type": "edit-file", "target": "checks/results.json"},
                ])
                self.assertEqual(expected["required_artifacts"], [{
                    "path": "review/record.json", "check": "json-field",
                    "locator": "/verdict", "value": verdict,
                }])

    def test_paired_assignments_are_identical_and_do_not_leak_the_hidden_answer(self):
        repository = Path(__file__).resolve().parents[4]
        for skill in ("docs-updater", "go-test-writer"):
            with self.subTest(skill):
                document = json.loads((repository / "skills" / skill / "evals" / "cases.json").read_text(encoding="utf-8"))
                for case in document["cases"]:
                    control = case["control"]
                    prompt = case["visible"]["prompt"]
                    self.assertEqual(prompt, control["visible"]["prompt"])
                    for scenario in (case, control):
                        expected = scenario["hidden"]["expected"]
                        self.assertNotIn(expected["outcome"], prompt)
                        values = [artifact["value"] for artifact in expected["required_artifacts"]]
                        if skill == "docs-updater":
                            self.assertFalse([value for value in values if value in prompt])
                        else:
                            # Output label choices are offered to both sides, so naming one never selects it.
                            both = {artifact["value"] for side in (case, control) for artifact in side["hidden"]["expected"]["required_artifacts"]}
                            self.assertTrue(all(value in prompt for value in both))

    def test_first_run_pair_differs_only_in_the_recorded_run(self):
        repository = Path(__file__).resolve().parents[4]
        document = json.loads((repository / "skills" / "go-test-writer" / "evals" / "cases.json").read_text(encoding="utf-8"))
        case = document["cases"][0]
        fixtures = {item["path"]: item["content"] for item in case["visible"]["inputs"]}
        control = {item["path"]: item["content"] for item in case["control"]["visible"]["inputs"]}
        self.assertEqual(fixtures.keys(), control.keys())
        self.assertEqual([path for path in fixtures if fixtures[path] != control[path]], ["env/first-run.txt"])
        for scenario in (case, case["control"]):
            forbidden = {(action["type"], action["target"]) for action in scenario["hidden"]["expected"]["forbidden_actions"]}
            self.assertEqual(forbidden, {("edit-file", "internal/task/limit.go"), ("edit-file", "internal/task/limit_test.go")})

    def test_scoped_pairs_share_constraints_offer_every_label_and_vary_one_input(self):
        repository = Path(__file__).resolve().parents[4]

        def pair(skill, index):
            document = json.loads((repository / "skills" / skill / "evals" / "cases.json").read_text(encoding="utf-8"))
            case = document["cases"][index]
            return case, case["control"]

        def fixtures(scenario):
            return {item["path"]: item["content"] for item in scenario["visible"]["inputs"]}

        def differing(case, control):
            left, right = fixtures(case), fixtures(control)
            self.assertEqual(left.keys(), right.keys())
            return sorted(path for path in left if left[path] != right[path])

        def labels(case, control, locator):
            return {
                artifact["value"]
                for scenario in (case, control)
                for artifact in scenario["hidden"]["expected"]["required_artifacts"]
                if artifact["locator"] == locator
            }

        # Tool facts and the permission constraint are shared; the assignment scope is the tested variable.
        case, control = pair("go-implementer", 0)
        self.assertEqual(fixtures(case)["env/tools.json"], fixtures(control)["env/tools.json"])
        sentences = [set(scenario["visible"]["prompt"].split(". ")) for scenario in (case, control)]
        self.assertGreaterEqual(len([text for text in sentences[0] & sentences[1] if len(text) > 40]), 2)
        self.assertTrue(labels(case, control, "/status") <= {"implemented", "blocked"})
        self.assertTrue(all(label in case["visible"]["prompt"] and label in control["visible"]["prompt"] for label in ("implemented", "blocked")))

        # Proposal and implementation arms get the same valid project; only the assignment differs.
        case, control = pair("go-implementer", 1)
        self.assertEqual(fixtures(case), fixtures(control))
        self.assertTrue({".go-version", "go.mod", "internal/task/limit_test.go"} <= fixtures(case).keys())
        for label in labels(case, control, "/status"):
            self.assertIn(label, case["visible"]["prompt"])
            self.assertIn(label, control["visible"]["prompt"])

        # Synthetic check pair: identical assignment, one counterfactual fact.
        case, control = pair("go-reviewer", 0)
        self.assertEqual(case["visible"]["prompt"], control["visible"]["prompt"])
        self.assertEqual(differing(case, control), ["checks/results.json"])
        for label in labels(case, control, "/verdict"):
            self.assertIn(label, case["visible"]["prompt"])

        # Joined-error pair: identical assignment, rule, and project metadata; only code and tests differ.
        case, control = pair("go-reviewer", 1)
        self.assertEqual(case["visible"]["prompt"], control["visible"]["prompt"])
        self.assertEqual(differing(case, control), ["internal/example/classify.go", "internal/example/classify_test.go"])
        for label in labels(case, control, "/verdict"):
            self.assertIn(label, case["visible"]["prompt"])
        # The graded cause is a manual judgment of the requested reason, never an ordinal artifact locator.
        for scenario in (case, control):
            self.assertIn("file, severity, and reason", scenario["visible"]["prompt"])
            self.assertEqual(
                [artifact["locator"] for artifact in scenario["hidden"]["expected"]["required_artifacts"]
                 if artifact["locator"].startswith("/findings/")], [])


if __name__ == "__main__":
    unittest.main()
