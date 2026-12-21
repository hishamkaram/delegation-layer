"""Publication step, job gate and proof retention."""

import contextlib
import io
import re
import unittest
from unittest import mock

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.release_tests.fault import ChildFault, settle_retained
from scripts.release_tests.publication.workflow.steps import WORKFLOWS, workflow_job, PUBLICATION_JOB, PUBLISH_STEP, RECEIPT_STEP, PUBLISH_COMMAND
from scripts.release_tests.publication.workflow.gate import publication_gate_violations
from scripts.release_tests.publication.workflow import fixture


class ReleaseWorkflowContractTests(unittest.TestCase):
    def publish_tree(self) -> FixtureTree:
        tree = FixtureTree.open(prefix="release-publish-step", label="release publish step tree")
        self.addCleanup(tree.dispose)
        return tree

    def test_one_trusted_job_publishes_once_with_no_retired_release_work(self):
        source = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
        self.assertEqual(publication_gate_violations(source), [])
        self.assertEqual(re.findall(r"(?m)^  ([a-z_]+):$", source.split("\non:\n", 1)[1].split("\n    inputs:", 1)[0]),
                         ["workflow_dispatch"])
        self.assertIn("    if: ${{ github.event_name == 'workflow_dispatch' && github.ref == 'refs/heads/main' }}\n",
                      workflow_job(source, PUBLICATION_JOB))

    def test_publication_gate_refuses_every_bypass_and_retired_work(self):
        source = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
        header = f"      - name: {PUBLISH_STEP}\n"
        receipt = f"      - name: {RECEIPT_STEP}\n"
        refused = {
            "publish: publication step is conditional or tolerates failure": [
                source.replace(header, header + "        continue-on-error: true\n"),
                source.replace(header, header + "        if: ${{ always() }}\n"),
                source.replace(header, header + "        if: >-\n          inputs.resume_published != 'x'\n")],
            "publish: publication step is not the trusted CLI": [
                source.replace(PUBLISH_COMMAND, PUBLISH_COMMAND + " || true"),
                source.replace(PUBLISH_COMMAND, "python3 .local/candidate/scripts/release_verification/publication/cli.py")],
            "publish: job status override": [
                source.replace("    timeout-minutes: 60\n", "    timeout-minutes: 60\n    continue-on-error: true\n"),
                source.replace("    timeout-minutes: 60\n", "    timeout-minutes: 60\n    if: >-\n      always()\n")],
            "publish: work follows the publication step": [
                source.replace(receipt, "      - name: Verify the install\n        run: npx delegation-layer\n\n"
                                        + receipt)],
            "publish: Build precedes publication but is not setup": [
                source.replace(header, "      - name: Build\n        run: make build\n\n" + header)],
            "jobs are not exactly publish": [
                source + "\n  published-npm:\n    needs: publish\n    runs-on: ubuntu-24.04\n"],
            "retired release work present: goreleaser": [source.replace(PUBLISH_COMMAND, PUBLISH_COMMAND + " # goreleaser")],
        }
        for expected, variants in refused.items():
            for index, mutated in enumerate(variants):
                with self.subTest(expected=expected, variant=index):
                    self.assertNotEqual(mutated, source)
                    self.assertIn(expected, publication_gate_violations(mutated))

    def test_the_publication_step_runs_only_the_trusted_cli_with_its_owned_output(self):
        exit_code, argv, created = fixture.run_publish_step(self.publish_tree(), {})
        self.assertEqual(exit_code, 0)
        self.assertEqual(argv, ["scripts/release_verification/publication/cli.py", "--output-dir",
                                "${RUNNER_TEMP}/distribution-publication"])
        self.assertFalse(created)

    def test_an_unproven_publication_step_child_retains_its_tree(self):
        tree = self.publish_tree()
        fault = ChildFault(lambda argv: argv[:1] == ["/bin/bash"])
        with mock.patch.object(fixture, "run_bounded_command", fault), self.assertRaises(BoundedCommandError) as caught:
            fixture.run_publish_step(tree, {})
        self.assertIs(tree.unresolved, caught.exception)
        with contextlib.redirect_stderr(io.StringIO()):
            self.doCleanups()
        self.assertEqual(fault.launched, 0)
        settle_retained(self, tree, fault, (tree.root / "bin" / "python3", tree.root / "runner"))

    def test_every_dispatch_uses_one_workflow_wide_publication_lock(self):
        source = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
        concurrency = source.split("\nconcurrency:\n", 1)[1].split("\njobs:\n", 1)[0]
        group = re.search(r"^  group: ([^\n]+)$", concurrency, re.MULTILINE)
        self.assertIsNotNone(group)
        if group is None:
            raise AssertionError("workflow-wide publication lock missing")
        self.assertEqual(group.group(1), "release-promotion")
        self.assertNotIn("${{", group.group(1))
        self.assertIn("  queue: max", concurrency)
        self.assertIn("  cancel-in-progress: false", concurrency)
        self.assertNotRegex(source.split("\njobs:\n", 1)[1], r"(?m)^ +concurrency:")


if __name__ == "__main__":
    unittest.main()
