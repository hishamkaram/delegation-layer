"""Shell install and bootstrap through a local download shim."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path
import contextlib
import io
import json
import os
import shutil
import stat
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.candidate_install import fixtures as support
from scripts.release_tests.candidate_install import distribution, recording
from scripts.release_tests.candidate_install import accepted as fx
from scripts.acceptance.processes.environment import inherited_environment
from scripts.acceptance.processes.control.run import run_bounded_command
from scripts.release_verification.candidate_install.bootstrap import InstalledBootstrapProbe
from scripts.release_verification.candidate_install.channels import CHANNEL_SHELL
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.release_verification.candidate_install.downloads import RequestRecord
from scripts.release_verification.installation import BINARIES
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.installation import installed_executables


SHELL = (CHANNEL_SHELL,)


class ShellInstallTests(support.CandidateCase):
    def served(self, facts):
        urls = [f"https://github.com/{support.REPO}/releases/download/{self.tag}/{name}"
                for name in (Path(self.request().files.archive).name, "checksums.txt")]
        return tuple(RequestRecord("served", url) for url in urls)

    def assertRefused(self, code, request, *, channels=SHELL):
        with self.assertRaises(VerificationError) as caught:
            self.verify(request, channels=channels)
        self.assertEqual(caught.exception.code, code)
        return caught.exception

    def requests_log(self, channel=CHANNEL_SHELL):
        return (self.layout.root / channel / "shim-requests.log").read_text(encoding="utf-8").splitlines()

    def test_original_installer_installs_exact_binaries_from_exact_urls(self):
        facts = self.verify(self.request(), channels=SHELL)
        (install,) = facts.installs
        self.assertEqual(install.requests, self.served(facts))
        self.assertEqual(install.binaries.as_mapping(), {n: (self.layout.root / "shell" / "bin" / n).resolve() for n in BINARIES})
        self.assertEqual(install.delegate_version, self.tag[1:])
        self.assertEqual(install.default_state, ("absent", "not_initialized", "absent"))
        self.assertEqual({role for role, _ in facts.candidate_files}, {"archive", "checksums"})
        self.finish_workspace()

    def test_children_run_outside_checkout_with_scrubbed_environment_and_no_leaks(self):
        facts = self.verify(self.request(), channels=SHELL)
        self.assertTrue(self.recording.calls)
        for call in self.recording.calls:
            assert call.cwd is not None
            self.assertFalse(call.cwd.is_relative_to(distribution.REPO_ROOT), call.name)
            self.assertTrue(call.cwd.is_relative_to(self.layout.root), call.name)
            self.assertNotIn(recording.SECRET, json.dumps(call.env), call.name)
        installer = self.recording.calls[0]
        self.assertEqual(installer.env["DELEGATION_LAYER_VERSION"], self.tag)
        self.assertTrue(installer.env["PATH"].startswith(str(self.layout.root / "shell" / "shim")))
        for text in (json.dumps(self.receipt), json.dumps(facts.to_record())):
            self.assertNotIn(recording.SECRET, text)
        self.finish_workspace()

    def test_checksum_mismatch_is_refused_by_the_original_installer(self):
        self.assertRefused("command_failed", self.request(checksum="0" * 64))
        self.assertEqual([line.split("\t")[0] for line in self.requests_log()], ["served", "served"])
        self.assertFalse((self.layout.root / "shell" / "bin" / "delegate").exists())

    def test_compatible_executable_update_is_allowed(self):
        changed = {**self.binaries, "pueue": b"#!/bin/sh\nprintf 'pueue 9.9.9\\n'\n"}
        facts = self.verify(self.request(binaries=changed), channels=SHELL)
        self.assertEqual(facts.installs[0].bootstrap.outcome, "committed")

    def test_archive_missing_a_binary_installs_nothing(self):
        partial = {name: data for name, data in self.binaries.items() if name != "pueued"}
        self.assertRefused("command_failed", self.request(binaries=partial))
        self.assertFalse((self.layout.root / "shell" / "bin" / "delegate").exists())

    def test_unrecognized_url_is_denied_and_recorded(self):
        error = self.assertRefused("candidate_url_denied", self.request(repo="someone/else"))
        self.assertEqual(error.stage, "verify-requests")
        self.assertTrue(all(line.startswith("denied\t") for line in self.requests_log()))

    def test_candidate_file_changed_during_install_is_refused(self):
        request = self.request()
        checksums = request.files.checksums
        assert checksums is not None

        def tamper(_name: str) -> None:
            checksums.write_text("tampered\n")

        self.recording.after = tamper
        self.assertRefused("candidate_file_changed", request)

    def test_missing_prerequisite_is_explicit_and_unused_tools_are_not_required(self):
        self.recording.missing = frozenset({"sh"})
        self.assertRefused("sh_unavailable", self.request())
        self.recording.missing = frozenset({"npm", "node"})
        facts = self.verify(self.request(), channels=SHELL)
        self.assertEqual([item.channel for item in facts.installs], [CHANNEL_SHELL])
        self.finish_workspace()

    def test_invalid_requests_fail_before_any_child(self):
        for request, channels, code in (
            (self.request(repo="not a repo"), SHELL, "repository_invalid"),
            (self.request(), (), "candidate_channels_invalid"),
            (self.request(), ("cask",), "candidate_channels_invalid"),
            (self.request(), ("brew",), "candidate_formula_missing"),
            (self.request(), (CHANNEL_SHELL, CHANNEL_SHELL), "candidate_channels_invalid"),
        ):
            self.assertRefused(code, request, channels=channels)
        self.assertEqual(self.recording.calls, [])

    def test_interrupted_installer_preserves_signal_failure_and_cleans_only_owned_paths(self):
        request = self.request()
        assert request.files.checksums is not None
        real_tar, real_rm = shutil.which("tar"), shutil.which("rm")
        assert real_tar is not None and real_rm is not None
        self.assertEqual(request.installer, distribution.REPO_ROOT / "install.sh")
        fixture = self.root / "installer-fixture"
        build = self.tree.observe_operation(lambda: run_bounded_command(
            ["go", "test", "-c", "-buildvcs=false", "-o", str(fixture), "./internal/lifetime"],
            {**inherited_environment(), "GOTOOLCHAIN": "local", "CGO_ENABLED": "0"},
            capture=True, capture_stderr=True, timeout=900, max_output=1024 * 1024,
            cwd=distribution.REPO_ROOT), closure_required=True)
        self.assertEqual(build.exit_code, 0, build.stderr)
        cases = [(name, code, phase, False) for name, code in (("HUP", 129), ("INT", 130), ("TERM", 143))
                 for phase in ("curl", "install")]
        # Cleanup must finish even if another signal arrives while it removes a path.
        cases.append(("TERM", 143, "install", True))
        for name, code, phase, repeated in cases:
            self.require_resolved((self.tree,))
            with self.subTest(signal=name, phase=phase, repeated=repeated):
                case = self.root / f"signal-{name}-{phase}-{repeated}"
                shim, temporary, destination = (case / item for item in ("shim", "temporary", "bin"))
                for directory in (shim, temporary, destination):
                    directory.mkdir(parents=True)
                sentinel = destination / "user-file"
                sentinel.write_text("keep")
                programs = {
                    "ready": '''import os, select, sys
from pathlib import Path

def receive(count):
    if not select.select([3], [], [], 5)[0]:
        raise SystemExit("installer fixture gate timed out")
    value = os.read(3, count)
    if len(value) != count:
        raise SystemExit("installer fixture gate closed")
    return value

phase = sys.argv[1]
reply = receive(16) + phase.encode("ascii").ljust(8)
if os.write(4, reply) != len(reply) or receive(1) != b"+":
    raise SystemExit("installer interruption unconfirmed")
marker = "cleanup-interrupted" if phase == "cleanup" else "interrupted"
with (Path(os.environ["HOME"]) / marker).open("x") as receipt:
    receipt.write(phase)
''',
                    "curl": f"#!{sys.executable}\n" + '''import os, sys
from pathlib import Path
out = Path(sys.argv[sys.argv.index("-o") + 1])
source = "TEST_CHECKSUMS" if sys.argv[-1].endswith("/checksums.txt") else "TEST_ARCHIVE"
out.write_bytes(Path(os.environ[source]).read_bytes())
if source == "TEST_CHECKSUMS" and os.environ["TEST_INTERRUPT_COMMAND"] == "curl":
    os.execv(sys.executable, [sys.executable, "-I", os.environ["TEST_READY"], "curl"])
''',
                    # The final install step before Go activation is now the
                    # verified temporary extraction. Interrupt that handoff.
                    "tar": '''#!/bin/sh
"$TEST_REAL_TAR" "$@" || exit "$?"
if [ "$TEST_INTERRUPT_COMMAND" = install ]; then
  exec "$TEST_PYTHON" -I "$TEST_READY" install
fi
exit 0
''',
                    "rm": '''#!/bin/sh
if [ "$TEST_REPEAT_SIGNAL" = true ]; then
  case "$2" in
    "$TMPDIR"/*)
      [ -x "$2/delegate" ] || exit 1
      "$TEST_PYTHON" -I "$TEST_READY" cleanup || exit 1
      ;;
  esac
fi
exec "$TEST_REAL_RM" "$@"
''',
                }
                for command, source in programs.items():
                    path = shim / command
                    path.write_text(source)
                    path.chmod(0o755)
                environment = {
                    "PATH": str(shim) + os.pathsep + os.environ["PATH"], "HOME": str(case),
                    "TMPDIR": str(temporary), "DELEGATION_LAYER_VERSION": self.tag,
                    "DELEGATION_LAYER_INSTALL_DIR": str(destination),
                    "TEST_ARCHIVE": str(request.files.archive), "TEST_CHECKSUMS": str(request.files.checksums),
                    "TEST_REAL_TAR": real_tar, "TEST_REAL_RM": real_rm,
                    "TEST_PYTHON": sys.executable, "TEST_READY": str(shim / "ready"),
                }
                scenario = f"{name}-{phase}" + ("-cleanup" if repeated else "")
                result = self.tree.observe_operation(lambda: run_bounded_command(
                    [str(fixture), "--test-installer-interrupt", scenario], environment,
                    capture=True, capture_stderr=True,
                    timeout=10, max_output=16384, cwd=distribution.REPO_ROOT), closure_required=True)
                self.tree.observe_operation(
                    lambda: self.assertIn(b"installer child joined", result.stderr), closure_required=True)
                self.assertEqual((case / "interrupted").read_text(), phase)
                cleanup = case / "cleanup-interrupted"
                if repeated:
                    self.assertEqual(cleanup.read_text(), "cleanup")
                else:
                    self.assertFalse(cleanup.exists())
                self.assertEqual(result.exit_code, code, result.stderr)
                self.assertNotIn(b"Installed delegation-layer", result.output)
                self.assertEqual(list(temporary.iterdir()), [])
                self.assertEqual(list(destination.iterdir()), [sentinel])
                self.assertEqual(sentinel.read_text(), "keep")


class ShellBootstrapGateTests(support.CandidateCase):
    """The installed fixture turn gates acceptance after the version, catalog, hash and fresh-status checks."""

    def assertRefused(self, code, request):
        with self.assertRaises(VerificationError) as caught:
            self.verify(request, channels=SHELL)
        self.assertEqual(caught.exception.code, code)

    def default_path_children(self):
        """The by-name default-path children; they run through the receipt-recording command runner."""
        return [record["name"] for record in self.receipt["commands"]]

    def test_the_probe_runs_once_on_the_installed_layout_after_every_default_path_check(self):
        request = self.request()
        seen = []

        def observe(target):
            seen.append(self.default_path_children())
            return recording.accepted_bootstrap(target)

        self.probe = recording.RecordingProbe(observe)
        facts = self.verify(request, channels=SHELL)
        bin_dir = self.layout.root / "shell" / "bin"
        expected = installed_executables({name: (bin_dir / name).resolve() for name in BINARIES})
        self.assertEqual(self.probe.targets, [BootstrapTarget(
            command_directory=bin_dir, delegate=(bin_dir / "delegate").resolve(),
            supervisor_directory=(bin_dir / ".delegate-current").resolve(strict=True),
            binaries=expected)])
        self.assertEqual(seen, [self.default_path_children()])
        self.assertEqual(seen[0][-1], "delegate-default-supervisor-status")
        self.assertEqual(facts.installs[0].bootstrap, fx.bootstrap(expected))
        self.assertEqual(facts.to_record()["installs"][0]["bootstrap"], fx.bootstrap(expected).to_record())
        self.finish_workspace()

    def test_incompatible_delegate_protocol_refuses_before_the_probe(self):
        changed = {**self.binaries, "delegate": b"#!/bin/sh\nexit 9\n"}
        self.assertRefused("command_failed", self.request(binaries=changed))
        self.assertEqual(self.probe.targets, [])

    def test_a_decoy_pair_turn_fails_although_version_catalog_hashes_and_fresh_status_pass(self):
        self.probe = recording.RecordingProbe(lambda target: fx.bootstrap(
            replace(target.binaries, pueue=self.root / "foreign" / "pueue", pueued=self.root / "foreign" / "pueued")))
        self.assertRefused("install_bootstrap_mismatch", self.request())
        self.assertEqual(len(self.probe.targets), 1)
        self.assertTrue(self.default_path_children())

    def test_an_uncommitted_unclosed_or_foreign_runner_turn_fails(self):
        for field, value in (("outcome", "rejected"), ("worker_result", "wait-error"),
                             ("termination_cause", "budget"), ("scope_empty", False), ("shutdown", "pid-absent")):
            with self.subTest(field=field):
                self.probe = recording.RecordingProbe(
                    lambda target, field=field, value=value: replace(fx.bootstrap(target.binaries), **{field: value}))
                self.assertRefused("install_bootstrap_mismatch", self.request())
        self.probe = recording.RecordingProbe(lambda target: fx.bootstrap(replace(target.binaries, delegate_run=self.root / "foreign" / "delegate-run")))
        self.assertRefused("install_bootstrap_mismatch", self.request())

    def test_the_real_probe_refuses_the_version_only_delegate_and_retains_its_root(self):
        self.receipt["candidate_install"] = {}
        locations = {}
        real = InstalledBootstrapProbe(receipt=self.receipt, locations=locations, parent=self.root)
        self.probe = recording.RecordingProbe(
            lambda target: self.tree.observe_operation(lambda: real(target), closure_required=True))
        self.assertRefused("candidate_bootstrap_unresolved", self.request())
        facts = self.receipt["candidate_install"]["bootstrap"]
        root = locations["bootstrap_root"]
        self.assertEqual((facts["status"], facts["root"], facts["failure"]["type"]), ("failed", str(root), "RuntimeError"))
        self.assertIn("exit=8", facts["failure"]["message"])
        (pending,) = facts["unresolved_ownership"]
        self.assertEqual(len(pending["task_ids"]), 1)
        self.assertFalse(Path(pending["config"]).exists())
        self.assertTrue(root.is_dir())
        # The test's own proof: the shell stand-in exited 8 without a child and no supervisor config exists.
        dispatch = json.loads((root / "r" / "packaged-dispatch.json").read_text(encoding="utf-8"))
        self.assertEqual(dispatch["exit_code"], 8)
        self.assertEqual(dispatch["failure_class"], "nonzero_exit")
        self.assertEqual((dispatch["stdout_bytes"], dispatch["stderr_bytes"]), (0, 0))
        arguments = dispatch["arguments"]
        self.assertEqual(arguments[0], "dispatch")
        self.assertEqual(arguments[arguments.index("--id") + 1], pending["task_ids"][0])
        selected = self.layout.root / "shell" / "bin" / "delegate"
        self.assertEqual(selected.readlink(), selected.parent / ".delegate-current" / "delegate")
        self.assertEqual(selected.resolve(strict=True).parent.parent,
                         self.layout.home / ".local/share/delegation-layer/installations/shell/releases")
        metadata = selected.resolve(strict=True).lstat()
        self.assertTrue(stat.S_ISREG(metadata.st_mode))
        self.assertTrue(metadata.st_mode & 0o111)
        self.assertEqual(metadata.st_size, len(self.binaries["delegate"]))
        self.assertEqual(Path(facts["delegate"]).resolve(strict=True), selected.resolve(strict=True))
        self.assertEqual(self.probe.targets[0].delegate, selected.resolve(strict=True))
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertFalse(self.tree.dispose())
        self.tree.remove_retained()
        self.assertFalse(self.root.exists())


if __name__ == "__main__":
    unittest.main()
