"""Pack the frozen npm source into one candidate archive."""

from __future__ import annotations

from scripts.release_verification.receipt import remember_directory
from scripts.release_verification.candidate_build.plan import STAGE
from scripts.release_verification.candidate_build.package import packed_filename
from scripts.release_verification.candidate.inventory import ArtifactKind, CHECKSUMS_PATH
from scripts.release_verification.candidate.inventory import entry_limit
from scripts.acceptance.evidence.source import VerificationError, _bounded_file_bytes
from scripts.release_verification.inventory import _bounded_children
from scripts.release_verification.candidate_build.context import BuildContext, run
from scripts.release_verification.candidate_build.output import write_new
from scripts.release_verification.published.destinations import CHECKSUMS, LAUNCHER, WRAPPER
from scripts.release_verification.published.package import read_package, read_package_bytes


PACK_TIMEOUT_SECONDS = 600


def pack_npm(context: BuildContext) -> None:
    # Only the private frozen build clone gets this generated file. A source
    # collision cannot replace the checksums from this candidate's own build.
    checksums = _bounded_file_bytes(context.output / CHECKSUMS_PATH,
                                    entry_limit(ArtifactKind.CHECKSUMS), "checksum_file_too_large")
    packaged = context.clone / CHECKSUMS
    try:
        packaged.parent.mkdir(mode=0o700)
    except OSError:
        raise VerificationError("npm_pack_release_directory_unavailable", STAGE) from None
    write_new(packaged, checksums)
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
    data = read_package_bytes(destination / filename)
    package = read_package(data)
    if package.manifest.get("name") != "delegation-layer" or package.manifest.get("version") != context.request.version:
        raise VerificationError("npm_pack_manifest_mismatch", STAGE)
    bins = {"delegate": LAUNCHER.as_posix(), "delegation-layer": WRAPPER.as_posix()}
    if package.manifest.get("bin") != bins or package.launchers != frozenset(bins.values()):
        raise VerificationError("npm_pack_launchers_mismatch", STAGE)
    if package.checksums != checksums:
        raise VerificationError("npm_pack_checksums_mismatch", STAGE)
    write_new(context.output / filename, data)
