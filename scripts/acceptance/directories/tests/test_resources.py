"""Directory fixture cleanup closes pins without changing tested artifacts."""

import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.testing.resources import DirectoryPinOwner
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.testing.resources import track_directory_pins


class DirectoryPinFixtureTests(unittest.TestCase):
    def manual_case(self) -> unittest.TestCase:
        """Drain the inner case even if an assertion prevents its explicit cleanup."""
        case = unittest.TestCase()
        self.addCleanup(lambda: self.assertTrue(case.doCleanups()))
        return case

    def test_adopted_tokens_are_closed_even_without_a_transfer(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            directory = root / "fixture"
            directory.mkdir()
            case = self.manual_case()
            owner = DirectoryPinOwner(case)
            token = owner.adopt_created("fixture", directory, root)
            descriptors = (token.parent_fd, token.directory_fd)
            self.assertTrue(case.doCleanups())
            self.assertTrue(directory.is_dir())
            for descriptor in descriptors:
                with self.assertRaises(OSError):
                    os.fstat(descriptor)

    def test_transferred_tokens_keep_their_identity_until_test_cleanup(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            case = self.manual_case()
            owner = DirectoryPinOwner(case)
            token = owner.create("fixture", root / "fixture", root)
            descriptors = (token.parent_fd, token.directory_fd)
            self.assertEqual(owner.transfer(), (token,))
            for descriptor in descriptors:
                os.fstat(descriptor)
            self.assertTrue(case.doCleanups())
            self.assertTrue(token.directory.is_dir())
            for descriptor in descriptors:
                with self.assertRaises(OSError):
                    os.fstat(descriptor)

    def test_created_tokens_are_closed_without_a_transfer(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            case = self.manual_case()
            owner = DirectoryPinOwner(case)
            token = owner.create("fixture", root / "fixture", root)
            # Retaining the token here lets a red helper still close its pins.
            track_directory_pins(self, (token,))
            descriptors = (token.parent_fd, token.directory_fd)
            self.assertTrue(case.doCleanups())
            self.assertTrue(token.directory.is_dir())
            for descriptor in descriptors:
                with self.assertRaises(OSError):
                    os.fstat(descriptor)

    def test_created_tokens_are_closed_when_a_test_assertion_fails_before_transfer(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            created, descriptors = [], []

            class FailingFixture(unittest.TestCase):
                def test_fails_before_transfer(inner):
                    owner = DirectoryPinOwner(inner)
                    token = owner.create("fixture", root / "fixture", root)
                    created.append(token)
                    descriptors.extend((token.parent_fd, token.directory_fd))
                    inner.fail("injected assertion failure")

            result = unittest.TestResult()
            FailingFixture("test_fails_before_transfer").run(result)
            track_directory_pins(self, created)
            self.assertEqual(len(result.failures), 1)
            self.assertEqual(result.errors, [])
            (token,) = created
            self.assertTrue(token.consumed)
            self.assertTrue(token.directory.is_dir())
            self.assertEqual(len(descriptors), 2)
            for descriptor in descriptors:
                with self.assertRaises(OSError):
                    os.fstat(descriptor)

    def test_failed_setup_releases_implicit_parent_and_provisional_child_pins(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        target = root / "parent" / "child"
        fault = OSError("child publication interrupted")
        sync = os.fsync

        def interrupt_child(descriptor):
            if target.is_dir():
                raise fault
            sync(descriptor)

        class FailingFixture(unittest.TestCase):
            def test_before_settlement(inner):
                owner = DirectoryPinOwner(inner)
                try:
                    with patch.object(os, "fsync", side_effect=interrupt_child), inner.assertRaises(OSError) as caught:
                        owner.create("fixture", target, root, parents=True)
                    inner.assertIs(caught.exception, fault)
                    inner.fail("injected assertion before settlement")
                finally:
                    # The outer case must also settle any pins a broken fixture leaves open.
                    track_directory_pins(self, owner._entries)

        before = open_descriptors()
        result = unittest.TestResult()
        FailingFixture("test_before_settlement").run(result)
        self.assertEqual(result.errors, [])
        self.assertEqual(len(result.failures), 1)
        self.assertIn("injected assertion before settlement", result.failures[0][1])
        self.assertTrue(target.is_dir())
        self.assertEqual(open_descriptors(), before)

    def test_child_fixture_releases_only_its_own_pins_before_transfer(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        parent = DirectoryPinOwner(self).create("fixture", root / "fixture", root)
        case = self.manual_case()
        child = DirectoryPinOwner(case).create_child("child", parent.directory / "child", parent)
        track_directory_pins(self, (child,))
        pins = child.parent_fd, child.directory_fd
        self.assertTrue(case.doCleanups())
        parent.assert_live()
        self.assertTrue(child.directory.is_dir())
        for pin in pins:
            with self.assertRaises(OSError):
                os.fstat(pin)

    def test_closes_pins_after_assertions_without_removing_the_directory(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            owner = DirectoryPinOwner(self)
            token = owner.create("fixture", root / "fixture", root)
            descriptors = (token.parent_fd, token.directory_fd)
            case = self.manual_case()
            track_directory_pins(case, (token,))
            (token.directory / "evidence").write_text("retained")
            for descriptor in descriptors:
                os.fstat(descriptor)
            self.assertTrue(case.doCleanups())
            self.assertEqual((token.directory / "evidence").read_text(), "retained")
            for descriptor in descriptors:
                with self.assertRaises(OSError):
                    os.fstat(descriptor)

    def test_already_consumed_tokens_cannot_close_another_live_authority(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            owner = DirectoryPinOwner(self)
            original = owner.create("first", root / "first", root)
            case = self.manual_case()
            track_directory_pins(case, (original, original))
            original.consume()
            replacement = owner.create("second", root / "second", root)
            try:
                self.assertTrue(case.doCleanups())
                os.fstat(replacement.parent_fd)
                os.fstat(replacement.directory_fd)
            finally:
                replacement.consume()

    def test_closes_pins_even_after_the_temporary_path_was_removed(self):
        case = self.manual_case()
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            owner = DirectoryPinOwner(self)
            token = owner.create("fixture", root / "fixture", root)
            descriptors = (token.parent_fd, token.directory_fd)
            track_directory_pins(case, (token,))
        self.assertFalse(token.directory.exists())
        self.assertTrue(case.doCleanups())
        for descriptor in descriptors:
            with self.assertRaises(OSError):
                os.fstat(descriptor)
