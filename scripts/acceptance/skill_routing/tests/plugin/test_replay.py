"""Bind first-fetch transcripts and retained data to the original skill."""

import unittest
import base64
import hashlib
import json
from pathlib import Path
from types import SimpleNamespace
from unittest import mock
from scripts.acceptance.skill_routing import candidate_context as candidate
from scripts.acceptance.skill_routing.firstfetch import inventory as fetch_inventory
from scripts.acceptance.skill_routing import attempt as routing_attempt
from scripts.acceptance.skill_routing import installations as routing_installations
from scripts.acceptance.skill_routing import records as routing_records
from scripts.acceptance.skill_routing import source as routing_source
from scripts.acceptance.skill_routing import summary as routing_summary
from scripts.acceptance.skill_routing import plugin_startup
from scripts.acceptance.skill_routing.tests.plugin.fixture import ObservationCase
from scripts.acceptance.skill_routing.tests.plugin.fixture import native_builtin_inventory


class FirstFetchObservationTests(ObservationCase):
    def test_completed_fetch_with_absent_plugin_is_not_loaded_and_never_ready_or_read(self):
        observed = self.observe(self.events(loaded=False), expected_state="not-loaded")
        self.assertEqual(observed["startup_state"], "not-loaded")
        self.assertEqual(observed["loading_reason"], "unverified")
        self.assertFalse(observed["native_context_verified"])
        self.assertFalse(observed["candidate_read"])
        self.assertFalse(observed["native_fetched_origin_verified"])
        with self.assertRaisesRegex(ValueError, "selected expected state"):
            self.observe(self.events(loaded=False), expected_state="loaded")

    def test_loaded_fetch_requires_actual_candidate_hook_and_complete_correlated_read(self):
        events = self.events(loaded=True)
        with self.assertRaisesRegex(ValueError, "routing hook"):
            self.observe(events)
        events.append({"type": "system", "subtype": "hook_response", "hook_event": "SessionStart",
                       "exit_code": 0, "stdout": "Read full skill at " + str(self.skill)})
        with self.assertRaisesRegex(ValueError, "successful candidate skill read"):
            self.observe(events)
        events.extend([
            {"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "Read", "id": "r1",
                "input": {"file_path": str(self.skill)}}]}},
            {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "r1",
                "content": "# Candidate\nComplete source.\n", "is_error": False}]}},
        ])
        self.assertEqual(self.observe(events, expected_state="loaded")["startup_state"], "loaded")
        self.skill.write_text("different downloaded candidate")
        with self.assertRaisesRegex(ValueError, "match current source"):
            self.observe(events)

    def test_served_zip_plus_identical_preinstalled_plugin_does_not_prove_first_fetch(self):
        events = self.loaded_events()
        # This is the former false pass: transport, source, hook and read all match,
        # but the native path belongs to an identical preinstalled candidate.
        self.marker.unlink()
        with self.assertRaisesRegex(ValueError, "loaded plugin origin is unverified"):
            self.observe(events)
        self.marker.write_bytes(plugin_startup.origin_bytes("d" * 32))
        with self.assertRaisesRegex(ValueError, "origin does not match"):
            self.observe(events)
        self.marker.write_bytes(plugin_startup.origin_bytes("c" * 32))
        # A cache-overwrite confound must also fail despite the fresh marker.
        self.inventory.write_text(json.dumps([{"id": "alias@market", "enabled": False,
                                               "installPath": str(self.plugin)}]))
        self.controls["first_fetch_inventory_sha256"] = hashlib.sha256(self.inventory.read_bytes()).hexdigest()
        with self.assertRaises(fetch_inventory.FirstFetchProfileUnverified):
            self.observe(events)

    def test_native_origin_marker_rejects_oversize_symlink_and_nonregular_files(self):
        self.marker.write_bytes(plugin_startup.origin_bytes("c" * 32) + b"x")
        with self.assertRaisesRegex(ValueError, "origin is unverified"):
            self.observe(self.events(loaded=True), require_read=False)
        self.marker.unlink()
        self.marker.symlink_to(self.source)
        with self.assertRaisesRegex(ValueError, "origin is unverified"):
            self.observe(self.events(loaded=True), require_read=False)
        self.marker.unlink()
        self.marker.mkdir()
        with self.assertRaisesRegex(ValueError, "origin is unverified"):
            self.observe(self.events(loaded=True), require_read=False)

    def test_loaded_negative_case_verifies_origin_and_hook_without_forcing_skill_read(self):
        events = self.events(loaded=True) + [
            {"type": "system", "subtype": "hook_response", "hook_event": "SessionStart",
             "exit_code": 0, "stdout": "Read full skill at " + str(self.skill)},
        ]
        observed = self.observe(events, require_read=False)
        self.assertEqual(observed["startup_state"], "loaded")
        self.assertTrue(observed["native_fetched_origin_verified"])
        self.assertTrue(observed["native_context_verified"])
        self.assertFalse(observed["candidate_read"])
        self.assertFalse(observed["read_required"])

    def test_builtin_baseline_is_recorded_and_rederived_for_observation_and_replay(self):
        value = native_builtin_inventory()
        self.inventory.write_text(json.dumps(value))
        expected = sorted(item["id"] for item in value)
        self.controls.update(first_fetch_inventory_sha256=hashlib.sha256(self.inventory.read_bytes()).hexdigest(),
                             first_fetch_builtin_ids=expected)
        deferred = self.observe(self.events(loaded=False), expected_state="not-loaded")
        self.assertEqual(deferred["native_builtin_ids"], expected)
        self.assertFalse(deferred["native_context_verified"])
        snapshot = self.root / "first-fetch.json"
        observed = self.observe(self.loaded_events(), snapshot=snapshot)
        self.assertEqual(observed["native_builtin_ids"], expected)
        self.assertEqual(self.replay(snapshot), observed)
        for identities in (None, [], list(reversed(expected)), expected + ["extra@builtin"]):
            self.controls["first_fetch_builtin_ids"] = identities
            with self.subTest(identities=identities), self.assertRaisesRegex(ValueError, "built-in inventory evidence"):
                self.replay(snapshot)
        self.controls.pop("first_fetch_builtin_ids")
        with self.assertRaisesRegex(ValueError, "built-in inventory evidence"):
            self.replay(snapshot)
        self.controls["first_fetch_builtin_ids"] = expected
        self.inventory.write_text(self.inventory.read_text() + "\n")
        with self.assertRaisesRegex(ValueError, "native plugin inventory evidence changed"):
            self.replay(snapshot)

    def test_historical_empty_inventory_receipt_replays_without_a_new_observation_field(self):
        self.assertNotIn("first_fetch_builtin_ids", self.controls)
        snapshot = self.root / "first-fetch.json"
        observed = self.observe(self.loaded_events(), snapshot=snapshot)
        self.assertNotIn("native_builtin_ids", observed)
        self.assertEqual(self.replay(snapshot), observed)
        self.controls["first_fetch_builtin_ids"] = []
        self.assertEqual(self.replay(snapshot), observed)

    def test_verified_data_snapshot_allows_summary_after_native_cache_deletion(self):
        case = {"name": "summary", "prompt": "Inspect this ordinary request.",
                "external": False, "require_candidate_read": True}
        run = self.root / "summary-1"
        run.mkdir()
        self.transcript = run / "stdout.txt"
        self.inventory = run / "prepared-plugin-inventory/stdout.txt"
        self.inventory.parent.mkdir()
        self.inventory.write_text("[]\n")
        snapshot = run / "plugin-first-fetch.json"
        observed = self.observe(self.loaded_events(), snapshot=snapshot)
        with self.assertRaises(FileExistsError):
            self.observe(self.loaded_events(), snapshot=snapshot)
        url = "http://127.0.0.1:1234/" + "a" * 32 + "/plugin.zip"
        archive = {"length": self.fetch["length"], "sha256": self.fetch["sha256"]}
        (run / "plugin-fetch.jsonl").write_text(json.dumps({
            "url": url, "method": "GET", "completed": True, **archive,
        }) + "\n")
        profile = self.root / "dedicated-profile"
        profile.mkdir()
        with mock.patch.object(routing_source, "SKILL", self.source.parent):
            receipt = {
                "harness": "claude", "case": case, "repetition": 1, "mode": "live", "model_requested": None,
                "routing_context": True, "prepared_context": True, "plugin_first_fetch": True,
                "plugin_startup_profile": str(profile), "plugin_startup_state": "loaded",
                "fixture_scenario": None, "team_scenario": None, "candidate": routing_installations.candidate_digests(),
                "budget_seconds": 180, "status": "unreviewed", "prepared_controls": self.controls,
                "prepared_observation": observed, "plugin_fetch": {"url": url, "archive": archive},
            }
            for name in ("stdout.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json"):
                receipt[name + "_sha256"] = routing_records.digest(run / name)
            routing_records.write_json(run / "receipt.json", receipt)
            routing_records.write_json(run / "judgment.json", {
                "status": "passed", "receipt_sha256": routing_records.digest(run / "receipt.json"),
                "evidence": "Controlled retained-data and summary wiring fixture; no native provider proof.",
            })
            self.marker.unlink()
            self.skill.unlink()
            self.skill.parent.rmdir()
            self.skill.parent.parent.rmdir()
            self.plugin.rmdir()
            self.assertFalse(self.plugin.exists())
            self.assertEqual(self.replay(snapshot), observed)
            summary_arguments = {
                "output": self.root, "cases": [case], "repetitions": 1, "harness": "claude",
                "routing_context": True, "prepared_context": True, "plugin_first_fetch": True,
                "plugin_startup_profile": profile, "plugin_startup_state": "loaded",
            }
            self.assertEqual(routing_summary.summarize(**summary_arguments)["status"], "passed")
            snapshot.write_text(snapshot.read_text() + "\n")
            with self.assertRaisesRegex(ValueError, "changed transcript"):
                routing_summary.summarize(**summary_arguments)
            snapshot.unlink()
            snapshot.symlink_to(self.source)
            original = Path.read_bytes

            def no_unbounded_snapshot_read(selected):
                if selected == snapshot:
                    raise AssertionError("snapshot must be bounded before receipt hashing")
                return original(selected)

            with mock.patch.object(Path, "read_bytes", no_unbounded_snapshot_read):
                with self.assertRaisesRegex(ValueError, "snapshot is unavailable"):
                    routing_summary.summarize(**summary_arguments)

    def test_missing_native_files_before_initial_verification_cannot_create_a_snapshot(self):
        snapshot = self.root / "first-fetch.json"
        self.marker.unlink()
        with self.assertRaisesRegex(ValueError, "origin is unverified"):
            self.observe(self.loaded_events(), snapshot=snapshot)
        self.assertFalse(snapshot.exists())
        with self.assertRaisesRegex(ValueError, "snapshot is unavailable"):
            self.replay(snapshot)

    def test_snapshot_replay_rejects_changed_native_path_source_marker_and_transcript(self):
        snapshot = self.root / "first-fetch.json"
        self.observe(self.loaded_events(), snapshot=snapshot)
        saved = json.loads(snapshot.read_text())
        variants = [
            {**saved, "plugin_path": str(self.root / "other-native-plugin")},
            {**saved, "source_skill_sha256": "0" * 64},
            {**saved, "origin_marker_base64": base64.b64encode(b"d" * 32 + b"\n").decode("ascii")},
            {**saved, "candidate_skill_base64": base64.b64encode(b"forged expected bytes").decode("ascii")},
            {**saved, "candidate_skill_base64": "not base64"},
            {"startup_state": "loaded"},
        ]
        for value in variants:
            snapshot.write_text(json.dumps(value))
            with self.subTest(fields=value.keys()), self.assertRaises(ValueError):
                self.replay(snapshot)
        snapshot.write_text(json.dumps(saved))
        self.transcript.write_text(self.transcript.read_text() + "\n")
        with self.assertRaisesRegex(ValueError, "does not bind this native observation"):
            self.replay(snapshot)

    def test_snapshot_replay_rejects_oversized_symlink_and_nonregular_evidence(self):
        snapshot = self.root / "first-fetch.json"
        self.observe(self.loaded_events(), snapshot=snapshot)
        snapshot.write_bytes(b"x" * (128 * 1024))
        with self.assertRaisesRegex(ValueError, "snapshot is unavailable"):
            self.replay(snapshot)
        snapshot.unlink()
        snapshot.symlink_to(self.source)
        with self.assertRaisesRegex(ValueError, "snapshot is unavailable"):
            self.replay(snapshot)
        snapshot.unlink()
        snapshot.mkdir()
        with self.assertRaisesRegex(ValueError, "snapshot is unavailable"):
            self.replay(snapshot)

    def test_native_candidate_rejects_oversize_symlink_and_nonregular_before_read(self):
        expected = self.source.read_bytes()
        self.skill.write_bytes(expected + b"x")
        original = Path.read_bytes

        def no_unbounded_read(selected):
            if selected == self.skill:
                raise AssertionError("native-selected skill must not use an unbounded read")
            return original(selected)

        with mock.patch.object(Path, "read_bytes", no_unbounded_read):
            with self.assertRaisesRegex(ValueError, "match current source"):
                self.observe(self.events(loaded=True))
        self.skill.unlink()
        self.skill.symlink_to(self.source)
        with self.assertRaisesRegex(ValueError, "match current source"):
            self.observe(self.events(loaded=True))
        self.skill.unlink()
        self.skill.mkdir()
        with self.assertRaisesRegex(ValueError, "match current source"):
            self.observe(self.events(loaded=True))

    def test_no_fetch_failure_missing_inventory_and_mixed_identity_are_not_deferral(self):
        variants = [[], [{"type": "system", "subtype": "init", "session_id": "native-session"}],
                    [{**self.events(loaded=False)[0], "plugin_errors": [{"type": "download_failed"}]}],
                    self.events(loaded=False) + [{**self.events(loaded=False)[0], "session_id": "other"}],
                    [{**self.events(loaded=False)[0], "session_id": {}}]]
        for events in variants:
            with self.subTest(events=events), self.assertRaises(ValueError):
                self.observe(events)
        self.fetch = {"status": "started"}
        with self.assertRaisesRegex(ValueError, "completed native archive fetch"):
            self.observe(self.events(loaded=False))

    def test_native_url_capability_is_required_without_fallback_to_a_local_plugin(self):
        source = self.root / "checkout"
        skill = source / "plugins/delegation-layer/skills/agent-integration/SKILL.md"
        skill.parent.mkdir(parents=True)
        skill.write_bytes(self.source.read_bytes())
        (source / "skills/agent-integration").mkdir(parents=True)
        (source / "skills/agent-integration/SKILL.md").write_bytes(self.source.read_bytes())
        help_path = self.root / "help.txt"
        help_path.write_text("--plugin-dir --settings --include-hook-events")
        owner = SimpleNamespace(capture=lambda *_args: help_path)
        url = "http://127.0.0.1:1234/" + "a" * 32 + "/plugin.zip"
        with mock.patch.object(candidate, "_claude_bootstrap", return_value={}):
            with self.assertRaisesRegex(ValueError, "lacks prepared candidate controls"):
                candidate.prepare(owner, "/claude", "claude", self.root, source,
                                  self.root / "delegate", plugin_url=url)
            help_path.write_text("--plugin-url --plugin-dir --settings --include-hook-events")
            prepared = candidate.prepare(owner, "/claude", "claude", self.root, source,
                                         self.root / "delegate", plugin_url=url)
        self.assertEqual(prepared.arguments[:2], ("--plugin-url", url))
        self.assertNotIn("--plugin-dir", prepared.arguments)
        self.assertEqual(prepared.evidence["selection"], "invocation-plugin-url")

    def test_first_fetch_refuses_the_default_profile_before_any_provider_start(self):
        home = self.root / "home"
        profile = home / ".claude"
        profile.mkdir(parents=True)
        output = self.root / "runs"
        output.mkdir()
        case = {"name": "first-fetch", "prompt": "Inspect this ordinary request."}
        with mock.patch.object(Path, "home", return_value=home), \
                mock.patch.object(routing_attempt, "AttemptSupervisor") as supervisor:
            with self.assertRaisesRegex(ValueError, "dedicated native test profile"):
                routing_attempt.run_case(output=output, harness="claude", model=None, case=case, repetition=1,
                             routing_context=True, prepared_context=True, plugin_first_fetch=True,
                             plugin_startup_profile=profile)
        supervisor.assert_not_called()


if __name__ == "__main__":
    unittest.main()
