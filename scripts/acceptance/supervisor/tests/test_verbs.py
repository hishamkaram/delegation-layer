"""Supervisor capability probes and queue mutations."""

from __future__ import annotations

import unittest

from scripts.acceptance.supervisor.verbs import supervisor_operation, validate_mutations


class SupervisorVerbTests(unittest.TestCase):
    def test_only_one_add_and_enqueue_with_their_probes_are_permitted(self):
        accepted = ["add-probe", "enqueue-probe", "add", "enqueue", "status"]
        validate_mutations(accepted)
        for command in accepted[:4]:
            with self.subTest(missing=command), self.assertRaises(RuntimeError):
                validate_mutations([verb for verb in accepted if verb != command])
        for command in (*accepted[:4], "parallel", "kill", "remove"):
            with self.subTest(extra=command), self.assertRaises(RuntimeError):
                validate_mutations([*accepted, command])

    def test_add_capability_probe_is_not_counted_as_a_queue_mutation(self):
        prefix = ["/tmp/pueue", "-c", "/tmp/pueue.yml"]
        self.assertEqual(
            supervisor_operation([*prefix, "add", "--help"]),
            "add-probe",
        )
        self.assertEqual(
            supervisor_operation([*prefix, "add", "--", "/tmp/runner"]),
            "add",
        )

    def test_enqueue_capability_probe_is_not_counted_as_a_queue_mutation(self):
        prefix = ["/tmp/pueue", "-c", "/tmp/pueue.yml"]
        self.assertEqual(
            supervisor_operation([*prefix, "enqueue", "--help"]),
            "enqueue-probe",
        )
        self.assertEqual(
            supervisor_operation([*prefix, "enqueue", "7"]),
            "enqueue",
        )
