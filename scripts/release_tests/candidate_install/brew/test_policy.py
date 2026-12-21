"""Supported Homebrew prefix selection."""

from __future__ import annotations

from pathlib import Path
import sys
import unittest

repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.release_verification.published import freshness as published_homebrew
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.published.prefixes import homebrew_prefixes


class PrefixPolicyTest(unittest.TestCase):
    """The one OS prefix policy and the shared freshness reader, with no fixture override."""

    def test_each_os_has_exactly_its_own_prefixes_and_any_other_os_has_none(self):
        self.assertEqual(homebrew_prefixes("Darwin"), ("/opt/homebrew", "/usr/local"))
        self.assertEqual(homebrew_prefixes("Linux"), ("/home/linuxbrew/.linuxbrew",))
        for os_name in ("FreeBSD", "Windows", "darwin", "linux", ""):
            with self.subTest(os_name=os_name):
                self.assertEqual(homebrew_prefixes(os_name), ())

    def fresh(self, host_os: str, prefix: str, names: list[str]) -> str:
        """The shared freshness reader over fake ``brew`` replies; ``names`` records each child."""
        replies = {"homebrew-prefix": f"{prefix}\n".encode(), "homebrew-taps": b"homebrew/core\n",
                   "homebrew-installed": b"git\n"}

        def run(name, argv, *, capture=False, timeout=120):
            names.append(name)
            return replies[name]

        return published_homebrew.require_fresh(run, "/brew", "owner/tap", host_os=host_os)

    def test_freshness_accepts_only_the_prefix_of_the_reported_host_os(self):
        accepted = (("Darwin", "/opt/homebrew"), ("Darwin", "/usr/local"), ("Linux", "/home/linuxbrew/.linuxbrew"))
        for host_os, prefix in accepted:
            with self.subTest(host_os=host_os, prefix=prefix):
                names: list[str] = []
                self.assertEqual(self.fresh(host_os, prefix, names), prefix)
                self.assertEqual(names, ["homebrew-prefix", "homebrew-taps", "homebrew-installed"])
        refused = (("Linux", "/opt/homebrew"), ("Linux", "/usr/local"), ("Darwin", "/home/linuxbrew/.linuxbrew"),
                   ("FreeBSD", "/opt/homebrew"), ("FreeBSD", "/home/linuxbrew/.linuxbrew"))
        for host_os, prefix in refused:
            with self.subTest(host_os=host_os, prefix=prefix):
                names = []
                with self.assertRaises(VerificationError) as caught:
                    self.fresh(host_os, prefix, names)
                self.assertEqual((caught.exception.code, caught.exception.stage),
                                 ("homebrew_prefix_unsupported", "homebrew-observe"))
                self.assertEqual(names, ["homebrew-prefix"])


if __name__ == "__main__":
    unittest.main()
