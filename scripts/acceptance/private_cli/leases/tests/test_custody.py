"""Validate custody view ownership and pending disposal."""

from pathlib import Path
import unittest
import unittest.mock
from unittest.mock import patch
import sys

repository_root = str(Path(__file__).resolve().parents[5])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.private_cli.noexec.tests.pool import create_private_pool_directory
from scripts.acceptance.private_cli.noexec.tests.pool import reported_as_another_user
from scripts.acceptance.private_cli.noexec import custody as noexec_state
from scripts.acceptance.private_cli.leases.tests.disposal import DisposalFixture
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_ID
from scripts.acceptance.private_cli.leases.tests.disposal import POOL_VIEWS
from scripts.acceptance.private_cli.leases.tests.disposal import _closure


class CustodyViewsTests(DisposalFixture):
    """The views directory and every owner entry beneath it must be private directories of this user."""

    def pending(self, pool):
        return noexec_state.custody_release_pending(_closure((pool, POOL_ID)), (self.state,))

    def views_of(self, name, owners=()):
        return self.pool(self.state / name, owners=owners) / POOL_VIEWS

    def test_private_views_read_ready_or_pending_and_0500_is_private(self):
        self.assertEqual(self.pending(self.pool(self.state / "empty")), ())
        held = self.pool(self.state / "held", owners=("owner",))
        self.assertEqual(self.pending(held), (str(held / POOL_VIEWS / "owner"),))
        read_only = self.views_of("read-only", owners=("owner",))
        (read_only / "owner").chmod(0o500)
        read_only.chmod(0o500)
        self.addCleanup(read_only.chmod, 0o700)
        self.assertEqual(self.pending(read_only.parent), (str(read_only / "owner"),))

    def test_missing_views_remains_a_fixture_layout_refusal(self):
        with self.assertRaisesRegex(RuntimeError, "fixture layout assertion failed"):
            self.pending(self.pool(self.state / "no-views", views=False))

    def test_shared_or_foreign_views_is_refused(self):
        message = "custody pool views is not a private directory of this user"
        for mode in (0o755, 0o750, 0o701):
            with self.subTest(mode=oct(mode)):
                views = self.views_of("views-%o" % mode)
                views.chmod(mode)
                self.assertRaisesRegex(RuntimeError, message, self.pending, views.parent)
        views = self.views_of("foreign-views")
        with reported_as_another_user(views):
            self.assertRaisesRegex(RuntimeError, message, self.pending, views.parent)

    def test_an_owner_entry_that_is_not_a_private_directory_of_this_user_is_refused(self):
        message = "custody pool view owner owner is not a private directory of this user"
        file_owner = self.views_of("file-owner")
        (file_owner / "owner").write_bytes(b"")
        symlinked_owner = self.views_of("symlinked-owner")
        (symlinked_owner / "owner").symlink_to(
            create_private_pool_directory(self.state / "owner-elsewhere"), target_is_directory=True)
        shared_owner = self.views_of("shared-owner", owners=("owner",))
        (shared_owner / "owner").chmod(0o750)
        for views in (file_owner, symlinked_owner, shared_owner):
            with self.subTest(views=views.parent.name):
                self.assertRaisesRegex(RuntimeError, message, self.pending, views.parent)
        foreign_owner = self.views_of("foreign-owner", owners=("owner",))
        with reported_as_another_user(foreign_owner / "owner"):
            self.assertRaisesRegex(RuntimeError, message, self.pending, foreign_owner.parent)

    def test_an_owner_released_after_listing_is_absent_but_another_read_fault_is_concrete(self):
        views = self.views_of("releasing", owners=("owner",))
        owner = views / "owner"
        real_lstat = Path.lstat

        def released_first(path):
            if path == owner:
                owner.rmdir()
            return real_lstat(path)

        with patch.object(Path, "lstat", released_first):
            self.assertEqual(self.pending(views.parent), ())
        create_private_pool_directory(owner)

        def denied(path):
            if path == owner:
                raise PermissionError(13, "Permission denied", str(path))
            return real_lstat(path)

        with patch.object(Path, "lstat", denied), \
                self.assertRaisesRegex(RuntimeError, "custody pool view owner owner is unreadable"):
            self.pending(views.parent)


if __name__ == "__main__":
    unittest.main()
