"""Settle owned file descriptors once without hiding an earlier failure."""

from collections.abc import Generator
from contextlib import contextmanager
import os


def close_owned(*descriptors: int, primary: BaseException | None = None) -> None:
    """Close live pins in order. A failed close never authorizes retry by number."""
    failure = primary
    for descriptor in descriptors:
        if descriptor < 0:
            continue
        try:
            os.close(descriptor)
        except BaseException as error:
            if failure is None:
                failure = error
            else:
                failure.add_note(f"descriptor close failed: {type(error).__name__}: {error}")
    if primary is None and failure is not None:
        raise failure


@contextmanager
def closing_owned(*descriptors: int) -> Generator[None, None, None]:
    """Settle pins held throughout a single operation, preserving its failure."""
    try:
        yield
    except BaseException as error:
        close_owned(*descriptors, primary=error)
        raise
    else:
        close_owned(*descriptors)
