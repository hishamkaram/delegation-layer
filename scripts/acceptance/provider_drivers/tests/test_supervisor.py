"""Protect a borrowed native supervisor parent through the real setup paths."""

import os
from pathlib import Path
import stat
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.directories.supervisor import prepare_parent
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.provider_drivers.agy import runner as agy
from scripts.acceptance.directories.privacy import shared_private_directory
from scripts.acceptance.provider_drivers.claude import runtime as claude
from scripts.acceptance.provider_drivers.codex import runner as codex
from scripts.acceptance.testing.resources import DirectoryPinOwner


class SupervisorParentTests(unittest.TestCase):
    def test_permission_change_refuses_replacement_without_chmodding_it(self):
        with tempfile.TemporaryDirectory(dir=Path.home()) as temporary:
            root = Path(temporary).resolve()
            for adopted in (True, False):
                with self.subTest(adopted=adopted):
                    parent = root / ("adopted" if adopted else "existing")
                    parent.mkdir()
                    child = parent / "child"
                    child.mkdir()
                    held = parent / "held"
                    chmod, fchmod = os.chmod, os.fchmod

                    def replace_during_permission_change(target, mode):
                        child.rename(held)
                        child.mkdir()
                        chmod(child, 0o755)
                        if isinstance(target, int):
                            return fchmod(target, mode)
                        return chmod(target, mode)

                    with (
                        patch.object(claude.tempfile, "mkdtemp", return_value=str(child)),
                        patch.object(os, "chmod", side_effect=replace_during_permission_change),
                        patch.object(os, "fchmod", side_effect=replace_during_permission_change),
                    ):
                        try:
                            if adopted:
                                claude.private_mkdtemp_under_parent(
                                    "child", "test", DirectoryPinOwner(self), parent)
                            else:
                                shared_private_directory(child, "test")
                        except RuntimeError as error:
                            self.assertRegex(str(error), "replaced|changed")
                        else:
                            self.assertEqual(stat.S_IMODE(child.stat().st_mode), 0o755)
                            self.fail("accepted the replacement directory")
                    self.assertEqual(stat.S_IMODE(child.stat().st_mode), 0o755)
                    self.assertEqual(stat.S_IMODE(held.stat().st_mode), 0o700)

    def test_replaced_linux_parent_cannot_change_the_replacement_permissions(self):
        with tempfile.TemporaryDirectory(dir=Path.home()) as temporary:
            root = Path(temporary).resolve()
            parent = root / "dedicated"
            parent.mkdir()
            held = root / "original"
            chmod = os.fchmod

            def replace_during_chmod(fd, mode):
                parent.rename(held)
                parent.mkdir()
                parent.chmod(0o755)
                chmod(fd, mode)

            with (
                patch.object(sys, "platform", "linux"),
                patch.object(os, "fchmod", side_effect=replace_during_chmod),
                self.assertRaisesRegex(AcceptanceFailure, "parent changed"),
            ):
                prepare_parent(parent)
            self.assertEqual(stat.S_IMODE(parent.stat().st_mode), 0o755)
            self.assertEqual(stat.S_IMODE(held.stat().st_mode), 0o700)

    def launch_to_allocation(self, runner, root, parent):
        if runner is agy:
            driver = agy.NativeRun.__new__(agy.NativeRun)
            driver.prepared = Mock(spec=agy.Prepared, state=root, data={})
            driver.output = root
            prepare = driver.setup
        else:
            driver = codex.CodexAcceptance.__new__(codex.CodexAcceptance)
            driver._pueue_ownership = DirectoryOwner()
            prepare = driver._prepare_pueue
        with (
            patch.object(sys, "platform", "darwin"),
            patch.object(runner, "PUEUE_PARENT", parent),
            patch.object(runner, "write_json"),
            patch.object(runner.tempfile, "mkdtemp", side_effect=OSError("child boundary")) as allocate,
        ):
            try:
                prepare()
            except OSError:
                allocate.assert_called_once()
                self.assertEqual(Path(allocate.call_args.kwargs["dir"]), parent)
                raise
            except AcceptanceFailure:
                allocate.assert_not_called()
                raise
            self.fail("unbounded native supervisor setup")

    def test_shared_parent_mode_and_identity_survive_each_driver(self):
        with tempfile.TemporaryDirectory(dir=Path.home()) as temporary:
            root = Path(temporary).resolve()
            for runner in (agy, codex):
                with self.subTest(driver=runner.__name__):
                    parent = root / runner.__name__
                    parent.mkdir()
                    parent.chmod(0o1777)
                    before = parent.stat()
                    with self.assertRaisesRegex(OSError, "child boundary"):
                        self.launch_to_allocation(runner, root, parent)
                    self.assertTrue(os.path.samestat(before, parent.stat()))
                    self.assertEqual(stat.S_IMODE(parent.stat().st_mode), 0o1777)
                    alias = root / ("alias-" + runner.__name__)
                    alias.symlink_to(parent, target_is_directory=True)
                    with self.assertRaises(AcceptanceFailure):
                        self.launch_to_allocation(runner, root, alias)
                    self.assertEqual(stat.S_IMODE(parent.stat().st_mode), 0o1777)
