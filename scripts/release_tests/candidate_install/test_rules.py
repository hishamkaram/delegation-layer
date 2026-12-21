"""Validate install requests and permitted downloads."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[3])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_tests.candidate_install import fixtures as support
from scripts.release_verification.candidate_install import contract as rules
from scripts.release_verification.candidate_install import downloads as download_rules, package as package_command
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_tests.candidate_install.urls import ARCHIVE, CHECKSUMS


INFO = {"os": "Linux", "kernel": "6", "arch": "amd64"}


def request(**changes) -> rules.CandidateInstallRequest:
    values = {
        "tag": "v1.2.3", "repo": support.REPO, "installer": Path("/abs/install.sh"),
        "files": rules.CandidateFiles(Path("/abs/a.tar.gz"), Path("/abs/checksums.txt")),
        "skill": (),
    }
    values.update(changes)
    return rules.CandidateInstallRequest(**values)


class RuleTests(unittest.TestCase):
    def assertCode(self, code, call, *args):
        with self.assertRaises(VerificationError) as caught:
            call(*args)
        self.assertEqual(caught.exception.code, code)

    def test_release_urls_are_exact_for_repo_tag_and_platform(self):
        urls = download_rules.release_urls(request(), INFO)
        self.assertEqual(urls.expected(), (ARCHIVE, CHECKSUMS))

    def test_request_log_is_strict(self):
        self.assertEqual(download_rules.parse_request_log(b"served\tu1\ndenied\tu2\n"), (
            download_rules.RequestRecord("served", "u1"), download_rules.RequestRecord("denied", "u2")))
        for raw in (b"served\n", b"other\tu\n", b"served\t\n", b"served\ta b\n", b"\xff\n"):
            self.assertCode("candidate_request_log_invalid", download_rules.parse_request_log, raw)

    def test_requests_must_be_exactly_archive_then_checksums_with_no_refusal(self):
        urls = download_rules.release_urls(request(), INFO)
        def served(*items):
            return tuple(download_rules.RequestRecord("served", item) for item in items)

        download_rules.require_requests(served(ARCHIVE, CHECKSUMS), urls)
        for records in (served(), served(CHECKSUMS, ARCHIVE), served(ARCHIVE), served(ARCHIVE, CHECKSUMS, ARCHIVE)):
            self.assertCode("candidate_requests_unexpected", download_rules.require_requests, records, urls)
        denied = served(ARCHIVE, CHECKSUMS) + (download_rules.RequestRecord("denied", "https://example.invalid/x"),)
        self.assertCode("candidate_url_denied", download_rules.require_requests, denied, urls)

    def test_request_shape_checks(self):
        rules.validate_request(request())
        self.assertCode("invalid_release_tag", rules.validate_request, request(tag="1.2.3"))
        self.assertCode("repository_invalid", rules.validate_request, request(repo="a/b/c"))
        self.assertCode("candidate_path_invalid", rules.validate_request, request(installer=Path("install.sh")))
        files = rules.CandidateFiles(Path("/abs/a\tb.tar.gz"), Path("/abs/checksums.txt"))
        self.assertCode("candidate_path_invalid", rules.validate_request, request(files=files))

    def test_package_arguments_name_the_exact_local_tarball(self):
        self.assertEqual(
            package_command.package_command_args(Path("/abs/p.tgz"), ["--target", "/t"]),
            ["exec", "--yes", "--package=/abs/p.tgz", "--", "delegation-layer", "--target", "/t"])


if __name__ == "__main__":
    unittest.main()
