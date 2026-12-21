"""Exact supervisor identity in the handoff task record."""

import json
from scripts.acceptance.private_cli.handoff import policy as private_cli_handoff_policy
from scripts.acceptance.private_cli.tests.dispatch.fixture import DispatchCase


class HandoffBindingTests(DispatchCase):
    def test_handoff_task_binding_accepts_exact_packaged_supervisor(self):
        binding = {
            "config_path": "/state/.supervisor/pueue.yml",
            "client_executable": "/package/libexec/pueue",
            "client_sha256": "a" * 64,
            "daemon_executable": "/package/libexec/pueued",
            "daemon_sha256": "b" * 64,
        }
        private_cli_handoff_policy.require_handoff_task_binding(
            json.dumps({"supervisor_config": binding}).encode(), binding,
        )

    def test_handoff_task_binding_rejects_drift_and_unrelated_path_text(self):
        binding = {
            "config_path": "/state/.supervisor/pueue.yml",
            "client_executable": "/package/libexec/pueue",
            "client_sha256": "a" * 64,
            "daemon_executable": "/package/libexec/pueued",
            "daemon_sha256": "b" * 64,
        }
        for key in binding:
            with self.subTest(changed=key):
                changed = {**binding, key: "different"}
                metadata = {"supervisor_config": changed, "unrelated": binding}
                with self.assertRaisesRegex(RuntimeError, "inspection journal supervisor"):
                    private_cli_handoff_policy.require_handoff_task_binding(json.dumps(metadata).encode(), binding)
        for metadata in ({}, [], {"supervisor_config": None}):
            with self.subTest(invalid=metadata):
                with self.assertRaises(RuntimeError):
                    private_cli_handoff_policy.require_handoff_task_binding(json.dumps(metadata).encode(), binding)
