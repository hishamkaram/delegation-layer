"""Child publication and ancestor cleanup must agree on the same directory identity."""

import os
from unittest.mock import Mock, patch

from scripts.acceptance.directories import operations as directories
from scripts.acceptance.directories.finalization import finalize_acceptance_artifacts
from scripts.acceptance.testing.ownership import OwnershipFixture
from scripts.acceptance.testing.resources import DirectoryPinOwner, open_descriptors


class DescendantTests(OwnershipFixture):
    def test_clear_preserves_exact_registered_roots_and_their_connecting_directories(self):
        before = open_descriptors()
        owner = DirectoryPinOwner(self)
        parent = owner.create("root", self.root / "root", self.root)
        sibling = owner.create("sibling", self.root / "sibling", self.root)
        direct = owner.create("direct", parent.directory / "direct", parent.directory)
        connector = parent.directory / "one" / "two"
        connector.mkdir(parents=True)
        first = owner.create("first", connector / "first", connector)
        second = owner.create("second", connector / "second", connector)
        grandchild = owner.create("nested", second.directory / "nested", second.directory)
        entries = (parent, sibling, direct, first, second, grandchild)
        preserved = [entry.directory for entry in entries] + [connector, connector.parent]
        identities = {path: path.stat() for path in preserved}
        for path in preserved:
            (path / "payload").write_text("ours")
            (path / "ordinary").mkdir()
            (path / "ordinary" / "leaf").write_text("ours")
        self.assertTrue(owner.clear())
        for path, identity in identities.items():
            self.assertTrue(path.is_dir(), path)
            self.assertTrue(os.path.samestat(path.stat(), identity))
            self.assertEqual(set(path.iterdir()), {child for child in preserved if child.parent == path})
        self.assertTrue(all(entry.consumed for entry in entries))
        self.assertEqual(open_descriptors(), before)

    def test_registered_connector_cannot_walk_above_the_owned_root(self):
        before = open_descriptors()
        container = self.root / "container"
        peer = container / "peer"
        peer.mkdir(parents=True)
        marker = peer / "foreign"
        marker.write_text("peer")
        owner = DirectoryPinOwner(self)
        outer = owner.create("root", container / "root", container)
        alias = outer.directory / ".." / peer.name
        child = owner.create("child", alias / "child", alias)
        with self.assertRaises(RuntimeError):
            owner.clear()
        self.assertTrue(marker.is_file())
        self.assertEqual(marker.read_text(), "peer")
        self.assertTrue(outer.directory.is_dir() and child.directory.is_dir())
        self.assertTrue(outer.consumed and child.consumed)
        self.assertEqual(open_descriptors(), before)

    def test_inverted_ancestry_is_rejected_before_consuming_any_transferred_pin(self):
        for operation in ("rollback", "finalize"):
            with self.subTest(operation=operation):
                before = open_descriptors()
                owner = DirectoryPinOwner(self)
                outer = owner.create("outer", self.root / operation, self.root)
                other = owner.create("other", self.root / (operation + "-other"), self.root)
                child = owner.create("child", outer.directory / "child", outer.directory)
                entries = owner.transfer()
                marker = child.directory / "payload"
                marker.write_text("ours")
                inverted = child, other, outer
                if operation == "rollback":
                    with self.assertRaisesRegex(RuntimeError, "creation order"):
                        directories.rollback_owned_directories(inverted)
                else:
                    output = self.root / "evidence"
                    output.mkdir()
                    self.assertFalse(finalize_acceptance_artifacts(output, True, inverted, True))
                    self.assertFalse((output / "cleanup.json").exists())
                for token in entries:
                    token.assert_live()
                self.assertEqual(marker.read_text(), "ours")
                self.assertTrue(directories.rollback_owned_directories(entries))
                self.assertTrue(all(token.consumed and not token.directory.exists() for token in entries))
                self.assertEqual(open_descriptors(), before)

    def test_rollback_checks_the_entire_transfer_before_removing_any_entry(self):
        first = Mock(spec=directories.OwnedDirectory, directory=self.root / "first")
        second = Mock(spec=directories.OwnedDirectory, directory=self.root / "second")
        duplicate = Mock(spec=directories.OwnedDirectory, directory=first.directory)
        for name, entries in (("invalid", (None, second)), ("duplicate", (first, duplicate))):
            with self.subTest(name=name), patch.object(directories, "remove_owned_directory") as remove:
                with self.assertRaises(RuntimeError):
                    directories.rollback_owned_directories(entries)
                remove.assert_not_called()
        with patch.object(directories, "remove_owned_directory") as remove:
            self.assertTrue(directories.rollback_owned_directories((first, second)))
            self.assertEqual([item.args for item in remove.call_args_list], [(second,), (first,)])

    def test_failed_transfer_of_independently_created_child_protects_the_exact_parent(self):
        before = open_descriptors()
        roots, children = DirectoryPinOwner(self), DirectoryPinOwner(self)
        parent = roots.create("parent", self.root / "parent", self.root)
        child = children.create("child", parent.directory / "child", parent.directory)
        child.directory.rename(self.root / "original")
        child.directory.mkdir()
        marker = child.directory / "foreign"
        marker.write_text("peer")
        with self.assertRaisesRegex(RuntimeError, "replaced"):
            children.transfer_child_to(parent)
        with self.assertRaises(RuntimeError):
            roots.rollback()
        self.assertEqual(marker.read_text(), "peer")
        self.assertTrue(child.consumed and parent.consumed)
        self.assertEqual(open_descriptors(), before)

    def test_creation_refuses_a_reopened_parent_before_publishing_any_child(self):
        for mode in ("supplied", "registered", "parents"):
            with self.subTest(mode=mode):
                before = open_descriptors()
                roots = DirectoryPinOwner(self)
                children = DirectoryPinOwner(self) if mode == "supplied" else roots
                parent = roots.create("parent", self.root / mode, self.root)
                moved = self.root / (mode + "-original")
                target = parent.directory / "child"
                publications = []
                open_parent = directories._open_parent_directory
                rename = directories._rename_noreplace

                def swap(path):
                    if path == parent.directory:
                        path.rename(moved)
                        path.mkdir()
                    return open_parent(path)

                def publish(source_fd, source, destination_fd, destination):
                    rename(source_fd, source, destination_fd, destination)
                    if destination == target.name:
                        publications.append(target)
                        (target / "foreign").write_text("peer")

                with patch.object(directories, "_open_parent_directory", side_effect=swap), \
                        patch.object(directories, "_rename_noreplace", side_effect=publish), \
                        self.assertRaisesRegex(RuntimeError, "parent.*(changed|replaced)"):
                    if mode == "supplied":
                        children.create_child("child", target, parent)
                    elif mode == "registered":
                        roots.create("child", target, parent.directory)
                    else:
                        roots.create("child", target, self.root, parents=True)
                if children is not roots:
                    children.rollback()
                with self.assertRaises(RuntimeError):
                    roots.rollback()
                self.assertTrue(moved.is_dir())
                self.assertEqual(publications, [])
                self.assertEqual(list(parent.directory.iterdir()), [])
                self.assertEqual(open_descriptors(), before)

    def mixed_registration(self):
        tree, supplied = DirectoryPinOwner(self), DirectoryPinOwner(self)
        outer = tree.create("outer", self.root / "outer", self.root)
        parent = supplied.create("parent", outer.directory / "parent", outer.directory)
        return tree, supplied, outer, parent

    def test_child_collision_restricts_both_supplied_and_registered_ancestors(self):
        before = open_descriptors()
        tree, supplied, outer, parent = self.mixed_registration()
        target = parent.directory / "child"
        target.mkdir()
        marker = target / "foreign"
        marker.write_text("peer")
        with self.assertRaises(FileExistsError):
            tree.create_child("child", target, parent)
        with self.assertRaises(RuntimeError):
            supplied.rollback()
        with self.assertRaises(RuntimeError):
            tree.rollback()
        self.assertEqual(marker.read_text(), "peer")
        self.assertTrue(parent.consumed and outer.consumed)
        self.assertEqual(open_descriptors(), before)

    def test_failed_clear_restricts_both_supplied_and_registered_ancestors(self):
        before = open_descriptors()
        tree, supplied, outer, parent = self.mixed_registration()
        child = tree.create_child("child", parent.directory / "child", parent)
        child.directory.rename(self.root / "original")
        child.directory.mkdir()
        marker = child.directory / "foreign"
        marker.write_text("peer")
        with self.assertRaisesRegex(RuntimeError, "replaced"):
            tree.clear()
        with self.assertRaises(RuntimeError):
            supplied.rollback()
        self.assertTrue(marker.is_file())
        self.assertEqual(marker.read_text(), "peer")
        self.assertTrue(parent.consumed and outer.consumed and child.consumed)
        self.assertEqual(open_descriptors(), before)

    def test_clear_refusal_protects_ancestors_and_still_clears_independent_roots(self):
        before = open_descriptors()
        owner = DirectoryPinOwner(self)
        other = owner.create("other", self.root / "other", self.root)
        (other.directory / "payload").write_text("ours")
        outer = owner.create("outer", self.root / "outer", self.root)
        inner = owner.create("inner", outer.directory / "inner", outer.directory)
        child = owner.create("child", inner.directory / "child", inner.directory)
        child.directory.rename(self.root / "original")
        child.directory.mkdir()
        sentinel = child.directory / "foreign"
        sentinel.write_text("peer")
        with self.assertRaisesRegex(RuntimeError, "replaced"):
            owner.clear()
        self.assertTrue(sentinel.is_file())
        self.assertEqual(sentinel.read_text(), "peer")
        self.assertEqual(list(other.directory.iterdir()), [])
        self.assertTrue(all(entry.consumed for entry in (other, outer, inner, child)))
        self.assertEqual(open_descriptors(), before)

    def test_failed_child_settlement_restricts_a_separate_parent_owner(self):
        for action in ("clear", "rollback", "transfer"):
            with self.subTest(action=action):
                before = open_descriptors()
                roots, children = DirectoryPinOwner(self), DirectoryPinOwner(self)
                parent = roots.create("parent", self.root / action, self.root)
                child = children.create_child("child", parent.directory / "child", parent)
                child.directory.rename(self.root / (action + "-original"))
                child.directory.mkdir()
                sentinel = child.directory / "foreign"
                sentinel.write_text("peer")
                with self.assertRaisesRegex(RuntimeError, "replaced"):
                    if action == "transfer":
                        children.transfer_child_to(parent)
                    elif action == "rollback":
                        children.rollback()
                    else:
                        children.clear()
                with self.assertRaises(RuntimeError):
                    roots.rollback()
                self.assertEqual(sentinel.read_text(), "peer")
                self.assertTrue(parent.consumed and child.consumed)
                self.assertEqual(open_descriptors(), before)

    def test_child_close_fault_protects_its_new_occupant_from_parent_clear(self):
        before = open_descriptors()
        owner = DirectoryPinOwner(self)
        parent = owner.create("parent", self.root / "parent", self.root)
        child = owner.create("child", parent.directory / "child", parent.directory)
        child_pin = child.directory_fd
        original = self.root / "original"
        sentinel = child.directory / "foreign"
        close = os.close

        def swap_on_close(descriptor):
            close(descriptor)
            if descriptor == child_pin and not original.exists():
                child.directory.rename(original)
                child.directory.mkdir()
                sentinel.write_text("peer")
                raise OSError("child close failed")

        with patch.object(os, "close", side_effect=swap_on_close), \
                self.assertRaisesRegex(RuntimeError, "child close failed"):
            owner.clear()
        self.assertTrue(sentinel.is_file())
        self.assertEqual(sentinel.read_text(), "peer")
        self.assertTrue(parent.consumed and child.consumed)
        self.assertEqual(open_descriptors(), before)

    def test_matching_child_can_transfer_and_rollback_its_contents_with_parent(self):
        before = open_descriptors()
        roots, children = DirectoryPinOwner(self), DirectoryPinOwner(self)
        parent = roots.create("parent", self.root / "parent", self.root)
        child = children.create_child("child", parent.directory / "child", parent)
        (child.directory / "payload").write_text("ours")
        children.transfer_child_to(parent)
        self.assertTrue(child.consumed)
        self.assertEqual((child.directory / "payload").read_text(), "ours")
        roots.rollback()
        self.assertFalse(parent.directory.exists())
        self.assertEqual(open_descriptors(), before)
