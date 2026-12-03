"""First-fetch component and evidence guards; no provider/model acceptance."""

import base64
import hashlib
import io
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock
import urllib.request
import uuid
import zipfile

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.processes.operations import Processes
from scripts.acceptance.skill_routing import candidate_context as candidate
from scripts.acceptance.skill_routing import cli
from scripts.acceptance.skill_routing import plugin_startup


class FetchFixtureTests(unittest.TestCase):
    def test_native_fetch_source_is_served_and_eof_joins_the_registered_helper(self):
        ownership = DirectoryOwner()
        root: Path | None = None
        processes = None
        fixture = None
        primary_error: BaseException | None = None
        try:
            parent = Path(tempfile.gettempdir()).resolve()
            root = ownership.create("plugin fetch test", parent / ("plugin-fetch-" + uuid.uuid4().hex), parent).directory
            plugin = root / "source-plugin"
            (plugin / ".claude-plugin").mkdir(parents=True)
            (plugin / ".claude-plugin/plugin.json").write_text('{"name":"delegation-layer"}\n')
            (plugin / "SKILL.md").write_text("Fixture source, not a provider binary.\n")
            processes = Processes(root / "captures", owner=ownership)
            directory = ownership.create("plugin fetch fixture", root / "fixture", root).directory
            native_start = processes.start

            def without_dns(name, argv, cwd, **options):
                # Exercise the actual helper in its registered child; a
                # numeric loopback fixture must not consult a host resolver.
                bootstrap = (
                    "import runpy, socket, sys\n"
                    "def forbidden_lookup(*args, **kwargs):\n"
                    "    raise AssertionError('numeric loopback fixture attempted reverse DNS')\n"
                    "socket.getfqdn = forbidden_lookup\n"
                    "socket.gethostbyaddr = forbidden_lookup\n"
                    "module = sys.argv.pop(1)\n"
                    "runpy.run_module(module, run_name='__main__')\n"
                )
                return native_start(name, [argv[0], "-c", bootstrap, *argv[2:]], cwd, **options)

            with mock.patch.object(processes, "start", side_effect=without_dns):
                fixture = plugin_startup.start(SimpleNamespace(processes=processes), directory, plugin,
                                               lease_seconds=20)
            with self.assertRaisesRegex(ValueError, "unavailable"):
                fixture.observation()
            with urllib.request.urlopen(fixture.url, timeout=5) as response:
                archive = response.read(plugin_startup.MAX_ARCHIVE_BYTES + 1)
            self.assertEqual(len(archive), fixture.archive["length"])
            self.assertEqual(hashlib.sha256(archive).hexdigest(), fixture.archive["sha256"])
            with zipfile.ZipFile(io.BytesIO(archive)) as source:
                self.assertEqual(source.read("SKILL.md"), b"Fixture source, not a provider binary.\n")
                self.assertEqual(source.read(plugin_startup.ORIGIN_FILENAME),
                                 plugin_startup.origin_bytes(fixture.origin))
                self.assertEqual(source.read(".claude-plugin/plugin.json"),
                                 b'{"name":"delegation-layer"}\n')
            self.assertFalse((plugin / plugin_startup.ORIGIN_FILENAME).exists())
            self.assertEqual(fixture.observation(timeout=5), {
                "status": "served", "request_count": 1, **fixture.archive,
            })
        except BaseException as error:
            primary_error = error
            raise
        finally:
            try:
                try:
                    if fixture is not None:
                        fixture.close()
                finally:
                    pending = processes.pending() if processes is not None else []
                    if pending:
                        ownership.release()
                    else:
                        ownership.rollback()
                    self.assertEqual(pending, [], "helper ownership unresolved; sources retained at " + str(root))
            except BaseException as cleanup_error:
                if primary_error is None:
                    raise
                primary_error.add_note("plugin-fetch test cleanup also failed: " + str(cleanup_error))

    def test_numeric_loopback_binding_keeps_http_metadata_without_a_resolver(self):
        with mock.patch("socket.getfqdn", side_effect=AssertionError("unexpected reverse DNS")) as fqdn, \
                mock.patch("socket.gethostbyaddr", side_effect=AssertionError("unexpected reverse DNS")) as reverse, \
                plugin_startup._LoopbackHTTPServer(("127.0.0.1", 0), plugin_startup.BaseHTTPRequestHandler) as server:
            self.assertEqual(server.server_name, "127.0.0.1")
            self.assertGreater(server.server_port, 0)
            self.assertEqual(server.server_port, server.socket.getsockname()[1])
            self.assertEqual(server.server_address[:2], (server.server_name, server.server_port))
            fqdn.assert_not_called()
            reverse.assert_not_called()

    def test_startup_error_is_preserved_when_the_registered_helper_cannot_be_joined(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            plugin = root / "source-plugin"
            (plugin / ".claude-plugin").mkdir(parents=True)
            (plugin / ".claude-plugin/plugin.json").write_text('{"name":"delegation-layer"}')
            directory = root / "fixture"
            directory.mkdir()
            process = mock.Mock()
            process.poll.return_value = None
            process.wait.side_effect = RuntimeError("owned helper wait expired")
            owner = SimpleNamespace(processes=SimpleNamespace(start=mock.Mock(return_value=process)))
            with mock.patch.object(plugin_startup.time, "monotonic", side_effect=[0, 11]):
                with self.assertRaisesRegex(TimeoutError, "readiness expired") as error:
                    plugin_startup.start(owner, directory, plugin, lease_seconds=20)
            self.assertEqual(error.exception.__notes__, [
                "first-fetch helper cleanup remains unresolved: owned helper wait expired"])
            process.wait.assert_called_once_with(timeout=10)

    def test_fetch_receipt_rejects_failed_wrong_archive_and_unbounded_requests(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "requests.jsonl"
            url = "http://127.0.0.1:1234/" + "a" * 32 + "/plugin.zip"
            descriptor = {"length": 12, "sha256": "b" * 64}
            valid = {"url": url, "method": "GET", "completed": True, **descriptor}
            for entries in ([{**valid, "completed": False}], [{**valid, "sha256": "c" * 64}],
                            [{**valid, "url": url + "?other"}], [valid] * 5, []):
                path.write_text("\n".join(json.dumps(row) for row in entries))
                with self.subTest(entries=entries), self.assertRaises(ValueError):
                    plugin_startup.verify_fetch(path, url, descriptor)

    def test_source_archive_refuses_symlinks(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            plugin = root / "plugin"
            (plugin / ".claude-plugin").mkdir(parents=True)
            (plugin / ".claude-plugin/plugin.json").write_text("{}")
            (plugin / "link").symlink_to(plugin / ".claude-plugin/plugin.json")
            with self.assertRaisesRegex(ValueError, "symlink"):
                plugin_startup.build_archive(plugin, root / "plugin.zip", origin="a" * 32)

    def test_source_archive_refuses_preexisting_origin_marker(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            plugin = root / "plugin"
            (plugin / ".claude-plugin").mkdir(parents=True)
            (plugin / ".claude-plugin/plugin.json").write_text('{"name":"delegation-layer"}')
            (plugin / plugin_startup.ORIGIN_FILENAME).write_text("unrelated source data")
            with self.assertRaisesRegex(ValueError, "reserved origin marker"):
                plugin_startup.build_archive(plugin, root / "plugin.zip", origin="a" * 32)

    def test_retained_fetch_record_rejects_growth_symlinks_and_nonregular_files(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            path = root / "requests.jsonl"
            body = b"a" * plugin_startup.MAX_FETCH_RECORD_BYTES
            path.write_bytes(body)
            self.assertEqual(plugin_startup.read_fetch_record(path), body)
            with path.open("ab") as stream:
                stream.write(b"x")
            original = Path.read_bytes

            def no_unbounded_read(selected):
                if selected == path:
                    raise AssertionError("audit evidence must not use an unbounded read")
                return original(selected)

            with mock.patch.object(Path, "read_bytes", no_unbounded_read):
                with self.assertRaisesRegex(ValueError, "unavailable"):
                    plugin_startup.read_fetch_record(path)
            path.unlink()
            target = root / "ordinary"
            target.write_bytes(b"valid-sized data")
            path.symlink_to(target)
            with self.assertRaisesRegex(ValueError, "unavailable"):
                plugin_startup.read_fetch_record(path)
            path.unlink()
            path.mkdir()
            with self.assertRaisesRegex(ValueError, "unavailable"):
                plugin_startup.read_fetch_record(path)


class FirstFetchPreflightTests(unittest.TestCase):
    def test_native_plugin_inventory_is_model_free_and_must_be_empty(self):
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
            self.assertEqual(candidate.prepare_first_fetch(owner, "/installed/claude"), {
                "first_fetch_inventory_sha256": hashlib.sha256(b"[]\n").hexdigest(),
            })
            self.assertEqual(calls, [
                ("prepared-plugin-list-help", ["/installed/claude", "plugin", "list", "--help"]),
                ("prepared-plugin-inventory", ["/installed/claude", "plugin", "list", "--json"]),
            ])
            for value in ({}, {"installed": []}, [{"id": "alias@market", "enabled": False}],
                          [{"id": "other-plugin@market", "enabled": True}], None):
                inventory.write_text(json.dumps(value))
                with self.subTest(value=value), self.assertRaises(candidate.FirstFetchProfileUnverified):
                    candidate.prepare_first_fetch(owner, "/installed/claude")
            help_path.write_text("List installed plugins.")
            calls.clear()
            with self.assertRaises(candidate.FirstFetchProfileUnverified):
                candidate.prepare_first_fetch(owner, "/installed/claude")
            self.assertEqual(len(calls), 1)

    def test_inventory_rejects_malformed_oversized_symlink_and_nonregular_evidence(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            inventory = root / "inventory.json"
            for data in (b"not json", b"[]" + b" " * candidate.MAX_PLUGIN_INVENTORY_BYTES):
                inventory.write_bytes(data)
                with self.subTest(data_length=len(data)), self.assertRaises(candidate.FirstFetchProfileUnverified):
                    candidate.require_empty_plugin_inventory(inventory)
            inventory.unlink()
            target = root / "target.json"
            target.write_text("[]")
            inventory.symlink_to(target)
            with self.assertRaises(candidate.FirstFetchProfileUnverified):
                candidate.require_empty_plugin_inventory(inventory)
            inventory.unlink()
            inventory.mkdir()
            with self.assertRaises(candidate.FirstFetchProfileUnverified):
                candidate.require_empty_plugin_inventory(inventory)

    def test_unknown_profile_blocks_before_url_fixture_candidate_preparation_or_model_start(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            profile = root / "dedicated-profile"
            profile.mkdir()
            (profile / "operator-owned.txt").write_text("preserve")
            executable = root / "delegate"
            executable.write_text("#!/bin/sh\nexit 0\n")
            executable.chmod(0o700)
            with mock.patch.object(cli, "_candidate_shadow_reason", return_value=None), \
                    mock.patch.object(cli.shutil, "which", return_value="/installed/claude"), \
                    mock.patch.object(cli, "AttemptSupervisor") as supervisor, \
                    mock.patch.object(cli, "_prepare_routing_fixture"), \
                    mock.patch.object(cli, "capture_candidate_metadata", return_value={}), \
                    mock.patch.object(candidate, "prepare_first_fetch", side_effect=candidate.FirstFetchProfileUnverified), \
                    mock.patch.object(candidate, "prepare") as prepare, \
                    mock.patch.object(plugin_startup, "start") as start:
                owner = supervisor.return_value
                owner.processes.environment = {}
                receipt = cli.run_case(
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
            cli._finalize_routing_attempt(run, None, DirectoryOwner(), receipt)
            self.assertEqual(receipt["status"], "failed")
            self.assertEqual(receipt["reason"], "acceptance_artifact_evidence_invalid")
            self.assertEqual(receipt["artifact_evidence_error_type"], "ValueError")
            self.assertNotIn("plugin-first-fetch.json_sha256", receipt)
            self.assertEqual(json.loads((run / "receipt.json").read_text()), receipt)
            self.assertEqual(target.read_text(), "unrelated data")


class FirstFetchObservationTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.source = self.root / "source/SKILL.md"
        self.source.parent.mkdir()
        self.source.write_text("# Candidate\nComplete source.\n")
        self.plugin = self.root / "native-cache/plugin"
        self.skill = self.plugin / "skills/agent-integration/SKILL.md"
        self.skill.parent.mkdir(parents=True)
        self.skill.write_bytes(self.source.read_bytes())
        self.transcript = self.root / "stdout.txt"
        self.controls = {"selection": "invocation-plugin-url", "candidate_skill": str(self.source),
                         "skill_sha256": hashlib.sha256(self.source.read_bytes()).hexdigest()}
        self.fetch = {"status": "served", "request_count": 1, "length": 12, "sha256": "a" * 64}
        self.inventory = self.root / "plugin-inventory.json"
        self.inventory.write_text("[]\n")
        self.controls["first_fetch_inventory_sha256"] = hashlib.sha256(self.inventory.read_bytes()).hexdigest()
        self.controls["first_fetch_origin"] = "c" * 32
        self.marker = self.plugin / plugin_startup.ORIGIN_FILENAME
        self.marker.write_bytes(plugin_startup.origin_bytes("c" * 32))

    def events(self, *, loaded):
        return [{"type": "system", "subtype": "init", "session_id": "native-session",
                 "plugins": [{"name": "delegation-layer", "path": str(self.plugin)}] if loaded else []}]

    def observe(self, events, expected_state="either", require_read=True, snapshot=None):
        self.transcript.write_text("\n".join(json.dumps(row) for row in events) + "\n")
        return candidate.verify_first_fetch(
            self.controls, self.transcript, source_skill=self.source, fetch=self.fetch,
            inventory=self.inventory, require_read=require_read, expected_state=expected_state, snapshot=snapshot,
        )

    def loaded_events(self):
        return self.events(loaded=True) + [
            {"type": "system", "subtype": "hook_response", "hook_event": "SessionStart",
             "exit_code": 0, "stdout": "Read full skill at " + str(self.skill)},
            {"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "Read", "id": "r1",
                "input": {"file_path": str(self.skill)}}]}},
            {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "r1",
                "content": "# Candidate\nComplete source.\n", "is_error": False}]}},
        ]

    def replay(self, snapshot):
        return candidate.replay_first_fetch(
            self.controls, self.transcript, source_skill=self.source, fetch=self.fetch,
            inventory=self.inventory, require_read=True, expected_state="loaded", snapshot=snapshot,
        )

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
        with self.assertRaises(candidate.FirstFetchProfileUnverified):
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
        with mock.patch.object(cli, "SKILL", self.source.parent):
            receipt = {
                "harness": "claude", "case": case, "repetition": 1, "mode": "live", "model_requested": None,
                "routing_context": True, "prepared_context": True, "plugin_first_fetch": True,
                "plugin_startup_profile": str(profile), "plugin_startup_state": "loaded",
                "fixture_scenario": None, "team_scenario": None, "candidate": cli.candidate_digests(),
                "budget_seconds": 180, "status": "unreviewed", "prepared_controls": self.controls,
                "prepared_observation": observed, "plugin_fetch": {"url": url, "archive": archive},
            }
            for name in ("stdout.txt", "plugin-fetch.jsonl", "plugin-first-fetch.json"):
                receipt[name + "_sha256"] = cli.digest(run / name)
            cli.write_json(run / "receipt.json", receipt)
            cli.write_json(run / "judgment.json", {
                "status": "passed", "receipt_sha256": cli.digest(run / "receipt.json"),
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
            self.assertEqual(cli.summarize(**summary_arguments)["status"], "passed")
            snapshot.write_text(snapshot.read_text() + "\n")
            with self.assertRaisesRegex(ValueError, "changed transcript"):
                cli.summarize(**summary_arguments)
            snapshot.unlink()
            snapshot.symlink_to(self.source)
            original = Path.read_bytes

            def no_unbounded_snapshot_read(selected):
                if selected == snapshot:
                    raise AssertionError("snapshot must be bounded before receipt hashing")
                return original(selected)

            with mock.patch.object(Path, "read_bytes", no_unbounded_snapshot_read):
                with self.assertRaisesRegex(ValueError, "snapshot is unavailable"):
                    cli.summarize(**summary_arguments)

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
        with mock.patch.object(cli.Path, "home", return_value=home), \
                mock.patch.object(cli, "AttemptSupervisor") as supervisor:
            with self.assertRaisesRegex(ValueError, "dedicated native test profile"):
                cli.run_case(output=output, harness="claude", model=None, case=case, repetition=1,
                             routing_context=True, prepared_context=True, plugin_first_fetch=True,
                             plugin_startup_profile=profile)
        supervisor.assert_not_called()


if __name__ == "__main__":
    unittest.main()
