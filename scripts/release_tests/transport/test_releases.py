"""Find exact releases only after complete, bounded listings."""

from collections.abc import Sequence
import json
import unittest
from unittest.mock import patch

from scripts.acceptance.processes.control.contracts import BoundedCommandError
from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.processes.control.contracts import CommandFailure
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.transport import pages as transport_pages
from scripts.release_verification.transport.github import GitHubClient


class GitHubReleaseLookupTests(unittest.TestCase):
    def setUp(self):
        self.client = GitHubClient({"commands": []}, {})
        self.release = {"id": 17, "tag_name": "v1.2.3", "draft": True,
                        "prerelease": False}
        self.endpoint = "repos/owner/repo/releases?per_page=30&page=1"

    def test_draft_and_published_releases_use_listing_not_published_only_lookup(self):
        for draft in (True, False):
            with self.subTest(draft=draft):
                self.release["draft"] = draft
                with patch.object(self.client, "json", return_value=[self.release]) as request:
                    self.assertEqual(self.client.release("owner/repo", "v1.2.3"), self.release)
                request.assert_called_once_with(self.endpoint, limit=1 << 20)

    def test_release_on_later_page_is_found(self):
        unrelated = {"id": 18, "tag_name": "v9.9.9"}
        with patch.object(self.client, "json",
                          side_effect=[[unrelated] * 30, [self.release]]) as request:
            self.assertEqual(self.client.release("owner/repo", "v1.2.3"), self.release)
        self.assertEqual(request.call_count, 2)
        self.assertEqual(request.call_args.args[0],
                         "repos/owner/repo/releases?per_page=30&page=2")

    def test_exact_tag_is_required(self):
        rows = [{"id": 18, "tag_name": "v1.2.30"}]
        with patch.object(self.client, "json", return_value=rows):
            with self.assertRaisesRegex(VerificationError, "github_release_not_found"):
                self.client.release("owner/repo", "v1.2.3")

    def test_duplicate_match_across_pages_is_ambiguous(self):
        unrelated = {"id": 18, "tag_name": "v9.9.9"}
        first = [self.release] + [unrelated] * 29
        with patch.object(self.client, "json", side_effect=[first, [self.release]]):
            with self.assertRaisesRegex(VerificationError, "github_release_ambiguous"):
                self.client.release("owner/repo", "v1.2.3")

    def test_malformed_page_is_rejected(self):
        for rows in ({"releases": []}, [self.release] * 31, [None]):
            with self.subTest(rows=rows):
                with patch.object(self.client, "json", return_value=rows):
                    with self.assertRaises(VerificationError):
                        self.client.release("owner/repo", "v1.2.3")

    def test_match_requires_numeric_release_identity(self):
        for release_id in (True, "17", 0, -1, None):
            with self.subTest(release_id=release_id):
                row = {**self.release, "id": release_id}
                with patch.object(self.client, "json", return_value=[row]):
                    with self.assertRaisesRegex(VerificationError, "github_id_invalid"):
                        self.client.release("owner/repo", "v1.2.3")

    def test_pagination_exhaustion_cannot_accept_an_early_match(self):
        unrelated = {"id": 18, "tag_name": "v9.9.9"}
        first = [self.release] + [unrelated] * 29
        pages = [first] + [[unrelated] * 30] * 99
        with patch.object(self.client, "json", side_effect=pages) as request:
            with self.assertRaisesRegex(VerificationError, "github_releases_pagination_incomplete"):
                self.client.release("owner/repo", "v1.2.3")
        self.assertEqual(request.call_count, 100)

    def test_transport_error_is_reported_without_fallback(self):
        error = VerificationError("github_request_failed", "github-api")
        with patch.object(self.client, "json", side_effect=error) as request:
            with self.assertRaisesRegex(VerificationError, "github_request_failed"):
                self.client.release("owner/repo", "v1.2.3")
        request.assert_called_once_with(self.endpoint, limit=1 << 20)

    def test_realistic_metadata_history_fits_the_transport_page_budget(self):
        releases = [{"id": index + 1, "tag_name": f"v0.0.{index}",
                     "body": "x" * 11292} for index in range(95)]
        releases[0].update(self.release)
        observed = []

        def bounded(argv, _env, *, max_output, **_options):
            endpoint = next(value for value in argv if value.startswith("repos/"))
            fields = dict(value.split("=") for value in endpoint.split("?", 1)[1].split("&"))
            count, page = int(fields["per_page"]), int(fields["page"])
            rows = releases[(page - 1) * count:page * count]
            data = json.dumps(rows).encode()
            if len(data) > max_output:
                raise BoundedCommandError(CommandFailure.OUTPUT_EXCEEDED)
            observed.append((len(rows), len(data)))
            return BoundedCommandResult(0, data)

        with patch("scripts.release_verification.transport.github.run_bounded_command",
                   side_effect=bounded):
            self.assertEqual(self.client.release("owner/repo", "v1.2.3"), releases[0])
        self.assertEqual([count for count, _ in observed], [30, 30, 30, 5])
        self.assertTrue(all(size <= 1 << 20 for _, size in observed))

    def test_oversized_page_remains_an_explicit_transport_failure(self):
        error = BoundedCommandError(CommandFailure.OUTPUT_EXCEEDED)
        with patch("scripts.release_verification.transport.github.run_bounded_command",
                   side_effect=error) as request:
            with self.assertRaisesRegex(VerificationError, "command_output_exceeded"):
                self.client.release("owner/repo", "v1.2.3")
        request.assert_called_once()
        self.assertEqual(request.call_args.kwargs["max_output"], 1 << 20)


