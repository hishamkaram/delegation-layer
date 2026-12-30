"""Workflow consumers of the content gate."""

from itertools import product
from pathlib import Path
import os
import re
import subprocess
import unittest

from scripts.release_tests.workflow import job_text, steps


class WorkflowSelectionTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(__file__).resolve().parents[3]
        self.workflow = (self.root / ".github/workflows/ci.yml").read_text()

    def test_required_linux_guard_executes_and_refuses_failed_or_invalid_selection(self):
        gate = job_text(self.workflow, "checks-linux")
        self.assertIn("if: ${{ !cancelled() }}", gate.split("    steps:", 1)[0])
        guard = steps(gate)["Require a valid check selection"]
        self.assertIn("SELECTION_RESULT: ${{ needs.changes.result }}", guard)
        self.assertIn("FULL: ${{ needs.changes.outputs.full }}", guard)
        script = "\n".join(line[10:] for line in guard.split("run: |\n", 1)[1].splitlines())
        cases = (("success", "true", 0), ("success", "false", 0), ("success", "", 1),
                 ("success", "invalid", 1), ("failure", "false", 1), ("skipped", "true", 1),
                 ("cancelled", "true", 1), ("", "false", 1))
        for result, full, expected in cases:
            with self.subTest(result=result, full=full):
                observed = subprocess.run(
                    ["bash", "-euo", "pipefail", "-c", script], capture_output=True,
                    env={**os.environ, "SELECTION_RESULT": result, "FULL": full},
                    text=True, check=False, timeout=10)
                self.assertEqual(observed.returncode, expected, observed.stderr)

    def test_only_superseded_pr_runs_share_a_cancellable_workflow_group(self):
        # These expressions are the hosted scheduling contract. The shell matrix
        # above separately proves selection failures cannot turn into a green gate.
        header = self.workflow.split("\njobs:\n", 1)[0]
        self.assertIn("\nconcurrency:\n", header)
        concurrency = header.split("\nconcurrency:\n", 1)[1]
        self.assertEqual(
            concurrency.strip(),
            "group: ${{ github.workflow }}-${{ github.event_name == 'pull_request' "
            "&& format('pr-{0}', github.event.pull_request.number) "
            "|| format('run-{0}', github.run_id) }}\n"
            "  cancel-in-progress: ${{ github.event_name == 'pull_request' }}",
        )
        self.assertEqual(self.workflow.count("\nconcurrency:\n"), 1)
        self.assertNotRegex(self.workflow.split("\njobs:\n", 1)[1], r"(?m)^ +concurrency:")

    def test_light_gate_runs_content_checks_and_full_only_steps_have_conditions(self):
        gate_steps = steps(job_text(self.workflow, "checks-linux"))
        light = gate_steps["Check documentation, skills and diagrams"]
        self.assertIn("needs.changes.outputs.full == 'false'", light)
        self.assertIn("run: make check-docs", light)
        for name in ("Install tools", "Run gate checks", "Install pinned supervisor test binaries",
                     "Build native repair control owner"):
            with self.subTest(step=name):
                self.assertIn("needs.changes.outputs.full == 'true'", gate_steps[name])
        acceptance = job_text(self.workflow, "acceptance-linux")
        header = acceptance.split("    steps:", 1)[0]
        self.assertIn("needs.changes.result == 'success'", header)
        self.assertIn("needs.changes.outputs.full == 'true'", header)
        self.assertNotIn("run: make check-docs", acceptance)

    def test_required_gates_execute_strict_scope_and_child_result_folds(self):
        outcomes = ("success", "failure", "cancelled", "skipped", "", "unexpected")
        for platform in ("linux", "macos"):
            gate = job_text(self.workflow, f"gate-{platform}")
            header = gate.split("    steps:", 1)[0]
            dependencies = f"changes, checks-{platform}, acceptance-{platform}"
            if platform == "macos":
                dependencies += ", app-race-macos"
            self.assertIn(f"needs: [{dependencies}]", header)
            self.assertIn("if: ${{ always() }}", header)
            self.assertIn("timeout-minutes: 5", header)
            self.assertNotIn("actions/checkout", gate)
            fold = steps(gate)["Require all selected native checks"]
            bindings = [("SELECTION_RESULT", "changes.result"), ("FULL", "changes.outputs.full"),
                        ("CHECKS_RESULT", f"checks-{platform}.result"),
                        ("ACCEPTANCE_RESULT", f"acceptance-{platform}.result")]
            if platform == "macos":
                bindings.extend([("APP_RESULT", "app-race-macos.result"),
                                 ("BASE_PACKAGES", "checks-macos.outputs.packages"),
                                 ("APP_PACKAGES", "app-race-macos.outputs.packages")])
            for variable, expression in bindings:
                self.assertIn(f"{variable}: ${{{{ needs.{expression} }}}}", fold)
            script = "\n".join(line[10:] for line in fold.split("run: |\n", 1)[1].splitlines())
            cases = [("success", full, checks, acceptance)
                     for full, checks, acceptance in product(
                         ("true", "false"), outcomes, outcomes)]
            cases.extend((selection, full, "success", "success")
                         for selection, full in product(("failure", "cancelled", "skipped", ""),
                                                       ("true", "false", "", "invalid")))
            cases.extend((("success", "", "success", "success"),
                          ("success", "invalid", "success", "success")))
            for selection, full, checks, acceptance in cases:
                # Exercise each existing combination with the new owner in its expected state.
                app = "success" if full == "true" else "skipped"
                if platform == "linux":
                    selected_pass = ((full == "true" and checks == acceptance == "success") or
                                     (full == "false" and checks == "success" and acceptance == "skipped"))
                else:
                    selected_pass = ((full == "true" and checks == acceptance == "success") or
                                     (full == "false" and checks == acceptance == "skipped"))
                expected = selection == "success" and selected_pass
                with self.subTest(platform=platform, selection=selection, full=full,
                                  checks=checks, acceptance=acceptance):
                    result = subprocess.run(
                        ["bash", "-euo", "pipefail", "-c", script],
                        env={**os.environ, "SELECTION_RESULT": selection, "FULL": full,
                             "CHECKS_RESULT": checks, "ACCEPTANCE_RESULT": acceptance,
                             "APP_RESULT": app, "BASE_PACKAGES": "a" * 64, "APP_PACKAGES": "a" * 64},
                        capture_output=True, text=True, check=False, timeout=10)
                    self.assertEqual(result.returncode, 0 if expected else 1, result.stderr)

    def test_macos_gate_requires_both_race_jobs_and_matching_package_partitions(self):
        fold = steps(job_text(self.workflow, "gate-macos"))["Require all selected native checks"]
        script = "\n".join(line[10:] for line in fold.split("run: |\n", 1)[1].splitlines())
        digest = "a" * 64
        for full, other in (("true", "success"), ("false", "skipped")):
            for app in ("success", "failure", "cancelled", "skipped", "", "unexpected"):
                with self.subTest(full=full, app=app):
                    packages = digest if full == "true" else ""
                    result = subprocess.run(
                        ["bash", "-euo", "pipefail", "-c", script], capture_output=True,
                        env={**os.environ, "SELECTION_RESULT": "success", "FULL": full,
                             "CHECKS_RESULT": other, "ACCEPTANCE_RESULT": other, "APP_RESULT": app,
                             "BASE_PACKAGES": packages, "APP_PACKAGES": packages},
                        text=True, check=False, timeout=10)
                    self.assertEqual(result.returncode, 0 if app == other else 1, result.stderr)
        for base, app in (("", ""), ("", digest), (digest, ""), (digest, "b" * 64), ("bad", "bad")):
            with self.subTest(base=base, app=app):
                result = subprocess.run(
                    ["bash", "-euo", "pipefail", "-c", script], capture_output=True,
                    env={**os.environ, "SELECTION_RESULT": "success", "FULL": "true",
                         "CHECKS_RESULT": "success", "ACCEPTANCE_RESULT": "success",
                         "APP_RESULT": "success", "BASE_PACKAGES": base, "APP_PACKAGES": app},
                    text=True, check=False, timeout=10)
                self.assertEqual(result.returncode, 1, result.stderr)

    def test_macos_race_jobs_use_matching_setup_and_distinct_entrypoints(self):
        base = steps(job_text(self.workflow, "checks-macos"))
        app = steps(job_text(self.workflow, "app-race-macos"))
        for name, target, partition in (("checks-macos", "check-platform-macos-base", "base"),
                                        ("app-race-macos", "test-race-macos-app", "app")):
            job = job_text(self.workflow, name)
            header = job.split("    steps:", 1)[0]
            self.assertIn("timeout-minutes: 90\n", header)
            self.assertIn("packages: ${{ steps.race.outputs." + partition + " }}", header)
            race = next(step for step in steps(job).values() if "        id: race\n" in step)
            self.assertIn(f"run: make {target}\n", race)
            self.assertNotIn("        if:", race)
        for key in ("Require a valid check selection", "Checkout repository", "Set up Go",
                    "Set up Python", "Set up Node.js",
                    "Install pinned supervisor test binaries", "Build native repair control owner"):
            self.assertEqual(base[key], app[key])
        # Only the checks job runs the Python suite, which lints JavaScript fixtures.
        self.assertIn("run: make tools-go tools-node\n", base["Install platform tools"] + "\n")
        self.assertIn("run: make tools-go\n", app["Install platform tools"] + "\n")
        self.assertNotIn("Retain native TUI acceptance evidence", app)

    def test_only_the_source_check_job_downloads_the_lint_tools(self):
        installs = {name: re.findall(r"make (tools\b.*)", job_text(self.workflow, name))
                    for name in re.findall(r"^  ([a-z][a-z-]*):$", self.workflow.split("\njobs:\n", 1)[1], re.M)}
        self.assertEqual({name: commands for name, commands in installs.items() if commands}, {
            "checks-linux": ["tools"], "checks-macos": ["tools-go tools-node"],
            "acceptance-linux": ["tools-go"], "acceptance-macos": ["tools-go"], "app-race-macos": ["tools-go"],
            "independent-startup-component": ["tools-go"], "nested-survival": ["tools-go"],
            "remote-ssh": ["tools-go"], "development-candidate": ["tools-go"]})

    def test_native_owners_keep_checks_and_acceptance_independent_on_each_host(self):
        acceptance_order = (
            "make acceptance-native-lifetime", "make acceptance-protocol",
            "make acceptance-private-cli", "make acceptance-supervisor-handoff",
            "make acceptance-supervisor-upgrade-recovery", "make acceptance-upgrade-chain",
            "make acceptance-scheduler-upgrade", "make acceptance-private-cli-default-stop",
            "make acceptance-workspaces", "make acceptance-supervisor",
        )
        for name in ("checks-linux", "acceptance-linux", "checks-macos", "acceptance-macos", "app-race-macos"):
            job = job_text(self.workflow, name)
            header = job.split("    steps:", 1)[0]
            self.assertIn("needs: changes", header)
            self.assertIn("!cancelled()", header)
            self.assertNotIn("always()", header)
            self.assertNotIn("continue-on-error", job)
        for platform, name in (("linux", "acceptance-linux"), ("macos", "acceptance-macos")):
            native = job_text(self.workflow, name)
            actual = tuple(line.removeprefix("        run: ") for line in native.splitlines()
                           if line.startswith("        run: make acceptance-"))
            self.assertEqual(actual, acceptance_order)
            install = native.index("run: ./scripts/pueue_assets/install.sh")
            self.assertLess(native.index("run: make tools-go\n"), install)
            self.assertLess(install, native.index("run: make acceptance-native-lifetime"))
            self.assertEqual(native.count("make tools"), 1)
            self.assertEqual(native.count("run: ./scripts/pueue_assets/install.sh"), 1)
            self.assertNotIn("download-artifact", native)
            self.assertNotIn("DELEGATE_REPAIR_EDITOR_OWNER", native)
            self.assertNotIn("run: make check", native)
            self.assertNotIn("run: make acceptance-", job_text(self.workflow, f"checks-{platform}"))
            if platform == "macos":
                self.assertIn("name: Acceptance (macOS)", native)
                checks = job_text(self.workflow, "checks-macos")
                self.assertIn("name: Checks (macOS)", checks)
                self.assertLess(checks.index("Build native repair control owner"), checks.index("run: make check-platform"))
                self.assertLess(checks.index("run: make check-platform"), checks.index("Retain native TUI acceptance evidence"))

    def test_pr_and_main_share_one_selector_and_ccr_has_no_duplicate_auto_triggers(self):
        selector = job_text(self.workflow, "changes")
        self.assertIn("fetch-depth: 0", selector)
        for value in ("github.event.pull_request.base.sha || github.event.before",
                      "github.event.pull_request.head.sha || github.event.after",
                      'scripts/change_scope/cli.py --event "$CHANGE_EVENT"'):
            self.assertIn(value, selector)
        ccr = job_text(self.workflow, "ccr")
        self.assertIn("needs.changes.outputs.full == 'true'", ccr)
        self.assertIn("uses: $/.github/workflows/ccr-integration.yml", ccr)
        triggers = (self.root / ".github/workflows/ccr-integration.yml").read_text().split("permissions:", 1)[0]
        self.assertIn("  workflow_call:", triggers)
        self.assertIn("  workflow_dispatch:", triggers)
        self.assertNotIn("  push:", triggers)
        self.assertNotIn("  pull_request:", triggers)
        self.assertNotIn("paths:", self.workflow.split("jobs:", 1)[0])


if __name__ == "__main__":
    unittest.main()
