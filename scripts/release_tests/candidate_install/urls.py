"""Expected candidate URLs for the test release."""

from __future__ import annotations

from scripts.release_tests.candidate_install import fixtures as support


ARCHIVE = f"https://github.com/{support.REPO}/releases/download/v1.2.3/delegation-layer_1.2.3_Linux_amd64.tar.gz"


CHECKSUMS = f"https://github.com/{support.REPO}/releases/download/v1.2.3/checksums.txt"
