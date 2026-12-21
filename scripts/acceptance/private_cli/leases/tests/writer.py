"""Finite FIFO writers release on the owning test's control pipe, even before a reader attaches."""

from contextlib import ExitStack
import errno
import os
import select
import sys
import time


def _attach(path: str) -> int | None:
    deadline = time.monotonic() + 30
    while True:
        try:
            return os.open(path, os.O_WRONLY | os.O_NONBLOCK)
        except FileNotFoundError:
            return None
        except OSError as error:
            if error.errno != errno.ENXIO:
                raise
        if select.select([sys.stdin], [], [], 0.01)[0]:
            return None
        if time.monotonic() >= deadline:
            raise TimeoutError("fixture FIFO reader never attached")


def main(mode: str, nonce: str, delay: str, *paths: str):
    if mode not in ("single", "cohort") or not paths or (mode == "single" and len(paths) != 1):
        raise ValueError("invalid FIFO fixture")
    with ExitStack() as pins:
        for path in paths:
            fd = _attach(path) if mode == "single" else os.open(path, os.O_RDWR | os.O_NONBLOCK)
            if fd is None:
                return
            pins.callback(os.close, fd)
            if delay != "0":
                time.sleep(float(delay))
            os.write(fd, f"{nonce}\t{os.getpid()}\n".encode())
        if not select.select([sys.stdin], [], [], 30)[0]:
            raise TimeoutError("fixture FIFO release not received")
        sys.stdin.buffer.read(1)


if __name__ == "__main__":
    main(*sys.argv[1:])
