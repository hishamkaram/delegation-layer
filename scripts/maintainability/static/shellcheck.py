"""Choose the pinned host archive and install ShellCheck only after verification."""

import hashlib
from pathlib import Path
import platform
import shutil
import tarfile
import tempfile

from scripts.maintainability.static import runtime


SHELLCHECK_VERSION = "0.11.0"
MAX_SHELLCHECK_ARCHIVE_BYTES = 32 * 1024 * 1024
SHELLCHECK_DIGESTS = {
    ("Linux", "x86_64"): "b7af85e41cc99489dcc21d66c6d5f3685138f06d34651e6d34b42ec6d54fe6f6",
    ("Linux", "aarch64"): "68a8133197a50beb8803f8d42f9908d1af1c5540d4bb05fdfca8c1fa47decefc",
    ("Darwin", "x86_64"): "c2c15e08df0e8fbc374c335b230a7ee958c313fa5714817a59aa59f1aa594f51",
    ("Darwin", "aarch64"): "339b930feb1ea764467013cc1f72d09cd6b869ebf1013296ba9055ab2ffbd26f",
}


def shellcheck_target(system: str, machine: str) -> tuple[str, str]:
    architecture = {"arm64": "aarch64", "amd64": "x86_64"}.get(machine, machine)
    digest = SHELLCHECK_DIGESTS.get((system, architecture))
    if digest is None:
        raise ValueError(f"unsupported ShellCheck host: {system}/{machine}")
    return f"shellcheck-v{SHELLCHECK_VERSION}.{system.lower()}.{architecture}.tar.gz", digest


def install_shellcheck() -> None:
    archive, digest = shellcheck_target(platform.system(), platform.machine())
    with tempfile.TemporaryDirectory(prefix="static-tools-") as temporary:
        download = Path(temporary) / archive
        runtime.checked([str(runtime.ROOT / "scripts/download-tool-archive.sh"),
                 f"https://github.com/koalaman/shellcheck/releases/download/v{SHELLCHECK_VERSION}/{archive}",
                 str(download), str(MAX_SHELLCHECK_ARCHIVE_BYTES)])
        with download.open("rb") as source:
            actual = hashlib.file_digest(source, "sha256").hexdigest()
        if actual != digest:
            raise ValueError("ShellCheck archive checksum mismatch")
        with tarfile.open(download, "r:gz") as bundle:
            try:
                member = bundle.extractfile(f"shellcheck-v{SHELLCHECK_VERSION}/shellcheck")
            except KeyError as error:
                raise ValueError("ShellCheck archive lacks the executable") from error
            if member is None:
                raise ValueError("ShellCheck archive lacks the executable")
            destination = Path(temporary) / "shellcheck"
            with member, destination.open("wb") as output:
                shutil.copyfileobj(member, output)
        destination.chmod(0o755)
        shutil.copy2(destination, runtime.ROOT / "bin/shellcheck")


def verify_shellcheck() -> None:
    runtime.require_banner([str(runtime.ROOT / "bin/shellcheck"), "--version"], "version: " + SHELLCHECK_VERSION)
