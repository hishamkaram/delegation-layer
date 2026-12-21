"""Legacy placements retain their pool identity and directory checks."""

import os
from pathlib import Path
import tempfile
import unittest

from scripts.acceptance.private_cli.noexec.tests.pool import canonical_pool_marker
from scripts.acceptance.private_cli.noexec.tests.pool import create_private_pool_directory
from scripts.acceptance.private_cli.noexec.tests.pool import reported_as_another_user
from scripts.acceptance.private_cli.noexec.tests.pool import write_pool_marker
from scripts.acceptance.private_cli.noexec import custody as noexec_state
from scripts.acceptance.private_cli.noexec.tests.identities import INSPECTION, OTHER_TASK, POOL_A, POOL_B, TASK


class CustodyTree:
    """Real directories for recorded pools; the closure maps are plain published-record shapes."""

    def __init__(self, test):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-noexec-custody-")
        test.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.state = self.root / "noexec" / "state"
        self.execution = self.root / "execution"
        self.state.mkdir(parents=True)
        self.execution.mkdir()

    def pool(self, name, pool_id, parent=None, marker=True):
        root = create_private_pool_directory((parent or self.execution) / name)
        create_private_pool_directory(root / "views")
        if marker:
            write_pool_marker(root, canonical_pool_marker(pool_id))
        return root

    @staticmethod
    def registration(root, pool_id, overrides=None):
        record = {"version": 1, "pool_root": str(root), "pool_id": pool_id}
        record.update(overrides or {})
        return {"scope_kind": "process-group", "custody_placement": record}

    @staticmethod
    def closures(tasks, inspections):
        return {
            "root_id": "r" * 32,
            "tasks": {name: {"registration": registration} for name, registration in tasks.items()},
            "inspections": {name: {"registration": registration} for name, registration in inspections.items()},
        }

    def prove(self, closures):
        return noexec_state.custody_release_pending(closures, (self.state, self.execution))


