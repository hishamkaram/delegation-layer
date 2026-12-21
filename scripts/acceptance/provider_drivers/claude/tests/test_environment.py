"""Preserve native account and runtime path ownership."""

from __future__ import annotations
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.paths import operations as paths_operations
from scripts.acceptance.provider_drivers.claude import runtime as claude_runtime
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.supervisor import pueue_parent_for_platform


class RuntimeEnvironmentTests(unittest.TestCase):
    def test_executable_alias_and_runtime_roots(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            target = root / "claude-real"
            target.write_bytes(b"#!/bin/sh\n")
            target.chmod(0o700)
            alias = root / "claude"
            alias.symlink_to(target)
            self.assertEqual(claude_runtime.resolve_executable(str(alias), root / "unused", "claude"), target.resolve())
        with self.assertRaisesRegex(RuntimeError, "temporary roots"):
            paths_operations.reject_tmp(Path("/tmp/claude-evidence"), "evidence")
        environment = {"HOME": str(Path.home())}
        with self.assertRaisesRegex(RuntimeError, "runtime root"):
            claude_runtime.reject_runtime_roots(Path.home() / ".claude" / "sessions", "state", environment)

    def test_runtime_roots_scope_xdg_to_claude_and_split_lists(self):
        environment = {
            "HOME": "/fixture/home",
            "XDG_CONFIG_HOME": "/fixture/config:personal",
            "XDG_CONFIG_DIRS": os.pathsep.join(("/fixture/config-a", "/fixture/config-b")),
            "XDG_DATA_HOME": "/fixture/data",
            "XDG_DATA_DIRS": os.pathsep.join(("/fixture/data-a", "/fixture/data-b")),
            "XDG_STATE_HOME": "/fixture/state",
            "XDG_CACHE_HOME": "/fixture/cache",
            "XDG_RUNTIME_DIR": "/fixture/runtime",
            "CLAUDE_CONFIG_DIR": "/fixture/claude-config",
        }
        roots = claude_runtime.provider_runtime_roots(environment)
        for shared in ("/fixture/config:personal", "/fixture/config-a", "/fixture/config-b",
                       "/fixture/data", "/fixture/data-a", "/fixture/data-b",
                       "/fixture/state", "/fixture/cache", "/fixture/runtime"):
            self.assertNotIn(Path(shared), roots)
        for provider_root in ("/fixture/config:personal/claude", "/fixture/config-a/claude",
                              "/fixture/config-b/claude", "/fixture/data/claude",
                              "/fixture/data-a/claude", "/fixture/data-b/claude",
                              "/fixture/state/claude", "/fixture/cache/claude",
                              "/fixture/claude-config"):
            self.assertIn(Path(provider_root), roots)
        self.assertNotIn(Path("/fixture/config-a:/fixture/config-b"), roots)
        claude_runtime.reject_runtime_roots(Path("/fixture/config:personal/delegation-layer"), "state", environment)

    def test_live_parent_is_platform_specific_and_private_before_mkdtemp(self):
        home = Path("/Users/example")
        self.assertEqual(pueue_parent_for_platform("darwin", home), Path("/Users/Shared"))
        self.assertEqual(pueue_parent_for_platform("linux", home), home / ".dl-acceptance")
        with tempfile.TemporaryDirectory(dir=str(Path.home())) as temporary:
            root = Path(temporary)
            owner = DirectoryOwner()
            with patch.object(claude_runtime, "PUEUE_PARENT", root / "parent"):
                parent = claude_runtime.acceptance_temp_parent()
                child = claude_runtime.private_mkdtemp("claude-", "test acceptance directory", owner)
            self.assertEqual(parent, (root / "parent").resolve())
            self.assertEqual(child.directory.parent, parent)
            self.assertEqual(parent.stat().st_mode & 0o077, 0)
            owner.rollback()

    def test_private_mkdtemp_rolls_back_a_child_that_fails_validation(self):
        with tempfile.TemporaryDirectory(dir=str(Path.home())) as temporary:
            root = Path(temporary)
            parent = root / "parent"
            child = parent / "claude-failed"

            def allocate(**_kwargs):
                child.mkdir()
                return str(child)

            original_chmod = os.fchmod

            def fail_child_chmod(fd, mode):
                if child.exists() and os.path.samestat(os.fstat(fd), child.stat()):
                    raise OSError("injected validation failure")
                return original_chmod(fd, mode)

            with patch.object(claude_runtime, "PUEUE_PARENT", parent), \
                    patch.object(claude_runtime.tempfile, "mkdtemp", side_effect=allocate), \
                    patch.object(os, "fchmod", side_effect=fail_child_chmod):
                owner = DirectoryOwner()
                with self.assertRaisesRegex(OSError, "validation failure"):
                    claude_runtime.private_mkdtemp("claude-", "test acceptance directory", owner)
                owner.rollback()
            self.assertFalse(child.exists())
            self.assertTrue(parent.is_dir())

    def test_live_profile_environment_is_task_owned(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            home = root / "home"
            scratch = root / "tmp"
            inherited = {
                "HOME": "/real/user",
                "PATH": "/usr/bin",
                "USER": "fixture-user",
                "CLAUDE_CODE_COZY_TEAPOT": "relaxed",
                "ANTHROPIC_API_KEY": "ambient-secret",
                "XDG_CONFIG_HOME": "/real/config",
                "CLAUDE_CONFIG_DIR": "/real/claude-config",
                "DBUS_SESSION_BUS_ADDRESS": "unix:path=/real/run/bus",
                "TMPDIR": "/real/tmp",
            }
            isolated = claude_runtime.isolated_acceptance_environment(inherited, home, scratch)
            self.assertEqual(isolated["HOME"], str(home.resolve()))
            self.assertEqual(isolated["TMPDIR"], str(scratch.resolve()))
            self.assertEqual(isolated["TMP"], str(scratch.resolve()))
            self.assertEqual(isolated["TEMP"], str(scratch.resolve()))
            self.assertNotIn("CLAUDE_CODE_COZY_TEAPOT", isolated)
            self.assertNotIn("ANTHROPIC_API_KEY", isolated)
            self.assertNotIn("XDG_CONFIG_HOME", isolated)
            validation = claude_runtime.path_validation_environment(inherited)
            self.assertEqual(validation["HOME"], "/real/user")
            self.assertEqual(validation["TMPDIR"], "/real/tmp")
            self.assertNotIn("ANTHROPIC_API_KEY", validation)
            self.assertNotIn("CLAUDE_CODE_COZY_TEAPOT", validation)
            self.assertEqual(validation["XDG_CONFIG_HOME"], "/real/config")
            self.assertEqual(validation["CLAUDE_CONFIG_DIR"], "/real/claude-config")

    def test_native_account_environment_keeps_login_and_relocates_mutable_temp(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            home = root / "home"
            home.mkdir()
            scratch = root / "tmp"
            scratch.mkdir()
            inherited = {
                "HOME": "/real/user",
                "PATH": "/usr/bin",
                "USER": "fixture-user",
                "TMPDIR": "/real/tmp",
                "XDG_CONFIG_HOME": "/real/config",
                "CLAUDE_CONFIG_DIR": "/real/claude-config",
                "DBUS_SESSION_BUS_ADDRESS": "unix:path=/real/run/bus",
                "ANTHROPIC_API_KEY": "ambient-secret",
            }
            environment = claude_runtime.native_account_acceptance_environment(inherited, home, scratch)
            self.assertEqual(environment["HOME"], str(home.resolve()))
            self.assertEqual(environment["TMPDIR"], str(scratch.resolve()))
            self.assertEqual(environment["TMP"], str(scratch.resolve()))
            self.assertEqual(environment["TEMP"], str(scratch.resolve()))
            self.assertEqual(environment["XDG_CONFIG_HOME"], "/real/config")
            self.assertEqual(environment["CLAUDE_CONFIG_DIR"], "/real/claude-config")
            self.assertEqual(environment["DBUS_SESSION_BUS_ADDRESS"], "unix:path=/real/run/bus")
            self.assertNotIn("ANTHROPIC_API_KEY", environment)


if __name__ == "__main__":
    unittest.main()
