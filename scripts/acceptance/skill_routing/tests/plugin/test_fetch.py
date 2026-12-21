"""Local first-fetch delivery and bounded request evidence."""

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


if __name__ == "__main__":
    unittest.main()
