"""Describe install proof claims and unresolved limits in the receipt."""

from __future__ import annotations

from scripts.release_verification.candidate_install.channels import InstallChannel
from scripts.release_verification.receipt import new_receipt
from scripts.release_verification.candidate_install.admission import ProofRequest


CLAIM = "candidate-install-proof"


_LIMITS = {
    InstallChannel.SHELL: [],
    InstallChannel.NPM: [],
    InstallChannel.BREW: [
        "The Homebrew installation is retained, not uninstalled; run only on a fresh disposable "
        "supported Homebrew host.",
    ],
}


def _new_proof_receipt(request: ProofRequest, gate: str) -> dict:
    receipt = new_receipt(gate, "", "")
    # Tag and source revision are unknown until the artifact is loaded.
    receipt.update({"claim": CLAIM, "tag": None, "source_revision": None, "harness_revision": None})
    receipt["candidate_install"] = {"channel": request.channel.value, "status": "partial"}
    receipt["unresolved_limits"] = [
        "No authenticated provider acceptance; the one executed task is a local shell fixture "
        "turn through the installed delegate, runner and supervisor pair.",
        "Installed paths record selection; required native behavior determines compatibility.",
        "Descendant process closure of installer children is not proven; any failure retains "
        "the workspace for investigation.",
        "This receipt records the installation test result.",
        *_LIMITS[request.channel],
    ]
    if not request.bootstrap_cpu_guard:
        receipt["unresolved_limits"].append(
            "CPU admission disabled by caller; host load source and installer-descendant closure are unproven.")
    return receipt
