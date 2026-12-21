"""Exercise a complete Actions artifact listing over bounded fake pages."""

from __future__ import annotations

from collections.abc import Sequence
from pathlib import Path
import sys
import unittest

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_verification.transport import actions, refusal
from scripts.acceptance.evidence.source import VerificationError


REPOSITORY = "owner/repo"
RUN_ID = 42


class FakeClient:
    """Answers the listing pages in order and records each endpoint with its reply bound."""

    def __init__(self, pages: Sequence[object]):
        self.pages = pages
        self.requests: list[tuple[str, int]] = []

    def json(self, endpoint: str, *, limit: int) -> object:
        self.requests.append((endpoint, limit))
        page = int(endpoint.rsplit("&page=", 1)[1])
        reply = self.pages[page - 1]
        if isinstance(reply, Exception):
            raise reply
        return reply


def rows(first: int, count: int) -> list[dict[str, object]]:
    return [{"id": first + index, "name": f"artifact-{first + index}"} for index in range(count)]


class ListingTests(unittest.TestCase):
    def listing(self, pages: Sequence[object]) -> tuple[list[dict[str, object]], FakeClient]:
        client = FakeClient(pages)
        return actions.list_run_artifacts(client, REPOSITORY, RUN_ID, reply_limit=1234), client

    def assertRefused(self, pages: Sequence[object], code: str) -> None:
        with self.assertRaises(VerificationError) as caught:
            self.listing(pages)
        self.assertEqual((caught.exception.code, caught.exception.stage), (code, refusal.STAGE))

    def test_every_page_is_read_until_the_stated_total_with_the_callers_reply_bound(self):
        found, client = self.listing([{"total_count": 101, "artifacts": rows(1, 100)},
                                      {"total_count": 101, "artifacts": rows(101, 1)}])
        self.assertEqual([row["id"] for row in found], list(range(1, 102)))
        self.assertEqual(client.requests, [
            (f"repos/{REPOSITORY}/actions/runs/{RUN_ID}/artifacts?per_page=100&page={page}", 1234)
            for page in (1, 2)])
        self.assertEqual(self.listing([{"total_count": 0, "artifacts": []}])[0], [])

    def test_an_unfinished_listing_refuses_as_incomplete_and_the_page_bound_holds(self):
        self.assertRefused([{"total_count": 2, "artifacts": rows(1, 1)}], actions.LISTING_INCOMPLETE)
        self.assertRefused([{"total_count": 150, "artifacts": rows(1, 100)},
                            {"total_count": 150, "artifacts": rows(101, 20)}], actions.LISTING_INCOMPLETE)
        self.assertRefused([{"total_count": 1001, "artifacts": rows(1, 100)}], actions.LISTING_INVALID)
        many = [{"total_count": 1000, "artifacts": rows(page * 100, 100)} for page in range(1, 11)]
        self.assertEqual(len(self.listing(many)[0]), 1000)

    def test_inconsistent_duplicated_or_malformed_listings_refuse_as_invalid(self):
        cases = {
            "duplicate id": [{"total_count": 2, "artifacts": [{"id": 1}, {"id": 1}]}],
            "duplicate across pages": [{"total_count": 101, "artifacts": rows(1, 100)},
                                       {"total_count": 101, "artifacts": [{"id": 1}]}],
            "total changed": [{"total_count": 101, "artifacts": rows(1, 100)},
                              {"total_count": 102, "artifacts": rows(101, 1)}],
            "boolean total": [{"total_count": True, "artifacts": [{"id": 1}]}],
            "text id": [{"total_count": 1, "artifacts": [{"id": "1"}]}],
            "zero id": [{"total_count": 1, "artifacts": [{"id": 0}]}],
            "row not object": [{"total_count": 1, "artifacts": [[1]]}],
            "reply not object": [[{"id": 1}]],
            "artifacts missing": [{"total_count": 1}],
            "oversized page": [{"total_count": 101, "artifacts": rows(1, 101)}],
        }
        for label, pages in cases.items():
            with self.subTest(label):
                self.assertRefused(pages, actions.LISTING_INVALID)

    def test_a_transport_failure_propagates_unchanged(self):
        failure = VerificationError("github_request_failed", "github-api")
        with self.assertRaises(VerificationError) as caught:
            self.listing([failure])
        self.assertIs(caught.exception, failure)
        self.assertIsNone(refusal.refusal_code(failure, {"github_request_failed": "translated"}))


if __name__ == "__main__":
    unittest.main()
