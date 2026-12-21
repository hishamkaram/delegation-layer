"""Require bounded HTTPS download and exact API fallback without credential disclosure."""

from __future__ import annotations

import hashlib
from http.client import HTTPMessage
import io
import json
import os
import unittest
import urllib.error
from unittest.mock import patch

from scripts.pueue_assets import cli, distribution, publication, transfer
from scripts.pueue_assets.tests.fixture import InstallerFixture, KEY, archive
from scripts.pueue_assets.distribution import InstallError
from scripts.release_verification import assetcli


class DownloadTests(InstallerFixture):
    def test_actual_download_boundary_bounds_bytes_and_rejects_http_redirects(self) -> None:
        class Response(io.BytesIO):
            url = "https://release-assets.githubusercontent.com/example"

        for payload, limit, accepted in ((b"archive", 8, True), (b"too large", 8, False), (b"", 8, False)):
            with self.subTest(payload=payload), patch.object(transfer.urllib.request, "build_opener") as opener, \
                    patch.object(distribution, "MAX_ARCHIVE", limit):
                opener.return_value.open.return_value = Response(payload)
                target = io.BytesIO()
                if accepted:
                    transfer.download_archive(distribution.RELEASE_URL + "/archive.tar.gz", target)
                    self.assertEqual(target.getvalue(), payload)
                else:
                    with self.assertRaises(InstallError):
                        transfer.download_archive(distribution.RELEASE_URL + "/archive.tar.gz", target)
        request = transfer.urllib.request.Request(distribution.RELEASE_URL + "/archive.tar.gz")
        redirects = assetcli.HTTPSRedirects()
        with self.assertRaisesRegex(assetcli.DownloadError, "HTTPS"):
            redirects.redirect_request(req=request, fp=io.BytesIO(), code=302, msg="redirect",
                                       headers=HTTPMessage(), newurl="http://example/archive")
        allowed = redirects.redirect_request(req=request, fp=io.BytesIO(), code=302, msg="redirect",
                                             headers=HTTPMessage(), newurl="https://example/archive")
        self.assertIsNotNone(allowed)

    def test_transient_release_failure_uses_exact_asset_api_and_existing_pin(self) -> None:
        class Response(io.BytesIO):
            url = "https://api.github.com/repos/hishamkaram/delegation-layer/releases/assets/17"

        data = archive()
        metadata = json.dumps({"tag_name": "v0.3.1", "assets": [{"name": "delegation-layer_0.3.1_Linux_amd64.tar.gz",
                                         "id": 17, "state": "uploaded", "size": len(data)}]}).encode()
        responses = [urllib.error.HTTPError(distribution.RELEASE_URL, 504, "timeout", HTTPMessage(), None),
                     Response(metadata), Response(data)]
        with patch.object(transfer.urllib.request, "build_opener") as opener, \
                patch.object(distribution, "ARCHIVE_PINS", {KEY: hashlib.sha256(data).hexdigest()}), \
                patch.dict(os.environ, {"DELEGATE_TOOL_DOWNLOAD_TOKEN": "pueue-download-token"}), \
                patch("sys.stderr", new_callable=io.StringIO) as diagnostic:
            opener.return_value.open.side_effect = responses
            publication.install_pair(self.output, *KEY)
        self.assertIn("HTTP Error 504", diagnostic.getvalue())
        self.assertIn("trying the exact pinned asset", diagnostic.getvalue())
        self.assertNotIn("pueue-download-token", diagnostic.getvalue())
        self.assertEqual([call.args[0].get_header("Authorization") for call in opener.return_value.open.call_args_list],
                         [None, "Bearer pueue-download-token", "Bearer pueue-download-token"])
        self.assert_installed("pueue")
        self.assert_installed("pueued")
        self.assert_clean()

    def test_invalid_download_token_fails_before_primary_or_api_and_publication(self) -> None:
        self.existing()
        with patch.dict(os.environ, {"DELEGATE_TOOL_DOWNLOAD_TOKEN": "private-token\r\nInjected: value"}), patch.object(
                transfer.urllib.request, "build_opener") as opener, patch.object(
                distribution.platform, "system", return_value="Linux"), patch.object(
                distribution.platform, "machine", return_value="x86_64"), patch(
                "sys.stderr", new_callable=io.StringIO) as diagnostic:
            self.assertEqual(cli.main(["--host", str(self.output)]), 1)
        opener.assert_not_called()
        self.assertIn("invalid explicit tool-download token", diagnostic.getvalue())
        self.assertNotIn("private-token", diagnostic.getvalue())
        self.assertNotIn("Traceback", diagnostic.getvalue())
        self.assertEqual((self.output / "pueue").read_bytes(), b"previous pueue")
        self.assertEqual((self.output / "pueued").read_bytes(), b"previous pueued")
        self.assert_clean()


if __name__ == "__main__":
    unittest.main()
