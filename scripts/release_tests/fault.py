"""Inject one selected child failure and remove retained trees only after proven closure."""

from __future__ import annotations

from collections.abc import Callable
import contextlib
import io
from pathlib import Path
from typing import NotRequired, TypedDict, Unpack
import unittest

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.processes.control.contracts import OutputSink
from scripts.acceptance.processes.control.run import run_bounded_command


class CommandOptions(TypedDict):
    max_output: int
    capture: NotRequired[bool]
    capture_stderr: NotRequired[bool]
    timeout: NotRequired[float]
    cwd: NotRequired[Path | None]
    sink: NotRequired[OutputSink | None]


class ChildFault:
    """Times out each command ``matches`` selects without launching it; every other command runs for real.

    A delegated command returns only after the canonical process owner proved
    its child's closure, so ``launched`` and ``unclosed`` are the test's own
    proof of which children ran and that none can still write. A child that
    raises stays unclosed.
    """

    def __init__(self, matches: Callable[[list[str]], bool]):
        self.matches = matches
        self.faulted: list[list[str]] = []
        self.launched = 0
        self.unclosed = 0

    def __call__(self, argv: list[str], environment: dict[str, str], **options: Unpack[CommandOptions]) -> BoundedCommandResult:
        if self.matches(argv):
            self.faulted.append(argv)
            raise BoundedCommandError(CommandFailure.TIMEOUT)
        self.launched += 1
        self.unclosed += 1
        result = run_bounded_command(argv, environment, **options)
        self.unclosed -= 1
        return result


def settle_retained(case: unittest.TestCase, tree: FixtureTree, fault: ChildFault, resources: tuple[Path, ...]) -> None:
    """The tree keeps every resource after an unproven child; only the test's own proof then removes it."""
    with contextlib.redirect_stderr(io.StringIO()):
        case.assertFalse(tree.dispose())
    for path in resources:
        case.assertTrue(path.exists(), path)
    # The proof: the one faulted read never launched, and every launched child closed.
    case.assertEqual((len(fault.faulted), fault.unclosed), (1, 0))
    tree.remove_retained()
    case.assertFalse(tree.root.exists())
