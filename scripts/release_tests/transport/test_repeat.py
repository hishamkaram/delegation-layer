"""A failed attempt is settled only by a later success of the same read."""

import unittest

from scripts.release_verification.transport.repeat import settled_attempts


def row(stage: str, attempt: int, category: str, *, retry: bool = False) -> dict:
    return {"stage": stage, "attempt": attempt, "category": category, "retry": retry}


class SettledAttemptTests(unittest.TestCase):
    def settled(self, *rows: object) -> set[str]:
        return set(settled_attempts({"github_source_reads": list(rows)}))

    def test_every_attempt_before_a_success_is_settled(self):
        self.assertEqual(self.settled(
            row("tag", 1, "connection_error", retry=True), row("tag", 2, "server_error", retry=True),
            row("tag", 3, "command_succeeded"), row("blob", 1, "command_succeeded")), {"tag", "tag-attempt-2"})

    def test_a_read_that_never_succeeded_settles_nothing(self):
        dropped = row("tag", 1, "connection_error", retry=True)
        for rows in ((), (dropped,), (dropped, row("tag", 2, "connection_error")),
                     (dropped, row("tag", 2, "command_fault")), (row("tag", 1, "permanent_http_error"),)):
            with self.subTest(rows=rows):
                self.assertEqual(self.settled(*rows), set())

    def test_rows_that_no_read_writes_settle_nothing(self):
        dropped = row("tag", 1, "connection_error", retry=True)
        for rows in ((dropped, row("blob", 2, "command_succeeded")), (dropped, row("tag", 1, "command_succeeded")),
                     (dropped, "tag"), (row("tag", 2, "connection_error", retry=True),)):
            with self.subTest(rows=rows):
                self.assertEqual(self.settled(*rows), set())
        self.assertEqual(settled_attempts({}), frozenset())
        self.assertEqual(settled_attempts({"github_source_reads": "tag"}), frozenset())


if __name__ == "__main__":
    unittest.main()
