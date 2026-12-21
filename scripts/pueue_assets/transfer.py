"""Download the selected release over HTTPS with bounded exact-asset fallback."""

from __future__ import annotations

import os
import sys
from typing import IO
import urllib.error
import urllib.request

from scripts.pueue_assets import distribution
from scripts.pueue_assets.bounded import copy_bounded
from scripts.pueue_assets.distribution import InstallError
from scripts.release_verification import assetcli


def download_archive(url: str, target: IO[bytes]) -> None:
    # Redirects are required by GitHub release assets; reject protocol downgrade.
    token = assetcli.validate_token(os.environ.get(assetcli.TOKEN_ENV))
    request = urllib.request.Request(url, headers={"User-Agent": "delegation-layer-pueue-installer"})
    opener = urllib.request.build_opener(assetcli.HTTPSRedirects())
    try:
        response = opener.open(request, timeout=30)
    except (urllib.error.URLError, TimeoutError, ConnectionError) as error:
        if not assetcli.transient_error(error):
            raise
        print(f"Release download failed ({error}); trying the exact pinned asset through GitHub's API.",
              file=sys.stderr)
        try:
            assetcli.download_asset(url, target, distribution.MAX_ARCHIVE, token=token)
        except (assetcli.DownloadError, OSError) as fallback:
            raise InstallError(f"release download failed ({error}); API fallback failed: {fallback}") from fallback
        return
    with response:
        if not response.url.startswith("https://"):
            raise InstallError("archive download redirected away from HTTPS")
        if copy_bounded(response, target, distribution.MAX_ARCHIVE) == 0:
            raise InstallError("archive download was empty")