class LegacyCustodyCleanupTests(unittest.TestCase):
    def setUp(self):
        self.tree = CustodyTree(self)
        self.pool_a = self.tree.pool("pool-a", POOL_A)
        self.pool_b = self.tree.pool("pool-b", POOL_B)
        self.good_task = self.tree.registration(self.pool_a, POOL_A)
        self.good_inspection = self.tree.registration(self.pool_b, POOL_B)

    def assert_refused(self, closures, pattern):
        with self.assertRaisesRegex(RuntimeError, pattern):
            self.tree.prove(closures)

    def test_each_legacy_pool_with_no_owner_views_is_released(self):
        self.assertEqual(self.tree.prove(
            self.tree.closures({TASK: self.good_task}, {INSPECTION: self.good_inspection})
        ), ())

    def test_shared_legacy_pools_still_validate_each_record(self):
        shared = self.tree.registration(self.pool_a, POOL_A)
        self.assertEqual(self.tree.prove(self.tree.closures({TASK: shared, OTHER_TASK: shared},
                                                          {INSPECTION: shared})), ())
        broken = self.tree.registration(self.pool_a, POOL_B)
        self.assert_refused(
            self.tree.closures({TASK: shared, OTHER_TASK: broken}, {INSPECTION: shared}),
            "conflicting identities",
        )

    def test_unplaced_or_unregistered_rows_need_no_legacy_cleanup(self):
        closures = self.tree.closures({TASK: self.good_task}, {INSPECTION: self.good_inspection})
        closures["inspections"][OTHER_TASK] = {"registration": None}
        closures["tasks"][OTHER_TASK] = {"registration": {"scope_kind": "process-group"}}
        self.assertEqual(self.tree.prove(closures), ())

    def test_legacy_cleanup_accepts_owned_state_and_execution_pools(self):
        self.assertEqual(self.tree.prove(
            self.tree.closures({TASK: self.tree.registration(self.pool_a, POOL_A)}, {
                INSPECTION: self.tree.registration(self.tree.pool(".custody", POOL_B, parent=self.tree.state), POOL_B)
            }),
        ), ())

    def test_a_pool_outside_or_equal_to_an_owned_root_is_refused(self):
        elsewhere = self.tree.pool("elsewhere", POOL_B, parent=self.tree.root)
        for root, pool_id in ((elsewhere, POOL_B), (self.tree.execution, POOL_B)):
            with self.subTest(root=root.name):
                write_pool_marker(root, canonical_pool_marker(pool_id))
                self.assert_refused(
                    self.tree.closures({TASK: self.tree.registration(root, pool_id)}, {INSPECTION: self.good_inspection}),
                    "task " + TASK + " custody pool is outside the fixture-owned roots",
                )

    def test_a_symlinked_alias_of_a_valid_pool_is_not_canonical(self):
        alias = self.tree.execution / "alias"
        alias.symlink_to(self.pool_a)
        self.assert_refused(
            self.tree.closures({TASK: self.tree.registration(alias, POOL_A)}, {INSPECTION: self.good_inspection}),
            "task " + TASK + " custody pool root is not canonical",
        )

    def test_a_missing_pool_or_marker_is_unreadable(self):
        missing = self.tree.execution / "missing"
        self.assert_refused(
            self.tree.closures({TASK: self.tree.registration(missing, POOL_A)}, {INSPECTION: self.good_inspection}),
            "task " + TASK + " custody pool or its comparison root is unreadable",
        )
        unmarked = self.tree.pool("unmarked", POOL_A, marker=False)
        self.assert_refused(
            self.tree.closures({TASK: self.tree.registration(unmarked, POOL_A)}, {INSPECTION: self.good_inspection}),
            "task " + TASK + " custody pool identity marker is unreadable",
        )

    def test_the_marker_must_name_the_registered_pool_id(self):
        self.assert_refused(
            self.tree.closures({TASK: self.tree.registration(self.pool_a, POOL_B)}, {INSPECTION: self.good_inspection}),
            "task " + TASK + " custody pool marker does not match its registration",
        )

    def prove_good(self):
        return self.tree.prove(self.tree.closures({TASK: self.good_task}, {INSPECTION: self.good_inspection}))

    def test_the_canonical_private_marker_is_accepted(self):
        self.assertEqual(self.prove_good(), ())

    def test_a_marker_that_is_not_the_canonical_version_one_record_is_refused(self):
        # Go's decodePoolIdentity accepts only its own json.Marshal bytes; json.loads accepts most of these.
        valid = canonical_pool_marker(POOL_A).decode()
        contents = {
            "other version": '{"version":2,"pool_id":"%s"}' % POOL_A,
            "unknown field": '{"version":1,"pool_id":"%s","x":1}' % POOL_A,
            "boolean version": '{"version":true,"pool_id":"%s"}' % POOL_A,
            "array": "[]",
            "duplicate key": '{"version":1,"version":1,"pool_id":"%s"}' % POOL_A,
            "duplicate id": '{"version":1,"pool_id":"%s","pool_id":"%s"}' % (POOL_B, POOL_A),
            "trailing newline": valid + "\n",
            "leading whitespace": " " + valid,
            "inner whitespace": '{"version": 1, "pool_id": "%s"}' % POOL_A,
            "reordered keys": '{"pool_id":"%s","version":1}' % POOL_A,
            "float version": '{"version":1.0,"pool_id":"%s"}' % POOL_A,
            "escaped id": '{"version":1,"pool_id":"\\u0061%s"}' % POOL_A[1:],
            "uppercase id": canonical_pool_marker(POOL_A.upper()).decode(),
            "short id": canonical_pool_marker("abc").decode(),
        }
        for name, content in contents.items():
            with self.subTest(name=name):
                write_pool_marker(self.pool_a, content.encode())
                self.assertRaisesRegex(
                    RuntimeError, "task " + TASK + " custody pool identity marker is not the canonical version 1 record",
                    self.prove_good)
        for name, content in {"not json": b"not json", "empty": b""}.items():
            with self.subTest(name=name):
                write_pool_marker(self.pool_a, content)
                self.assertRaisesRegex(RuntimeError, "task " + TASK + " custody pool identity marker is not JSON",
                                       self.prove_good)

    def test_a_marker_that_is_not_private_to_this_user_is_refused(self):
        for mode in (0o644, 0o640, 0o400, 0o700, 0o4600):
            with self.subTest(mode=oct(mode)):
                write_pool_marker(self.pool_a, canonical_pool_marker(POOL_A), mode)
                self.assertRaisesRegex(
                    RuntimeError, "task " + TASK + " custody pool identity marker has an unsafe owner or mode",
                    self.prove_good)
        write_pool_marker(self.pool_a, canonical_pool_marker(POOL_A))
        with reported_as_another_user(self.pool_a / ".identity"):
            self.assertRaisesRegex(
                RuntimeError, "task " + TASK + " custody pool identity marker has an unsafe owner or mode",
                self.prove_good)

    def test_a_pool_root_without_group_or_world_bits_is_accepted(self):
        for mode in (0o700, 0o500):
            with self.subTest(mode=oct(mode)):
                self.pool_a.chmod(mode)
                self.addCleanup(self.pool_a.chmod, 0o700)
                self.assertEqual(self.prove_good(), ())

    def test_a_pool_root_that_is_not_private_to_this_user_is_refused(self):
        message = "task " + TASK + " custody pool root is not a private directory of this user"
        for mode in (0o755, 0o750, 0o705, 0o701):
            with self.subTest(mode=oct(mode)):
                self.pool_a.chmod(mode)
                self.assertRaisesRegex(RuntimeError, message, self.prove_good)
        self.pool_a.chmod(0o700)
        with reported_as_another_user(self.pool_a):
            self.assertRaisesRegex(RuntimeError, message, self.prove_good)

    def test_an_oversized_directory_or_fifo_marker_is_not_a_bounded_regular_file(self):
        oversized = self.tree.pool("oversized", POOL_A, marker=False)
        write_pool_marker(oversized, canonical_pool_marker(POOL_A) + b" " * noexec_state.MAX_POOL_IDENTITY_BYTES)
        directory = self.tree.pool("directory", POOL_A, marker=False)
        (directory / ".identity").mkdir(mode=0o700)
        fifo = self.tree.pool("fifo", POOL_A, marker=False)
        os.mkfifo(fifo / ".identity", 0o600)
        for root in (oversized, directory, fifo):
            with self.subTest(root=root.name):
                self.assert_refused(
                    self.tree.closures({TASK: self.tree.registration(root, POOL_A)}, {INSPECTION: self.good_inspection}),
                    "task " + TASK + " custody pool identity marker is not a bounded regular file",
                )

    def test_a_symlinked_marker_is_not_a_regular_file(self):
        marker = self.pool_a / ".identity"
        target = self.tree.root / "target-marker"
        target.write_text(marker.read_text())
        marker.unlink()
        marker.symlink_to(target)
        self.assert_refused(
            self.tree.closures({TASK: self.good_task}, {INSPECTION: self.good_inspection}),
            "task " + TASK + " custody pool identity marker is not a bounded regular file",
        )

    def test_malformed_placements_are_refused_by_shape(self):
        shapes = {
            "version": ({"version": 2}, "version is unsupported"),
            "boolean version": ({"version": True}, "version is unsupported"),
            "extra field": ({"extra": "x"}, "unknown or missing fields"),
            "dot segment": ({"pool_root": str(self.pool_a.parent) + "/./pool-a"}, "not a clean absolute path"),
            "embedded NUL": ({"pool_root": str(self.pool_a) + "\x00"}, "not a clean absolute path"),
            "double leading slash": ({"pool_root": "/" + str(self.pool_a)}, "not a clean absolute path"),
            "uppercase id": ({"pool_id": POOL_A.upper()}, "pool id is not 64 lowercase hex"),
            "short id": ({"pool_id": "a" * 63}, "pool id is not 64 lowercase hex"),
            "relative root": ({"pool_root": "pool-a"}, "not a clean absolute path"),
            "parent segment": ({"pool_root": str(self.pool_a) + "/../pool-a"}, "not a clean absolute path"),
            "trailing separator": ({"pool_root": str(self.pool_a) + "/"}, "not a clean absolute path"),
            "numeric root": ({"pool_root": 7}, "pool root is not text"),
        }
        for name, (change, pattern) in shapes.items():
            with self.subTest(name=name):
                registration = self.tree.registration(self.pool_a, POOL_A, change)
                self.assert_refused(self.tree.closures({TASK: registration}, {INSPECTION: self.good_inspection}), pattern)


if __name__ == "__main__":
    unittest.main()
