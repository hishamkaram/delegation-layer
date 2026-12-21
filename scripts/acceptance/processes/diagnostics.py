"""Preserve secondary cleanup faults on the original process failure."""

from collections.abc import Sequence


def note_cleanup_failures(error: BaseException, failures: Sequence[tuple[str, BaseException]]) -> None:
    for label, failure in failures:
        error.add_note("%s failed: %s: %s" % (label, type(failure).__name__, failure))
