"""Candidate command environment isolation."""

import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.acceptance.evidence.source import child_environment
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_build.expected import DECOY_VARIABLES


class EnvironmentTests(unittest.TestCase):
    def test_global_git_configuration_is_disabled_with_the_runtime_null_device(self):
        with patch.object(os, "devnull", "fixture-null-device"):
            environment = child_environment({"PATH": "/bin"})
        self.assertEqual(environment["GIT_CONFIG_GLOBAL"], "fixture-null-device")

    def test_child_environment_keeps_only_the_allowlist(self):
        environment = child_environment({"PATH": "/bin", "HOME": "/home/x", **DECOY_VARIABLES})
        self.assertFalse(set(environment) & set(DECOY_VARIABLES))
        self.assertEqual(set(environment), {"PATH", "HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM",
                                            "GIT_NO_REPLACE_OBJECTS", "GIT_TERMINAL_PROMPT", "GOTOOLCHAIN"})
        self.assertEqual(environment["GOTOOLCHAIN"], "local")
        self.assertEqual(environment["GIT_CONFIG_GLOBAL"], os.devnull)
        with self.assertRaises(VerificationError):
            child_environment({"HOME": "/home/x"})

    def test_replace_objects_stay_disabled_whatever_the_parent_sets(self):
        for parent in ({}, {"GIT_NO_REPLACE_OBJECTS": "0"}, {"GIT_NO_REPLACE_OBJECTS": ""}):
            with self.subTest(parent=parent):
                environment = child_environment({"PATH": "/bin", **parent})
                self.assertEqual(environment.get("GIT_NO_REPLACE_OBJECTS"), "1")


if __name__ == "__main__":
    unittest.main()
