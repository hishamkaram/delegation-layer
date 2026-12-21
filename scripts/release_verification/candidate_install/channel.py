"""Own one channel directory, isolated shim and bounded command context."""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

from scripts.release_verification.candidate_install.probe import BootstrapProbe
from scripts.release_verification.candidate_install.contract import CandidateInstallRequest
from scripts.release_verification.candidate_install.downloads import ReleaseUrls
from scripts.release_verification.candidate_install.downloads import reject_denied
from scripts.release_verification.candidate_install.downloads import url_served_files
from scripts.release_verification.candidate_install.shim import CurlShim
from scripts.release_verification.candidate_install.shim import prepare_shim
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.closure import UNRESOLVED_OWNERSHIP_CODES
from scripts.release_verification.layout import ConsumerLayout
from scripts.release_verification.ports import ConsumerPorts


@dataclass(frozen=True)
class _Channel:
    """Everything the children of one installation channel share.

    ``info`` is the observed host platform; ``installer_sha256`` is the digest
    of the installer bytes this channel executes, observed before any child.
    """

    name: str
    ports: ConsumerPorts
    probe: BootstrapProbe
    receipt: dict
    request: CandidateInstallRequest
    urls: ReleaseUrls
    info: dict[str, str]
    layout: ConsumerLayout
    base: Path
    shim: CurlShim
    installer_sha256: str
    onboarding: bool = False

    @property
    def bin_dir(self) -> Path:
        return self.base / "bin"

    @property
    def skill_dir(self) -> Path:
        return self.base / "skill"

    def run(self, label: str, argv: list[str], env: dict[str, str], *, timeout: int) -> None:
        try:
            self.ports.run(
                self.receipt, f"candidate-{self.name}-{label}", argv, env,
                timeout=timeout, cwd=self.layout.cwd)
        except VerificationError as error:
            if error.code not in UNRESOLVED_OWNERSHIP_CODES:
                reject_denied(self.shim.requests())
            raise


def _open_channel(
        name: str, *, ports: ConsumerPorts, probe: BootstrapProbe, receipt: dict, request: CandidateInstallRequest,
        urls: ReleaseUrls, info: dict[str, str], layout: ConsumerLayout, installer_sha256: str,
        onboarding: bool = False) -> _Channel:
    base = layout.root / name
    base.mkdir(mode=0o700)
    shim = prepare_shim(base, url_served_files(request, urls))
    return _Channel(
        name=name, ports=ports, probe=probe, receipt=receipt, request=request, urls=urls, info=info,
        layout=layout, base=base, shim=shim, installer_sha256=installer_sha256, onboarding=onboarding)
