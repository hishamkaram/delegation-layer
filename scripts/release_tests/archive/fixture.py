"""Owned release archive, fake GitHub CLI and receipt fixture."""

import contextlib
import hashlib
import json
import os
from pathlib import Path
import stat
import tarfile
import unittest
from argparse import Namespace
from unittest.mock import patch

from scripts.release_verification import contract as archive_contract
from scripts.release_verification import host
from scripts.release_verification import installation
from scripts.release_verification.archive import gate
from scripts.acceptance.testing.fixture_cleanup import closing_preserving_primary
from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.evidence import source as release_commands


TAG = "v1.2.3"
REVISION = "a" * 40
RELEASE_COMMIT = "c" * 40
SECRET = "release-test-secret-must-not-be-recorded"


class ArchiveCase(unittest.TestCase):
    def __init__(self, methodName="runTest", *, parent: Path | None = None,
                 containing: tuple[FixtureTree, ...] = ()):
        """``parent`` places the fixture; each ``containing`` tree also observes its child failures."""
        super().__init__(methodName)
        self.parent = parent
        self.containing = containing

    def setUp(self):
        # The one stack runs every fixture cleanup; unittest only backstops it after a failed setUp.
        self.cleanup = contextlib.ExitStack()
        self.addCleanup(self.cleanup.close)
        self.tree = FixtureTree.open(self.parent, prefix="release-archive-test", label="release archive fixture")
        self.cleanup.callback(self.tree.dispose)
        self.root = self.tree.root
        # Each verifier child's original failure reaches the trees before the verifier converts it.
        runner = release_commands.run_bounded_command

        def observed(argv, env, **options):
            return self.tree.observe_operation(lambda: runner(argv, env, **options), dependencies=self.containing)

        self.cleanup.enter_context(patch.object(release_commands, "run_bounded_command", observed))
        self.runner_temp = self.root / "runner-temp"
        self.runner_temp.mkdir()
        self.assets = self.runner_temp / "delegation-layer-release"
        self.assets.mkdir()
        self.extract = self.assets / "extracted"
        self.receipt_path = self.root / "archive-receipt.json"
        self.platform = host.platform_identity()
        self.archive_name = archive_contract.expected_archive(self.platform, TAG)
        self.write_archive()
        self.install_fake_gh()
        self.environment = {
            "PATH": f"{self.fake_bin}{os.pathsep}{os.environ.get('PATH', os.defpath)}",
            "GH_TOKEN": SECRET,
            "GH_REPO": "owner/repository",
            "HOME": str(self.root),
            "RUNNER_TEMP": str(self.runner_temp),
            "FAKE_DELEGATE_VERSION": "1.2.3",
        }
        self.cleanup.enter_context(patch.dict(os.environ, self.environment, clear=False))

    def tearDown(self):
        self.cleanup.close()

    @contextlib.contextmanager
    def prepared(self):
        """Run this fixture outside a test run: setUp, then tearDown, which closes every cleanup.

        A failed setUp still closes them; ``closing_preserving_primary`` keeps any primary failure.
        """
        with closing_preserving_primary(lambda: self.cleanup.close()):
            self.setUp()
            with closing_preserving_primary(self.tearDown):
                yield self

    def write_archive(self, *, version="1.2.3", missing=(), extra_secret=False):
        archive = self.assets / self.archive_name
        with tarfile.open(archive, "w:gz") as bundle:
            for name in installation.BINARIES:
                if name in missing:
                    continue
                contents = self.binary_script(name, version, extra_secret=extra_secret).encode()
                info = tarfile.TarInfo(name)
                info.size = len(contents)
                info.mode = 0o755
                import io

                bundle.addfile(info, io.BytesIO(contents))
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (self.assets / "checksums.txt").write_text(f"{digest}  {self.archive_name}\n", encoding="ascii")

    def binary_script(self, name, version, *, extra_secret=False):
        if name == "delegate":
            secret_json = f'{{"message":"{SECRET}"}}' if extra_secret else '{"providers":[]}'
            return f"""#!/bin/sh
case "$1" in
  version) printf 'delegate %s\\n' '{version}' ;;
  providers) printf '%s\\n' '{secret_json}' ;;
  capabilities) printf '{{}}\\n' ;;
  supervisor) printf '{{"command":"supervisor","supervisor_control":{{"state":"not_initialized"}}}}\\n' ;;
  *) exit 8 ;;
esac
"""
        if name == "pueue":
            return "#!/bin/sh\nprintf 'pueue 4.0.4\\n'\n"
        if name == "pueued":
            return "#!/bin/sh\nprintf 'pueued 4.0.4\\n'\n"
        return "#!/bin/sh\nexit 0\n"

    def install_fake_gh(self):
        self.fake_bin = self.root / "bin"
        self.fake_bin.mkdir()
        gh = self.fake_bin / "gh"
        gh.write_text(
            "#!/bin/sh\n"
            "case \"$*\" in\n"
            "  *'git/ref/tags/v1.2.3'*) printf 'refs/tags/v1.2.3\\tcommit\\t" + RELEASE_COMMIT + "\\n' ;;\n"
            "  *'git/tags/'*) printf 'commit\\t" + RELEASE_COMMIT + "\\n' ;;\n"
            "esac\n"
            "exit 0\n",
            encoding="utf-8",
        )
        gh.chmod(0o755)

    def verify(self, mode="native-acceptance", *, assets_dir=None, extract_dir=None):
        return gate.verify(Namespace(
            receipt=str(self.receipt_path),
            assets_dir=str(assets_dir or self.assets),
            extract_dir=str(extract_dir or self.extract),
            mode=mode,
            tag=TAG,
            repo="owner/repository",
            source_revision=REVISION,
        ))

    def load_receipt(self, path=None):
        return json.loads((path or self.receipt_path).read_text(encoding="utf-8"))

    def replace_delegate_script(self, script):
        temporary_extract = self.root / "replacement"
        temporary_extract.mkdir()
        archive = self.assets / self.archive_name
        with tarfile.open(archive, "w:gz") as bundle:
            for name in installation.BINARIES:
                contents = script if name == "delegate" else self.binary_script(name, "1.2.3")
                path = temporary_extract / name
                path.write_text(contents, encoding="utf-8")
                path.chmod(stat.S_IRUSR | stat.S_IWUSR | stat.S_IXUSR)
                bundle.add(path, arcname=name)
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (self.assets / "checksums.txt").write_text(f"{digest}  {self.archive_name}\n", encoding="ascii")
