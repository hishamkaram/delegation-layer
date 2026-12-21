"""Trusted workflow dispatch inputs."""

from __future__ import annotations

from pathlib import Path
import re
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.release_tests.publication.workflow.steps import PUBLISH_STEP, workflow_step
from scripts.release_tests.publication.workflow.dispatch import INPUT_NAMES, SOURCE, inputs_block, mapping


class DispatchContractTests(unittest.TestCase):
    def test_the_inputs_are_exactly_artifact_id_and_explicit_resume(self):
        block = inputs_block()
        names = re.findall(r"(?m)^      ([a-z_0-9]+):$", block)
        self.assertEqual(tuple(names), INPUT_NAMES)
        for name, body in zip(names, re.split(r"(?m)^      [a-z_0-9]+:\n", block)[1:]):
            with self.subTest(name=name):
                fields = mapping(body, 8)
                self.assertEqual(fields["required"], "true")
                self.assertEqual(fields["type"], "string" if name == "artifact_id" else "boolean")
                if name == "resume_published":
                    self.assertEqual(fields["default"], "false")
                else:
                    self.assertNotIn("default", fields)

    def test_the_cli_receives_every_input_by_its_upper_cased_name(self):
        env = mapping(workflow_step(SOURCE, PUBLISH_STEP).split("        env:\n", 1)[1], 10)
        for name in INPUT_NAMES:
            with self.subTest(name=name):
                self.assertEqual(env[name.upper()], f"${{{{ inputs.{name} }}}}")


if __name__ == "__main__":
    unittest.main()
