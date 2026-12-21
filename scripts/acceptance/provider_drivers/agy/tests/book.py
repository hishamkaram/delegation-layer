"""Retain the process book and daemon observation until case cleanup."""

import os
from contextlib import contextmanager
import secrets
from pathlib import Path
import sys
import tempfile
import unittest
import scripts.acceptance.provider_drivers.agy.cli as gate

from scripts.acceptance.directories import operations as directories_operations
from scripts.acceptance.testing.fixture_cleanup import closing_preserving_primary
from scripts.acceptance.processes import operations as process_operations
from scripts.acceptance.provider_drivers.agy import process_capture as agy_process_capture


class ObservedDaemon(process_operations.Process):
    """An already observed handle for failure-policy tests; starts no process."""

    def __init__(self, result: dict[str, object] | None, pid: int = 0):
        self.observation = result
        self.identity = pid

    @property
    def pid(self) -> int:
        return self.identity

    def poll(self, deadline=None) -> dict[str, object] | None:
        return self.observation


class ProcessBookFixture(unittest.TestCase):
    @contextmanager
    def book_directory(self, *, prefix):
        parent = Path(tempfile.gettempdir()).resolve(strict=True)
        root = parent / (prefix + secrets.token_hex(6))
        owner = directories_operations.DirectoryOwner()
        owner.create("AGY process test fixture", root, parent)
        books = []

        def make_book(directory, environment=None):
            book = agy_process_capture.ProcessBook(
                directory, environment or os.environ.copy(), owner=owner)
            books.append(book)
            return book

        def close_books():
            failures = []
            for book in books:
                for process in book.entries:
                    try:
                        process.wait(10, expected=None)
                    except gate.AcceptanceFailure as error:
                        # Signal/capture/stdin failure cases deliberately assert the
                        # failed result. A recorded result still proves this exact
                        # child was waited and its capture streams closed.
                        if process.result is None or process.process is None or process.process.returncode is None:
                            failures.append(error)
                    except BaseException as error:
                        failures.append(error)
            if failures:
                try:
                    owner.release()
                except BaseException as error:
                    failures.append(error)
                print(f"AGY process test fixture retained: {root}", file=sys.stderr)
                raise BaseExceptionGroup("AGY test process closure unverified; fixture retained", failures)
            owner.rollback()

        with closing_preserving_primary(close_books):
            yield root, make_book
