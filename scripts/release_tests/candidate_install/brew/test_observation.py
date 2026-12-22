"""Observe the installed keg, onboarding and bootstrap."""

from __future__ import annotations

from dataclasses import replace
from pathlib import Path
import json
import shutil
import sys
import unittest
from unittest import mock

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.digests import sha
from scripts.release_verification.candidate_install import brew as brew_install
from scripts.release_verification.candidate_install.brew import observe_brew_install
from scripts.release_verification.candidate_install.probe import BootstrapTarget
from scripts.release_verification.installation import BINARIES
from scripts.release_verification.defaults import EXPECTED_DEFAULT_STATE
from scripts.release_verification.installation import installed_executables
from scripts.release_tests.candidate_install import accepted as fx
from scripts.release_tests.candidate_install.recording import SECRET, RecordingProbe, accepted_bootstrap
from scripts.release_tests.candidate_install.brew.fixture import VERSION, DARWIN, FORMULA, BrewCase


class ObservationTest(BrewCase):
    def test_fresh_install_observes_formula_cache_keg_linked_delegate_and_default_state(self):
        observation = self.observe()
        self.assertEqual(observation.channel, "brew")
        self.assertEqual((observation.requests, observation.skill_files), ((), 0))
        self.assertEqual(observation.installer_sha256, sha(FORMULA))
        self.assertEqual(observation.binaries.as_mapping(), {name: (self.keg / ("libexec" if name in {"pueue", "pueued"} else "bin") / name).resolve() for name in BINARIES})
        self.assertEqual((observation.delegate_version, observation.default_state), (VERSION, EXPECTED_DEFAULT_STATE))
        names = self.recording.names()
        self.assertEqual(names[:5], ["homebrew-prefix", "homebrew-taps", "homebrew-installed",
                                     "candidate-brew-commands", "candidate-brew-tap-new"])
        self.assertEqual(names[5:], [
            "candidate-brew-tap-repository", "candidate-brew-trust", "candidate-brew-cache-path",
            "candidate-brew-install", "candidate-brew-info", "candidate-brew-keg", "delegate-version", "pueue-version",
            "pueued-version",
            "delegate-providers", "delegate-capabilities", "delegate-default-supervisor-status",
            "candidate-brew-test"])
        argv = {name: argv for name, argv, _env in self.recording.calls}
        keg = self.keg.resolve()
        self.assertEqual(argv["pueue-version"][0], str(keg / "libexec" / "pueue"))
        self.assertEqual(argv["pueued-version"][0], str(keg / "libexec" / "pueued"))
        self.assertEqual(argv["delegate-default-supervisor-status"], ["delegate", "supervisor", "status", "--json"])
        self.assertEqual(argv["delegate-version"][0], "delegate")
        self.assertEqual(argv["candidate-brew-install"][1:],
                         ["install", "--build-from-source", "--formula", self.receipt["candidate_brew"]["spec"]])
        self.assertEqual((self.tap_dir / "Formula" / "delegation-layer.rb").read_bytes(), FORMULA)
        self.assertEqual(self.receipt["candidate_brew"]["cache"]["state"], "absent-seeded")
        self.assertEqual(self.receipt["default_path_observation"]["path_source"], "PATH")

    def test_onboarding_reuses_linked_delegate_before_bootstrap_without_reimplementing_libexec(self):
        events = []
        setup = mock.Mock()
        setup.fresh.side_effect = lambda: events.append("fresh")
        setup.verify_repeat.side_effect = lambda delegate: events.append("repeat") or {"repeat": "completed"}
        self.probe = RecordingProbe(lambda target: events.append("bootstrap") or accepted_bootstrap(target))
        ports = self.recording.ports()
        ports = replace(ports, which=lambda name: str(self.brew) if name == "brew" else shutil.which(name))
        with mock.patch.object(brew_install, "CandidateSetup", return_value=setup) as constructor:
            observation = observe_brew_install(
                self.request(), ports=ports, probe=self.probe, receipt=self.receipt,
                layout=self.layout, info=DARWIN, onboarding=True)
        self.assertEqual(events, ["fresh", "repeat", "bootstrap"])
        args, options = constructor.call_args
        self.assertEqual(args[6], self.prefix / "bin")
        self.assertIs(options["select_directory"], False)
        setup.verify_repeat.assert_called_once_with(self.keg / "bin" / "delegate")
        self.assertEqual(observation.onboarding, {"repeat": "completed"})
        self.assertEqual(self.probe.targets[0].supervisor_directory, self.keg / "libexec")

    def test_brew_children_are_credential_free_with_owned_cache_and_logs(self):
        self.observe()
        for name, _argv, env in self.recording.calls:
            self.assertNotIn("GH_TOKEN", env, name)
            self.assertNotIn(SECRET, json.dumps(env), name)
        brew_calls = self.recording.brew_calls()
        self.assertIn("candidate-brew-test", [name for name, _argv, _env in brew_calls])
        for name, _argv, env in brew_calls:
            self.assertNotIn("HOMEBREW_NO_INSTALL_FROM_API", env, name)
        env = next(env for name, _argv, env in self.recording.calls if name == "candidate-brew-install")
        for key in ("HOMEBREW_CACHE", "HOMEBREW_LOGS", "HOME"):
            self.assertTrue(Path(env[key]).is_relative_to(self.layout.root), key)

    def test_a_standalone_supervisor_pair_on_path_does_not_block_or_replace_keg_supervisors(self):
        for name in ("pueue", "pueued"):
            other = self.prefix / "bin" / name
            other.write_bytes(f"#!/bin/sh\nprintf '{name} 0.0.1\\n'\n".encode())
            other.chmod(0o755)
        self.observe()
        self.assertEqual(self.receipt["binaries"]["pueue"]["version"], "4.0.4")
        self.assertEqual(self.receipt["binaries"]["pueued"]["version"], "4.0.4")

    def test_the_probe_targets_the_linked_bin_and_the_keg_libexec_pair_before_brew_test(self):
        seen = []

        def observe(target):
            seen.append(self.recording.names())
            return accepted_bootstrap(target)

        self.probe = RecordingProbe(observe)
        observation = self.observe()
        keg = self.keg.resolve()
        expected = installed_executables({name: keg / ("libexec" if name in {"pueue", "pueued"} else "bin") / name for name in BINARIES})
        self.assertEqual(self.probe.targets, [BootstrapTarget(
            command_directory=self.prefix / "bin", delegate=keg / "bin" / "delegate",
            supervisor_directory=keg / "libexec", binaries=expected, homebrew_version=VERSION)])
        self.assertEqual(seen[0][-1], "delegate-default-supervisor-status")
        self.assertEqual(self.recording.names()[-1], "candidate-brew-test")
        runtime = Path("/fixture/home/.local/share/delegation-layer/installations/homebrew/releases") / (VERSION + "-candidate")
        self.assertEqual(observation.bootstrap, fx.bootstrap(replace(expected, delegate_run=runtime / "delegate-run",
                                                                      pueue=runtime / "pueue", pueued=runtime / "pueued")))

    def test_bootstrap_rejects_a_bypassed_managed_release(self):
        self.probe = RecordingProbe(lambda target: fx.bootstrap(target.binaries))
        self.assertCode("install_bootstrap_mismatch")
        self.assertNotIn("candidate-brew-test", self.recording.names())

    def test_a_turn_through_a_path_pair_instead_of_the_keg_pair_is_refused_before_brew_test(self):
        standalone = {}
        for name in ("pueue", "pueued"):
            other = self.prefix / "bin" / name
            standalone[name] = f"#!/bin/sh\nprintf '{name} 4.0.4\\n'\n# standalone\n".encode()
            other.write_bytes(standalone[name])
            other.chmod(0o755)
        self.probe = RecordingProbe(lambda target: fx.bootstrap(replace(
            accepted_bootstrap(target).binaries, pueue=self.prefix / "bin" / "pueue",
            pueued=self.prefix / "bin" / "pueued")))
        self.assertCode("install_bootstrap_mismatch")
        self.assertEqual(len(self.probe.targets), 1)
        self.assertNotIn("candidate-brew-test", self.recording.names())

    def test_compatible_in_place_keg_update_reaches_the_probe(self):
        self.binaries["pueued"] = b"#!/bin/sh\nprintf 'pueued 4.0.4\\n'\n# compatible update\n"
        observation = self.observe()
        self.assertEqual(observation.bootstrap.outcome, "committed")
        self.assertEqual(len(self.probe.targets), 1)

    def test_linked_delegate_must_resolve_to_the_verified_keg(self):
        def install_elsewhere(argv, env):
            self.brew_candidate_brew_install(argv, env)
            link = self.prefix / "bin" / "delegate"
            link.unlink()
            stray = self.outside / "delegate"
            stray.write_bytes(self.binaries["delegate"])
            stray.chmod(0o755)
            link.symlink_to(stray)
            return b""

        self.recording.overrides["candidate-brew-install"] = install_elsewhere
        self.assertCode("brew_linked_delegate_mismatch")
        self.assertNotIn("delegate-version", self.recording.names())


if __name__ == "__main__":
    unittest.main()
