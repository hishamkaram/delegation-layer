"""Startup capability, inventory validation and selection before launch."""

import hashlib
import json
from pathlib import Path
import shutil
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.skill_routing import candidate_context as candidate
from scripts.acceptance.skill_routing.firstfetch import inventory as fetch_inventory
from scripts.acceptance.skill_routing import attempt as routing_attempt
from scripts.acceptance.skill_routing import finalization as routing_finalization
from scripts.acceptance.skill_routing import plugin_startup
from scripts.acceptance.skill_routing.tests.plugin.fixture import native_builtin_inventory


class FirstFetchPreflightTests(unittest.TestCase):
    def test_native_five_and_six_builtin_baselines_are_accepted_and_recorded(self):
        five = native_builtin_inventory()
        six = five + [{"id": "cc-plugin-you-should-know@builtin", "version": "unknown",
                       "scope": "user", "enabled": True}]
        for value in (five, six):
            with self.subTest(count=len(value)), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                inventory, help_path = root / "inventory.json", root / "help.txt"
                inventory.write_text(json.dumps(value))
                help_path.write_text("List installed plugins. --json Output as JSON")
                owner = SimpleNamespace(capture=lambda name, argv:
                    help_path if name == "prepared-plugin-list-help" else inventory)
                observed = fetch_inventory.prepare_first_fetch(owner, "/installed/claude")
                self.assertEqual(observed["first_fetch_inventory_sha256"], hashlib.sha256(inventory.read_bytes()).hexdigest())
                self.assertEqual(observed["first_fetch_builtin_ids"], sorted(item["id"] for item in value))

    def test_empty_native_plugin_inventory_is_model_free_and_remains_supported(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            calls = []
            inventory = root / "inventory.json"
            inventory.write_text("[]\n")
            help_path = root / "help.txt"
            help_path.write_text("List installed plugins. --json Output as JSON")

            def capture(name, argv):
                calls.append((name, argv))
                return help_path if name == "prepared-plugin-list-help" else inventory

            owner = SimpleNamespace(capture=capture)
            self.assertEqual(fetch_inventory.prepare_first_fetch(owner, "/installed/claude"), {
                "first_fetch_inventory_sha256": hashlib.sha256(b"[]\n").hexdigest(),
                "first_fetch_builtin_ids": [],
            })
            self.assertEqual(calls, [
                ("prepared-plugin-list-help", ["/installed/claude", "plugin", "list", "--help"]),
                ("prepared-plugin-inventory", ["/installed/claude", "plugin", "list", "--json"]),
            ])
            for value in ({}, {"installed": []}, [{"id": "alias@market", "enabled": False}],
                          [{"id": "other-plugin@market", "enabled": True}], None):
                inventory.write_text(json.dumps(value))
                with self.subTest(value=value), self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
                    fetch_inventory.prepare_first_fetch(owner, "/installed/claude")
            help_path.write_text("List installed plugins.")
            calls.clear()
            with self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
                fetch_inventory.prepare_first_fetch(owner, "/installed/claude")
            self.assertEqual(len(calls), 1)

    def test_inventory_accepts_native_choices_without_catalogue_or_enablement_pins(self):
        value = [{"id": "Future-native.feature@builtin", "scope": "native-scope", "version": "next",
                  "enabled": False, "defaultEnabled": False, "extraNativeMetadata": {"available": True}}]
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "inventory.json"
            path.write_text(json.dumps(value))
            baseline = fetch_inventory.require_native_plugin_baseline(path)
            self.assertEqual(baseline.builtin_ids, ("Future-native.feature@builtin",))
            self.assertEqual(baseline.sha256, hashlib.sha256(path.read_bytes()).hexdigest())

    def test_inventory_rejects_external_ambiguous_malformed_and_duplicate_records(self):
        builtin = {"id": "native@builtin", "scope": "user", "version": "unknown", "enabled": True}
        cases = [None, {}, ["native@builtin"], [builtin, builtin]]
        for identity in ("private@market", "private@claude-plugins-official", "native@inline",
                         "native@skills-dir", "native@synced", "a@b@builtin", "@builtin", "x@@builtin",
                         "x@builtin.extra", "x@BUILTIN", "../native@builtin", "native@builtin\n"):
            cases.append([{**builtin, "id": identity, "defaultEnabled": True}])
        for field in ("id", "scope", "version", "enabled"):
            cases.extend(([{key: item for key, item in builtin.items() if key != field}],
                          [{**builtin, field: None}], [{**builtin, field: 1}]))
        cases.extend(([{**builtin, "installPath": "/private/installed"}],
                      [{**builtin, "installPath": None}], [{**builtin, "mcpServers": {}}]))
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "inventory.json"
            for value in cases:
                path.write_text(json.dumps(value))
                with self.subTest(value=value), self.assertRaises(fetch_inventory.FirstFetchProfileUnverified) as failure:
                    fetch_inventory.require_native_plugin_baseline(path)
                self.assertNotIn("private", str(failure.exception))

    def test_inventory_rejects_duplicate_json_fields_before_provenance_classification(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "inventory.json"
            for data in (
                '[{"id":"private@market","id":"native@builtin","version":"unknown","scope":"user","enabled":true}]',
                '[{"id":"native@builtin","version":"unknown","scope":"user","enabled":false,"enabled":true}]',
            ):
                path.write_text(data)
                with self.subTest(data=data), self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
                    fetch_inventory.require_native_plugin_baseline(path)

    def test_inventory_rejects_malformed_oversized_symlink_and_nonregular_evidence(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            inventory = root / "inventory.json"
            for data in (b"not json", b"[]" + b" " * fetch_inventory.MAX_PLUGIN_INVENTORY_BYTES):
                inventory.write_bytes(data)
                with self.subTest(data_length=len(data)), self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
                    fetch_inventory.require_native_plugin_baseline(inventory)
            inventory.unlink()
            target = root / "target.json"
            target.write_text("[]")
            inventory.symlink_to(target)
            with self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
                fetch_inventory.require_native_plugin_baseline(inventory)
            inventory.unlink()
            inventory.mkdir()
            with self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
                fetch_inventory.require_native_plugin_baseline(inventory)

    def test_unknown_profile_blocks_before_url_fixture_candidate_preparation_or_model_start(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            profile = root / "dedicated-profile"
            profile.mkdir()
            (profile / "operator-owned.txt").write_text("preserve")
            executable = root / "delegate"
            executable.write_text("#!/bin/sh\nexit 0\n")
            executable.chmod(0o700)
            with mock.patch.object(routing_attempt, "_candidate_shadow_reason", return_value=None), \
                    mock.patch.object(shutil, "which", return_value="/installed/claude"), \
                    mock.patch.object(routing_attempt, "AttemptSupervisor") as supervisor, \
                    mock.patch.object(routing_attempt, "_prepare_routing_fixture"), \
                    mock.patch.object(routing_attempt, "capture_candidate_metadata", return_value={}), \
                    mock.patch.object(fetch_inventory, "prepare_first_fetch", side_effect=fetch_inventory.FirstFetchProfileUnverified), \
                    mock.patch.object(candidate, "prepare") as prepare, \
                    mock.patch.object(plugin_startup, "start") as start:
                owner = supervisor.return_value
                owner.processes.environment = {}
                receipt = routing_attempt.run_case(
                    output=root, harness="claude", model=None, repetition=1,
                    case={"name": "first-fetch", "prompt": "Inspect this ordinary request."},
                    routing_context=True, prepared_context=True, delegate_bin=executable,
                    plugin_first_fetch=True, plugin_startup_profile=profile,
                )
                self.assertEqual(receipt["status"], "blocked")
                self.assertEqual(receipt["reason"], "plugin_first_fetch_profile_unverified")
                start.assert_not_called()
                prepare.assert_not_called()
                owner.execute.assert_not_called()
                self.assertEqual(supervisor.call_args.args[1]["CLAUDE_CONFIG_DIR"], str(profile.resolve()))
            self.assertEqual((profile / "operator-owned.txt").read_text(), "preserve")

    def test_invalid_snapshot_still_publishes_a_failed_receipt_after_cleanup(self):
        with tempfile.TemporaryDirectory() as temporary:
            run = Path(temporary)
            target = run / "ordinary-data"
            target.write_text("unrelated data")
            (run / "plugin-first-fetch.json").symlink_to(target)
            receipt = {"status": "blocked", "reason": "controlled-prerequisite"}
            routing_finalization._finalize_routing_attempt(run, None, DirectoryOwner(), receipt)
            self.assertEqual(receipt["status"], "failed")
            self.assertEqual(receipt["reason"], "acceptance_artifact_evidence_invalid")
            self.assertEqual(receipt["artifact_evidence_error_type"], "ValueError")
            self.assertNotIn("plugin-first-fetch.json_sha256", receipt)
            self.assertEqual(json.loads((run / "receipt.json").read_text()), receipt)
            self.assertEqual(target.read_text(), "unrelated data")


if __name__ == "__main__":
    unittest.main()
