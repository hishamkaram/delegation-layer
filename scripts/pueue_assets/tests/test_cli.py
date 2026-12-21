"""Preserve requested layouts, host selection and interruption cleanup."""

from __future__ import annotations

import io
import signal
from pathlib import Path
from typing import IO
import unittest
from unittest.mock import patch

from scripts.pueue_assets import cli, distribution, transfer
from scripts.pueue_assets.tests.fixture import InstallerFixture, archive
from scripts.pueue_assets.distribution import InstallError


class InstallerCommandTests(InstallerFixture):
    def test_fixed_pin_table_and_all_four_output_layouts(self) -> None:
        self.assertEqual(set(distribution.ARCHIVE_PINS), {
            ("linux", "amd64"), ("linux", "arm64"), ("darwin", "amd64"), ("darwin", "arm64")})
        self.assertEqual(len(set(distribution.ARCHIVE_PINS.values())), 4)
        self.assertEqual(distribution.RELEASE_URL,
                         "https://github.com/hishamkaram/delegation-layer/releases/download/v0.3.1")
        with self.fetched(archive()) as calls, patch("builtins.print"):
            self.assertEqual(cli.main([str(self.output)]), 0)
        self.assertEqual(set(calls), {
            f"{distribution.RELEASE_URL}/delegation-layer_0.3.1_{system}_{arch}.tar.gz"
            for system in ("Linux", "Darwin") for arch in ("amd64", "arm64")})
        files = {str(path.relative_to(self.output)) for path in self.output.rglob("*") if path.is_file()}
        self.assertEqual(files, {f"{system}/{arch}/{role}" for system in ("linux", "darwin")
                                 for arch in ("amd64", "arm64") for role in ("pueue", "pueued")})

    def test_host_selection_only_installs_pair_and_refreshes_modified_files(self) -> None:
        for system, machine, target in (("Linux", "x86_64", "Linux_amd64"),
                                        ("Linux", "aarch64", "Linux_arm64"),
                                        ("Darwin", "amd64", "Darwin_amd64"),
                                        ("Darwin", "arm64", "Darwin_arm64")):
            with self.subTest(system=system, machine=machine):
                with self.fetched(archive()) as calls, patch.object(distribution.platform, "system", return_value=system), \
                        patch.object(distribution.platform, "machine", return_value=machine), patch("builtins.print"):
                    self.assertEqual(cli.main(["--host", str(self.output)]), 0)
                    (self.output / "pueue").write_bytes(b"modified installed client")
                    self.assertEqual(cli.main(["--host", str(self.output)]), 0)
                self.assertEqual(calls, [f"{distribution.RELEASE_URL}/delegation-layer_0.3.1_{target}.tar.gz"] * 2)
                self.assertEqual({p.name for p in self.output.iterdir()}, {"pueue", "pueued"})
                for role in distribution.PAIR:
                    self.assert_installed(role)

    def test_cli_interruption_restores_handlers_and_cleans_staging(self) -> None:
        self.existing()
        previous = signal.getsignal(signal.SIGTERM)

        def interrupted(url: str, target: IO[bytes]) -> None:
            target.write(b"partial archive")
            handler = signal.getsignal(signal.SIGTERM)
            self.assertTrue(callable(handler))
            if callable(handler):
                handler(signal.SIGTERM, None)  # Direct unit call; no native signal is sent.

        with patch.object(distribution.platform, "system", return_value="Linux"), \
                patch.object(distribution.platform, "machine", return_value="x86_64"), \
                patch.object(transfer, "download_archive", side_effect=interrupted), \
                patch("sys.stderr", new_callable=io.StringIO):
            self.assertEqual(cli.main(["--host", str(self.output)]), 128 + signal.SIGTERM)
        self.assertIs(signal.getsignal(signal.SIGTERM), previous)
        self.assert_clean()
        self.assertEqual((self.output / "pueue").read_bytes(), b"previous pueue")

    def test_host_refusal_and_frontends_share_one_owner(self) -> None:
        with patch.object(distribution.platform, "system", return_value="Unsupported"):
            with self.assertRaises(InstallError):
                distribution.host_platform()
        with self.assertRaises(SystemExit), patch("sys.stderr", new_callable=io.StringIO):
            cli.main(["--host"])
        scripts = Path(__file__).resolve().parents[2]
        fetch = (scripts / "fetch-pueue-assets.sh").read_text()
        install = (scripts / "pueue_assets/install.sh").read_text()
        self.assertIn('exec python3 "${pueue_script_dir}/pueue_assets/cli.py" "$@"', fetch)
        self.assertIn('fetch-pueue-assets.sh" --host', install)
        self.assertFalse((scripts / "test-supervisor-sha256.txt").exists())


if __name__ == "__main__":
    unittest.main()
