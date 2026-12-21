"""Bootstrap refusal and retained shutdown diagnostics."""

from __future__ import annotations

from pathlib import Path
import subprocess
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli import commands as commands
from scripts.acceptance.private_cli.leases import disposal as leases
from scripts.acceptance.private_cli.packaged_defaults import INSTALLED_BINARIES
from scripts.release_verification.candidate_install import bootstrap as bootstrap
from scripts.release_verification.candidate_install import stall
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.installation import installed_executables
from scripts.release_tests.candidate_install.probe import ROOT_ID, TASK_ID, ProbeCase


class StackDumpRequestTests(ProbeCase):
    def test_the_real_installed_dispatch_asks_for_a_stack_dump_on_timeout(self):
        requested = []
        real_capture = commands.run_captured_command

        def spy(command, env, timeout, **options):
            requested.append((command[1], options.get("dump_stacks")))
            return real_capture(command, env, timeout, **options)

        with mock.patch.object(commands, "run_captured_command", spy):
            self.call(VerificationError)
        self.assertEqual(requested, [("dispatch", True)])


class FailureTests(ProbeCase):
    """Each replaced core launches no child, so the tree may remove the retained root afterwards."""

    def test_a_delegate_resolving_elsewhere_runs_nothing_and_keeps_the_root(self):
        shadow = self.tree.root / "shadow"
        shadow.mkdir()
        (shadow / "delegate").write_bytes(b"#!/bin/sh\nexit 0\n")
        (shadow / "delegate").chmod(0o755)
        self.target = BootstrapTarget(command_directory=shadow, delegate=self.target.delegate,
                                      supervisor_directory=self.installed, binaries=installed_executables({name: (self.installed / name).resolve() for name in INSTALLED_BINARIES}))
        with self.core(lambda _installed, _ledger: self.fail("the core must not run")):
            self.assertRetained("candidate_bootstrap_delegate_mismatch")
        self.assertEqual(self.facts()["delegate"], str(shadow / "delegate"))
        self.assertNotIn("unresolved_ownership", self.facts())

    def test_a_missing_config_after_an_attempted_dispatch_is_unresolved(self):
        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=False)
            raise RuntimeError("delegate command failed: exit=8")

        with self.core(dispatched):
            self.assertRetained("candidate_bootstrap_unresolved")
        facts = self.facts()
        self.assertEqual(facts["failure"], {"type": "RuntimeError", "message": "delegate command failed: exit=8"})
        self.assertEqual(facts["cleanup_failures"][0]["type"], "AcceptanceFailure")
        self.assertEqual(facts["cleanup_failures"][0]["message"], "managed lifetime root record is not a regular record")
        (pending,) = facts["unresolved_ownership"]
        self.assertEqual(pending["task_ids"], [TASK_ID])

    def test_a_failed_cleanup_keeps_the_original_fault_and_the_supervisor(self):
        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=True)
            raise RuntimeError("collect did not publish success")

        with self.core(dispatched), mock.patch.object(
                bootstrap, "shutdown_pending_private_supervisor", side_effect=OSError("shutdown refused")) as closer:
            root = self.assertRetained("candidate_bootstrap_unresolved")
        self.assertEqual(closer.call_args.kwargs["capture_root"].directory, root / "c")
        self.assertIsInstance(closer.call_args.kwargs["disposal"], leases.DisposalLeases)
        facts = self.facts()
        self.assertEqual(facts["failure"]["message"], "collect did not publish success")
        self.assertEqual(facts["cleanup_failures"], [{"type": "OSError", "message": "shutdown refused"}])
        (pending,) = facts["unresolved_ownership"]
        self.assertTrue(Path(pending["config"]).is_file())
        self.assertIn("evidence", pending)

    def test_a_verified_cleanup_still_fails_and_retains_the_root(self):
        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=True)
            raise RuntimeError("status observed a different task")

        def closed(pending, ledger, *, capture_root, disposal):
            ledger.remove(pending)
            return {"root_id": ROOT_ID, "tasks": {}}

        with self.core(dispatched), mock.patch.object(bootstrap, "shutdown_pending_private_supervisor", closed):
            self.assertRetained("candidate_bootstrap_failed")
        self.assertNotIn("unresolved_ownership", self.facts())
        self.assertNotIn("cleanup_failures", self.facts())

    def test_a_timed_out_command_records_its_stall_before_the_supervisor_shutdown(self):
        stderr = (b"delegate: waiting\n" + stall.STACK_DUMP_MARKER
                  + b"\nPC=0x0 m=0 sigcode=0\n\ngoroutine 1 gp=0x1 m=nil [select]:\nmain.waitForSupervisor(...)\n")
        table = ("   11     1 Ss   00:47 do_epoll_wait    /opt/brew/libexec/pueued\n"
                 "   12    10 S+   00:46 futex_wait_queue delegate\n"
                 "   13     1 S    01:00 -                unrelated tool\n")
        snapshot_before_shutdown = []

        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=True)
            raise subprocess.TimeoutExpired(["delegate", "dispatch"], 45, output=b"", stderr=stderr)

        def closed(pending, ledger, *, capture_root, disposal):
            snapshot_before_shutdown.append("stall_snapshot" in self.facts())
            (Path(pending["config"]).parent / "after-shutdown").touch()
            ledger.remove(pending)
            return {"root_id": ROOT_ID, "tasks": {}}

        with self.core(dispatched), mock.patch.object(stall, "_process_table", return_value=table), \
                mock.patch.object(bootstrap, "shutdown_pending_private_supervisor", closed):
            self.assertRetained("candidate_bootstrap_failed")
        self.assertEqual(snapshot_before_shutdown, [True])
        snapshot = self.facts()["stall_snapshot"]
        dump = stderr[stderr.index(b"SIGQUIT: quit"):]
        self.assertEqual(snapshot["stacks"], {"present": True, "bytes": len(dump), "truncated": False,
                                              "text": dump.decode("utf-8")})
        self.assertEqual(snapshot["processes"], {"entries": [
            {"pid": 11, "ppid": 1, "stat": "Ss", "elapsed": "00:47", "wchan": "do_epoll_wait", "command": "pueued"},
            {"pid": 12, "ppid": 10, "stat": "S+", "elapsed": "00:46", "wchan": "futex_wait_queue", "command": "delegate"},
        ], "truncated": False})
        listed = {entry["path"]: entry["kind"] for entry in snapshot["state_entries"]["entries"]}
        self.assertEqual(listed.get(".supervisor"), "directory")
        self.assertEqual(listed.get(str(Path(".supervisor") / "pueue.yml")), "file")
        self.assertNotIn(str(Path(".supervisor") / "after-shutdown"), listed)

    def test_a_command_the_reap_could_not_end_still_records_its_stall(self):
        table = "   11     1 D    00:52 jbd2_log_wait_commit /opt/brew/libexec/pueued\n"

        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=True)
            timeout = subprocess.TimeoutExpired(["delegate", "dispatch"], 45)
            setattr(timeout, "process_pid", 4242)  # the capture owner binds this attribute at runtime
            raise RuntimeError("private control command cleanup failed") from timeout

        def closed(pending, ledger, *, capture_root, disposal):
            ledger.remove(pending)
            return {"root_id": ROOT_ID, "tasks": {}}

        with self.core(dispatched), mock.patch.object(stall, "_process_table", return_value=table), \
                mock.patch.object(bootstrap, "shutdown_pending_private_supervisor", closed):
            self.assertRetained("candidate_bootstrap_failed")
        snapshot = self.facts()["stall_snapshot"]
        self.assertEqual(snapshot["stacks"], {"present": False})
        self.assertEqual(snapshot["processes"], {"entries": [
            {"pid": 11, "ppid": 1, "stat": "D", "elapsed": "00:52", "wchan": "jbd2_log_wait_commit", "command": "pueued"},
        ], "truncated": False})
        self.assertEqual(snapshot["direct_process_pid"], 4242)
        self.assertIn("entries", snapshot["state_entries"])

    def test_an_interrupted_snapshot_still_records_every_pending_supervisor(self):
        interrupt = KeyboardInterrupt()

        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=True)
            raise subprocess.TimeoutExpired(["delegate", "dispatch"], 45, stderr=b"")

        with self.core(dispatched), mock.patch.object(stall, "_process_table", side_effect=interrupt), \
                mock.patch.object(bootstrap, "shutdown_pending_private_supervisor") as closer, \
                self.assertRaises(KeyboardInterrupt) as caught:
            self.probe(self.target)
        self.assertIs(caught.exception, interrupt)
        closer.assert_not_called()
        self.assertEqual(len(self.facts()["unresolved_ownership"]), 1)
        self.assertTrue(self.locations["bootstrap_root"].is_dir())

    def test_a_failure_that_is_not_a_timeout_records_no_stall(self):
        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=True)
            raise RuntimeError("status observed a different task")

        def closed(pending, ledger, *, capture_root, disposal):
            ledger.remove(pending)
            return {"root_id": ROOT_ID, "tasks": {}}

        with self.core(dispatched), mock.patch.object(stall, "_process_table") as table, \
                mock.patch.object(bootstrap, "shutdown_pending_private_supervisor", closed):
            self.assertRetained("candidate_bootstrap_failed")
        table.assert_not_called()
        self.assertNotIn("stall_snapshot", self.facts())

    def test_an_interruption_escapes_unchanged_without_shutdown_and_keeps_the_record(self):
        interrupt = KeyboardInterrupt()

        def dispatched(installed, ledger):
            self.pending(installed, ledger, config=False)
            raise interrupt

        with self.core(dispatched), mock.patch.object(bootstrap, "shutdown_pending_private_supervisor") as closer, \
                self.assertRaises(KeyboardInterrupt) as caught:
            self.probe(self.target)
        self.assertIs(caught.exception, interrupt)
        closer.assert_not_called()
        self.assertEqual(self.facts()["status"], "interrupted")
        self.assertEqual(len(self.facts()["unresolved_ownership"]), 1)
        self.assertTrue(self.locations["bootstrap_root"].is_dir())


if __name__ == "__main__":
    unittest.main()
