"""Preseed, tap, host and installation refusals."""

from __future__ import annotations

import contextlib
import io
from pathlib import Path
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.processes.control import run as operations
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_verification.published import freshness as published_homebrew
from scripts.release_verification.candidate_install.brew import observe_brew_install
from scripts.release_verification.candidate_install.contract import CandidateFiles
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.prefixes import homebrew_prefixes
from scripts.release_tests.candidate_install.fixtures import REPO
from scripts.release_tests.candidate_install.distribution import REPO_ROOT, fake_binary
from scripts.release_tests.candidate_install.brew.fixture import VERSION, TAG, DARWIN, LINUX, UNSUPPORTED, BrewCase


class RefusalTest(BrewCase):
    def test_unusable_activation_material_is_refused_before_launch(self):
        for name in (self.archive.name, "delegate-release.json"):
            with self.subTest(name=name):
                self.tearDown_case()

                def changed(argv, env, name=name):
                    result = self.brew_candidate_brew_install(argv, env)
                    (self.keg / "libexec" / name).write_bytes(b"incorrect")
                    return result

                self.recording.overrides["candidate-brew-install"] = changed
                self.assertCode("homebrew_release_invalid")
                self.assertNotIn("delegate-version", self.recording.names())

    def test_non_fresh_homebrew_is_refused_before_the_tap_exists(self):
        self.recording.overrides["homebrew-installed"] = lambda argv, env: b"delegation-layer\n"
        self.assertCode("homebrew_not_fresh")
        self.assertNotIn("candidate-brew-tap-new", self.recording.names())
        self.assertFalse(self.tap_dir.exists())

    def test_cache_path_escapes_are_refused_before_any_directory_is_created(self):
        def link_out(argv, env):
            cache = Path(env["HOMEBREW_CACHE"])
            (cache / "link").symlink_to(self.outside, target_is_directory=True)
            return f"{cache / 'link' / 'nested' / 'x.tar.gz'}\n".encode()

        def link_file(argv, env):
            target = self.cache_file(env)
            target.parent.mkdir(parents=True)
            target.symlink_to(self.outside / "planted.tar.gz")
            return f"{target}\n".encode()

        cases = {
            "final symlink": link_file,
            "parent": lambda argv, env: f"{env['HOMEBREW_CACHE']}/../outside/nested/x.tar.gz\n".encode(),
            "root": lambda argv, env: f"{self.outside / 'nested' / 'x.tar.gz'}\n".encode(),
            "relative": lambda argv, env: b"downloads/x.tar.gz\n",
            "symlink": link_out,
        }
        for label, handler in cases.items():
            with self.subTest(label):
                self.tearDown_case()
                self.recording.overrides["candidate-brew-cache-path"] = handler
                self.assertCode("homebrew_cache_unexpected")
                self.assertNotIn("candidate-brew-install", self.recording.names())
                self.assertEqual(list(self.outside.iterdir()), [])

    def test_a_reset_after_an_unresolved_child_refuses_and_keeps_the_tap(self):
        injected = BoundedCommandError(CommandFailure.TERMINATION_TIMEOUT)

        def unconverted(receipt, name, argv, env, **options):
            raise injected

        self.recording.execute = unconverted
        refusal = AssertionError("no child may launch in a synthetic closure fault")
        with mock.patch.object(operations.subprocess, "Popen", mock.Mock(side_effect=refusal)) as launches:
            with self.assertRaises(BoundedCommandError):
                self.observe()
        self.assertIs(self.tree.unresolved, injected)
        # The proof: the synthetic fault launched nothing, so the retained tree may go once the case ends.
        self.assertEqual(launches.call_count, 0)

        def settle() -> None:
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertFalse(self.tree.dispose())
            self.tree.remove_retained()
        self.addCleanup(settle)
        layout = self.layout
        with self.assertRaises(AssertionError):
            self.tearDown_case()
        self.assertTrue((self.tap_dir / "Formula" / "delegation-layer.rb").is_file())
        self.assertIs(self.layout, layout)

    def test_existing_matching_cache_is_accepted_and_foreign_bytes_are_never_replaced(self):
        def preexisting(data):
            def handler(argv, env):
                target = self.cache_file(env)
                target.parent.mkdir(parents=True)
                target.write_bytes(data)
                return f"{target}\n".encode()
            return handler

        self.recording.overrides["candidate-brew-cache-path"] = preexisting(self.archive.read_bytes())
        self.observe()
        self.assertEqual(self.receipt["candidate_brew"]["cache"]["state"], "existing-matching")
        self.tearDown_case()
        self.recording.overrides["candidate-brew-cache-path"] = preexisting(b"foreign")
        self.assertCode("homebrew_cache_conflict")
        self.assertEqual(Path(self.receipt["candidate_brew"]["cache"]["path"]).read_bytes(), b"foreign")
        self.assertNotIn("candidate-brew-install", self.recording.names())

    def test_wrong_version_and_layout_are_refused(self):
        self.binaries["delegate"] = fake_binary("delegate", "0.0.1")
        self.assertCode("delegate_version_mismatch", self.request())
        self.assertEqual(self.receipt["delegate_build_identity"], {"version": "0.0.1"})
        self.tearDown_case()
        self.binaries["delegate"] = fake_binary("delegate", VERSION)
        self.recording.overrides["candidate-brew-info"] = lambda argv, env: self.brew_candidate_brew_info(
            ["x", "other/tap/delegation-layer"], env)
        self.assertCode("homebrew_version_mismatch")

    def test_changed_formula_or_archive_bytes_fail_the_observation(self):
        for label, target in (("formula", self.formula), ("archive", self.archive)):
            with self.subTest(label):
                self.tearDown_case()
                original = target.read_bytes()

                def tampering(argv, env, target=target):
                    target.write_bytes(target.read_bytes() + b"\n")
                    return b""

                self.recording.overrides["candidate-brew-test"] = tampering
                self.assertCode("candidate_file_changed")
                target.write_bytes(original)
                self.recording.overrides.clear()

    def test_malformed_keg_response_fails_typed_before_any_binary_is_exercised(self):
        keg = self.prefix / "opt" / "delegation-layer"
        cases = {
            "empty": b"", "blank": b"\n", "whitespace": b"  \t\n", "malformed utf-8": b"\xff\xfe\n",
            "valid first of two lines": f"{keg}\n{keg}\n".encode(),
        }
        for label, raw in cases.items():
            with self.subTest(label):
                self.tearDown_case()
                self.recording.overrides["candidate-brew-keg"] = lambda argv, env, raw=raw: raw
                with self.assertRaises(VerificationError) as caught:
                    self.observe()
                self.assertEqual((caught.exception.code, caught.exception.stage),
                                 ("candidate-brew-keg_invalid", "candidate-install-brew"))
                self.assertNotIn("delegate-version", self.recording.names())

    def test_formula_is_required_and_an_unsupported_os_is_refused_before_any_child(self):
        request = CandidateInstallRequest(TAG, REPO, REPO_ROOT / "install.sh", CandidateFiles(self.archive),
                                          ())
        self.assertCode("candidate_formula_missing", request)
        for info in (UNSUPPORTED, {"kernel": "6", "arch": "amd64"}):
            with self.subTest(info=info), self.assertRaises(VerificationError) as caught:
                observe_brew_install(self.request(), ports=self.recording.ports(), probe=self.probe,
                                     receipt=self.receipt, layout=self.layout, info=info)
            self.assertEqual((caught.exception.code, caught.exception.stage),
                             ("homebrew_host_unsupported", "homebrew-observe"))
        self.assertEqual(self.recording.calls, [])

    def test_a_prefix_of_the_other_os_is_refused_under_the_real_policy_before_the_tap_exists(self):
        for info, reported in ((LINUX, "/opt/homebrew"), (LINUX, "/usr/local"),
                               (DARWIN, "/home/linuxbrew/.linuxbrew")):
            with self.subTest(os=info["os"], prefix=reported):
                self.tearDown_case()
                self.recording.overrides["homebrew-prefix"] = lambda argv, env, reported=reported: (
                    f"{reported}\n".encode())
                with mock.patch.object(published_homebrew, "homebrew_prefixes", homebrew_prefixes):
                    with self.assertRaises(VerificationError) as caught:
                        observe_brew_install(self.request(), ports=self.recording.ports(), probe=self.probe,
                                             receipt=self.receipt, layout=self.layout, info=info)
                self.assertEqual(caught.exception.code, "homebrew_prefix_unsupported")
                self.assertEqual(self.recording.names(), ["homebrew-prefix"])
                self.assertFalse(self.tap_dir.exists())


if __name__ == "__main__":
    unittest.main()
