"""Exercise the real serialization test method under early writer failures."""

from __future__ import annotations

from collections.abc import Callable
import contextlib
import io
from pathlib import Path
import subprocess
import sys
import threading
import unittest
from unittest.mock import Mock, patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.evidence.source import VerificationError
from scripts.acceptance.testing.resources import open_descriptors
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.release_tests.archive import test_serialization as serialization
from scripts.release_verification import storage as receipt_files
from scripts.release_tests.archive.start import StartFault


class SerializationThreadClosureTests(unittest.TestCase):
    """The serialization test closes every writer thread it started before its receipt patch ends.

    Each control runs the real test method in a private fixture. Every child start is refused, so
    no real child exists; each writer finishes the verifier, then waits on ``hold``. Recorded
    threads are released and joined independently before the fixture is torn down, and a retained
    tree is removed only after none is alive and nothing launched. A raising join is a controlled
    interrupt from the recorded thread class, which leaves its writer held for the oracle.
    """

    METHOD = "test_release_receipt_serializes_replay_through_terminal_publication"
    STAGE = "release-fixture-thread-join"

    def setUp(self):
        self.baseline = open_descriptors()
        self.hold = threading.Event()
        self.threads: list[threading.Thread] = []
        self.joins: list[tuple[str, float | None]] = []
        self.patched_when_finished: dict[str, bool] = {}
        self.expire_joins = False
        self.join_faults: dict[str, BaseException] = {}
        self.observed: tuple[BaseException | None, ...] = ()

    def recording_thread(self) -> type[threading.Thread]:
        """A real thread class that records each start and join; a faulted or expired join returns at once."""
        control, real = self, threading.Thread

        class Recorded(real):
            def start(self) -> None:
                super().start()
                control.threads.append(self)

            def join(self, timeout: float | None = None) -> None:
                control.joins.append((self.name, timeout))
                if self.name in control.join_faults:
                    raise control.join_faults[self.name]
                if not control.expire_joins:
                    super().join(timeout)

        return Recorded

    def held_verify(self, fixture: serialization.ReceiptSerializationTests) -> Callable[[], int]:
        verify = fixture.verify

        def held() -> int:
            result = verify()
            self.patched_when_finished[threading.current_thread().name] = isinstance(
                receipt_files.write_receipt, Mock)
            self.hold.wait(30)
            return result

        return held

    def run_method(self, fixture: serialization.ReceiptSerializationTests, *,
                   early_failure: AssertionError | None = None) -> tuple[BaseException | None, list[str]]:
        """Run the real method; return what it raised and which recorded threads outlived it.

        ``observed`` keeps each owner's unresolved fact as the method left it, before the oracle.
        """
        patcher = patch.object(fixture, "verify", self.held_verify(fixture))
        patcher.start()
        self.addCleanup(patcher.stop)
        if early_failure is not None:
            fixture.assertTrue = Mock(side_effect=early_failure)
        fault = StartFault(lambda _argv: True, FileNotFoundError("refused fixture child"))
        raised: BaseException | None = None
        with contextlib.redirect_stderr(io.StringIO()), fixture.prepared():
            try:
                with patch.object(subprocess, "Popen", side_effect=fault), \
                        patch.object(threading, "Thread", self.recording_thread()):
                    try:
                        getattr(fixture, self.METHOD)()
                    except BaseException as error:
                        raised = error
                    self.observed = tuple(tree.unresolved for tree in (fixture.tree, *fixture.containing))
                    alive = [thread.name for thread in self.threads if thread.is_alive()]
            finally:
                self.hold.set()
                for thread in self.threads:
                    threading.Thread.join(thread, 30)
        self.assertEqual([thread.name for thread in self.threads if thread.is_alive()], [])
        self.assertEqual(fault.launched, [])
        return raised, alive

    def remove_after_closure(self, *trees: FixtureTree) -> None:
        """Every recorded thread was joined and no child launched; only then go the retained trees."""
        self.assertFalse(any(thread.is_alive() for thread in self.threads))
        for tree in trees:
            self.assertTrue(tree.root.is_dir(), f"{tree.label} must be retained until closure is proven")
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertFalse(tree.dispose())
            tree.remove_retained()
        self.assertEqual(open_descriptors(), self.baseline)

    def test_an_early_assertion_still_closes_every_started_thread_inside_the_patch(self):
        fixture = serialization.ReceiptSerializationTests()
        early = AssertionError("forced early assertion")
        self.hold.set()
        raised, alive = self.run_method(fixture, early_failure=early)
        self.assertIs(raised, early)
        self.assertEqual(alive, [], "an early assertion must not leave a started writer running")
        self.assertEqual([thread.name for thread in self.threads], ["release-first"])
        self.assertEqual([name for name, _timeout in self.joins], ["release-first"])
        self.assertEqual(self.patched_when_finished, {"release-first": True})
        self.assertIsNone(fixture.tree.unresolved)
        self.assertFalse(fixture.root.exists())
        self.assertEqual(open_descriptors(), self.baseline)

    def test_an_unproven_join_is_observed_on_both_owners_before_teardown(self):
        outer = FixtureTree.open(prefix="release-archive-thread-container", label="release archive thread container")
        self.addCleanup(outer.dispose)
        fixture = serialization.ReceiptSerializationTests(parent=outer.root, containing=(outer,))
        self.expire_joins = True
        raised, _alive = self.run_method(fixture)
        self.assertIsInstance(raised, VerificationError)
        assert isinstance(raised, VerificationError)
        self.assertEqual((raised.code, raised.stage), (CommandFailure.TIMEOUT.value, self.STAGE))
        self.assertIs(fixture.tree.unresolved, raised)
        self.assertIs(outer.unresolved, raised)
        self.assertTrue(all(timeout is not None for _name, timeout in self.joins), self.joins)
        self.remove_after_closure(fixture.tree, outer)

    def test_an_early_assertion_stays_primary_over_an_unproven_join(self):
        fixture = serialization.ReceiptSerializationTests()
        early = AssertionError("forced early assertion")
        self.expire_joins = True
        raised, _alive = self.run_method(fixture, early_failure=early)
        self.assertIs(raised, early)
        self.assertIsInstance(early.__cause__, VerificationError)
        self.assertIs(fixture.tree.unresolved, early.__cause__)
        self.remove_after_closure(fixture.tree)

    def placed_fixture(self) -> tuple[serialization.ReceiptSerializationTests, FixtureTree]:
        outer = FixtureTree.open(prefix="release-archive-join-container", label="release archive join container")
        self.addCleanup(outer.dispose)
        return serialization.ReceiptSerializationTests(parent=outer.root, containing=(outer,)), outer

    def test_one_join_fault_is_the_unresolved_fact_and_every_writer_is_joined(self):
        fixture, outer = self.placed_fixture()
        fault = KeyboardInterrupt("controlled join fault")
        self.join_faults["release-first"] = fault
        raised, _alive = self.run_method(fixture)
        self.assertIs(raised, fault)
        self.assertEqual(self.observed, (fault, fault), "both owners must observe the original join fault")
        self.assertEqual([name for name, _timeout in self.joins], ["release-first", "release-second"])
        self.remove_after_closure(fixture.tree, outer)

    def test_two_join_faults_are_one_group_on_both_owners_in_join_order(self):
        fixture, outer = self.placed_fixture()
        first, second = KeyboardInterrupt("first join fault"), KeyboardInterrupt("second join fault")
        self.join_faults.update({"release-first": first, "release-second": second})
        raised, _alive = self.run_method(fixture)
        self.assertIsInstance(raised, BaseExceptionGroup)
        assert isinstance(raised, BaseExceptionGroup)
        self.assertEqual(raised.exceptions, (first, second))
        self.assertEqual(self.observed, (raised, raised))
        self.remove_after_closure(fixture.tree, outer)

    def test_an_early_assertion_stays_primary_and_is_caused_by_the_join_fault(self):
        fixture, outer = self.placed_fixture()
        early, fault = AssertionError("forced early assertion"), KeyboardInterrupt("controlled join fault")
        self.join_faults["release-first"] = fault
        raised, _alive = self.run_method(fixture, early_failure=early)
        self.assertIs(raised, early)
        self.assertIs(early.__cause__, fault)
        self.assertEqual(self.observed, (fault, fault))
        self.remove_after_closure(fixture.tree, outer)


if __name__ == "__main__":
    unittest.main()
