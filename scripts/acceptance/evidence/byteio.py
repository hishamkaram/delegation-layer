"""Complete writes to a borrowed descriptor. The caller owns sync and close."""

import errno
import os


def write_all(descriptor: int, data: bytes) -> None:
    """Write every byte of ``data`` to ``descriptor``; the caller maps the raw ``OSError``.

    A partial write continues with the rest. A write that reports no progress
    raises ``OSError(EIO)`` instead of looping forever.
    """
    view = memoryview(data)
    while view:
        written = os.write(descriptor, view)
        if written <= 0:
            raise OSError(errno.EIO, "write made no progress")
        view = view[written:]