class GitHubReleaseListingTests(unittest.TestCase):
    """The shared release listing owns page shape and exhaustion; a consumer sees each row in order."""

    def setUp(self):
        self.client = GitHubClient({"commands": []}, {})

    def rows(self, page: int, count: int = 30) -> list[dict]:
        return [{"id": 1000 * page + n, "tag_name": f"v0.{page}.{n}"} for n in range(count)]

    def consume(self, pages: Sequence[object]) -> tuple[list[object], VerificationError | None, int]:
        """Every row the iterator yielded before it ended or refused, the refusal and the request count."""
        seen: list[object] = []
        with patch.object(self.client, "json", side_effect=pages) as request:
            try:
                for row in transport_pages.iter_releases(self.client, "owner/repo"):
                    seen.append(row)
            except VerificationError as error:
                return seen, error, request.call_count
        return seen, None, request.call_count

    def test_every_row_is_yielded_in_listing_order_until_a_short_page(self):
        pages = [self.rows(1), self.rows(2, 3)]
        seen, error, requests = self.consume(pages)
        self.assertEqual((seen, error, requests), (pages[0] + pages[1], None, 2))
        seen, error, requests = self.consume([[]])
        self.assertEqual((seen, error, requests), ([], None, 1))

    def test_a_late_malformed_page_refuses_after_the_earlier_rows(self):
        for late in ({"releases": []}, self.rows(2, 31), "rows"):
            with self.subTest(late=type(late).__name__):
                seen, error, requests = self.consume([self.rows(1), late])
                self.assertEqual(seen, self.rows(1))
                assert error is not None
                self.assertEqual((error.code, error.stage, requests),
                                 ("github_releases_invalid", "github-release", 2))

    def test_a_full_final_page_leaves_the_listing_incomplete(self):
        seen, error, requests = self.consume([self.rows(page) for page in range(1, 101)])
        self.assertEqual(len(seen), 3000)
        assert error is not None
        self.assertEqual((error.code, error.stage, requests),
                         ("github_releases_pagination_incomplete", "github-release", 100))

    def test_a_failed_page_read_is_never_the_end_of_the_listing(self):
        failure = VerificationError("github_request_failed", "github-api")
        seen, error, requests = self.consume([self.rows(1), failure])
        self.assertEqual((seen, error, requests), (self.rows(1), failure, 2))


if __name__ == "__main__":
    unittest.main()
