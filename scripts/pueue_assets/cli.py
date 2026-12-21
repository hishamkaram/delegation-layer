#!/usr/bin/env python3
"""Install only Pueue from fixed, verified historical distribution archives.

Archive integrity is checked on every invocation. Selected/installed executable
contents are never hashed, executed, cached or recorded in a new manifest.
"""

from __future__ import annotations

import argparse
from pathlib import Path
import sys
import tarfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from scripts.pueue_assets import distribution
from scripts.pueue_assets.distribution import InstallError
from scripts.pueue_assets.interruption import InstallInterrupted, installation_signals
from scripts.pueue_assets.publication import install_pair
from scripts.release_verification import assetcli


class Arguments(argparse.Namespace):
    host: bool = False
    output: Path | None = None


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", action="store_true", help="install only this host's pair directly in OUTPUT")
    parser.add_argument("output", nargs="?", type=Path)
    args = Arguments()
    parser.parse_args(argv, namespace=args)
    if args.host and args.output is None:
        parser.error("--host requires OUTPUT")
    output = args.output if args.output is not None else Path(".release/pueue")
    try:
        with installation_signals():
            if args.host:
                install_pair(output, *distribution.host_platform())
            else:
                for system, architecture in distribution.ARCHIVE_PINS:
                    install_pair(output / system / architecture, system, architecture)
    except (InstallError, assetcli.DownloadError, OSError, tarfile.TarError, UnicodeError, EOFError) as error:
        print(f"Pueue archive installation failed: {error}", file=sys.stderr)
        return 1
    except InstallInterrupted as error:
        print(str(error), file=sys.stderr)
        return 128 + error.number
    except BaseExceptionGroup as error:
        # Preserve every operation/cleanup failure, including interrupted cleanup.
        print(f"Pueue installation/cleanup failed: {error!r}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("Pueue archive installation interrupted", file=sys.stderr)
        return 130
    print(f"Prepared bundled Pueue 4.0.4 in {output}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
