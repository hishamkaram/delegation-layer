"""Installer behavior with and without explicit trust."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.brew.fixture import FORMULA, LEGACY_COMMANDS, BrewCase


class TrustTest(BrewCase):
    """Current Brew trusts only the exact validated formula, in the private HOME, before the cache query."""

    def observe_or_fail(self):
        try:
            return self.observe()
        except VerificationError as error:
            self.fail(f"current Homebrew observation failed: {error.code} at {error.stage}")

    def test_the_exact_formula_is_trusted_in_the_private_home_after_validation_and_before_the_cache(self):
        self.observe_or_fail()
        calls = self.recording.brew_calls()
        names = [name for name, _argv, _env in calls]
        argv = {name: argv for name, argv, _env in calls}
        spec = self.receipt["candidate_brew"]["spec"]
        self.assertEqual(argv["candidate-brew-commands"], [str(self.brew), "commands", "--quiet"])
        self.assertEqual(argv["candidate-brew-trust"], [str(self.brew), "trust", "--formula", spec])
        self.assertLess(names.index("candidate-brew-commands"), names.index("candidate-brew-tap-new"))
        self.assertEqual(names[names.index("candidate-brew-tap-repository") + 1:][:2],
                         ["candidate-brew-trust", "candidate-brew-cache-path"])
        self.assertEqual([name for name in names if "trust" in name], ["candidate-brew-trust"])
        self.assertFalse(any("--version" in arguments or "--tap" in arguments for arguments in argv.values()))
        homes = {env["HOME"] for _name, _argv, env in calls}
        self.assertEqual(len(homes), 1)
        (home,) = homes
        self.assertTrue(Path(home).is_relative_to(self.layout.root))
        self.assertEqual(self.trusted, {home: {spec}})
        self.assertEqual(self.receipt["candidate_brew"].get("trust"), "formula")

    def test_legacy_brew_without_trust_installs_without_a_trust_call(self):
        self.commands = LEGACY_COMMANDS
        self.observe_or_fail()
        self.assertNotIn("candidate-brew-trust", self.recording.names())
        self.assertEqual(self.receipt["candidate_brew"].get("trust"), "not-advertised")
        self.assertEqual(self.trusted, {})

    def test_an_unusable_command_inventory_stops_before_the_tap_cache_or_install(self):
        def failed(argv, env):
            raise VerificationError("command_failed", "candidate-brew-commands")

        cases = {"failed": (failed, "command_failed"), "empty": (b"", "homebrew_commands_invalid"),
                 "undecodable": (b"install\ntap-new\n\xff\n", "homebrew_commands_invalid"),
                 "no tap-new": (b"install\ntrust\n", "homebrew_commands_invalid"),
                 "no install": (b"installer\ntap-new\ntrust\n", "homebrew_commands_invalid")}
        for label, (reply, code) in cases.items():
            with self.subTest(label):
                self.tearDown_case()
                self.recording.overrides["candidate-brew-commands"] = (
                    reply if callable(reply) else lambda argv, env, reply=reply: reply)
                self.assertCode(code)
                self.assertEqual(self.recording.names()[-1], "candidate-brew-commands")
                self.assertFalse(self.tap_dir.exists())

    def test_a_trust_fault_stops_before_the_cache_and_install_and_keeps_the_tap(self):
        def refused(argv, env):
            raise VerificationError("command_failed", "candidate-brew-trust")

        self.recording.overrides["candidate-brew-trust"] = refused
        self.assertCode("command_failed")
        self.assertEqual(self.recording.names()[-1], "candidate-brew-trust")
        self.assertEqual(self.receipt["candidate_brew"].get("trust"), "pending")
        self.assertEqual((self.tap_dir / "Formula" / "delegation-layer.rb").read_bytes(), FORMULA)


if __name__ == "__main__":
    unittest.main()
