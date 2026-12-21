"""Drive all selected scheduler upgrades and verify their receipts."""

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.private_cli.scheduler.acceptance import output_directory
from scripts.acceptance.private_cli.scheduler.releases import RELEASES
from scripts.acceptance.private_cli.scheduler.upgrade.evidence import verify_upgrade_output
from scripts.acceptance.private_cli.scheduler.upgrade.arguments import parse_arguments
from scripts.acceptance.private_cli.scheduler.upgrade.run import run_release


def main(argv: list[str] | None = None) -> int:
    args = parse_arguments(argv)
    owner = DirectoryOwner()
    output = output_directory(args.output, owner)
    print("Scheduler upgrade acceptance output: " + str(output), flush=True)
    try:
        for release in RELEASES:
            if args.baseline in ("all", release.version):
                run_release(args, output, release)
        verify_upgrade_output(output, args.baseline, args.candidate_version)
    except BaseException as error:
        print("FAIL scheduler upgrade acceptance: " + type(error).__name__ + "; inspect private output", flush=True)
        return 1
    finally:
        owner.release()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
