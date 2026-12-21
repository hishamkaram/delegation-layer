"""Pack the frozen npm source into one candidate archive."""

from __future__ import annotations

from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.candidate_build.plan import STAGE
from scripts.release_verification.candidate_build.package import packed_filename
from scripts.release_verification.candidate.inventory import ArtifactKind
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.acceptance.evidence.source import VerificationError
from scripts.release_verification.inventory import _bounded_children
from scripts.release_verification.candidate_build.context import BuildContext, run
from scripts.release_verification.candidate_build.output import _copy_new


PACK_TIMEOUT_SECONDS = 600


def pack_npm(context: BuildContext) -> None:
    destination = context.work / "npm"
    remember_directory(context.receipt,
                       context.owner.create("npm pack destination", destination, context.work))
    reported = run(
        context, "npm-pack",
        ["npm", "pack", "--ignore-scripts", "--json", "--pack-destination", str(destination)],
        cwd=context.clone, timeout=PACK_TIMEOUT_SECONDS, capture=True)
    filename = packed_filename(reported, context.request.version)
    if [child.name for child in _bounded_children(destination)] != [filename]:
        raise VerificationError("npm_pack_destination_unexpected", STAGE)
    _copy_new(destination / filename, context.output / filename,
              entry_limit(ArtifactKind.NPM_PACKAGE), "npm_package_unreadable")
