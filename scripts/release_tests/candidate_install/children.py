"""Associate observed child closures with the fixture trees they use."""

from __future__ import annotations

from collections.abc import Callable, Generator
import contextlib
from unittest import mock

from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.evidence import source as commands
from scripts.release_verification.transport import github


Launch = Callable[..., BoundedCommandResult]


def _observed(runner: Launch, *, tree: FixtureTree, dependencies: tuple[FixtureTree, ...]) -> Launch:
    def launch(argv: list[str], environment: dict[str, str], **options: object) -> BoundedCommandResult:
        return tree.observe_operation(lambda: runner(argv, environment, **options), dependencies=dependencies)
    return launch


@contextlib.contextmanager
def observed_children(tree: FixtureTree, *, dependencies: tuple[FixtureTree, ...] = ()) -> Generator[None, None, None]:
    """Each release child's original failure reaches ``tree`` and ``dependencies`` before any conversion.

    Release children launch through the canonical runner as bound in ``commands`` (ports, Git and
    the by-name default-path checks) and in ``github`` (GitHub API requests). Each binding, including
    a fault a test installed beneath it, is wrapped in place until the block exits.
    """
    with contextlib.ExitStack() as patches:
        for module in (commands, github):
            launch = _observed(module.run_bounded_command, tree=tree, dependencies=dependencies)
            patches.enter_context(mock.patch.object(module, "run_bounded_command", launch))
        yield
