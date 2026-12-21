"""Upgrade release and candidate selection."""

import argparse
from dataclasses import dataclass
import json
from pathlib import Path

from scripts.acceptance.private_cli.fingerprints import REPOSITORY
from scripts.acceptance.private_cli.scheduler.acceptance import SchedulerArguments
from scripts.acceptance.private_cli.scheduler.occurrences import json_object
from scripts.acceptance.private_cli.scheduler.releases import ReleaseInstaller


@dataclass(frozen=True)
class UpgradeArguments(SchedulerArguments):
    baseline: str = "all"
    baseline_pair_installer: ReleaseInstaller | None = None
    candidate_version: str = "dev"


def parse_arguments(argv: list[str] | None = None) -> UpgradeArguments:
    parser = argparse.ArgumentParser(prog="acceptance-scheduler-upgrade")
    parser.add_argument("--source-root", type=Path, default=REPOSITORY)
    parser.add_argument("--pueue", type=Path, default=REPOSITORY / "bin/test-supervisor/pueue")
    parser.add_argument("--pueued", type=Path, default=REPOSITORY / "bin/test-supervisor/pueued")
    parser.add_argument("--output", type=Path)
    parser.add_argument("--baseline", choices=("all", "0.4.2", "0.5.1"), default="all")
    args = parser.parse_args(argv)
    metadata = json_object(json.loads((args.source_root / "package.json").read_text()))
    version = metadata.get("version")
    if not isinstance(version, str):
        raise RuntimeError("candidate package version is absent")
    return UpgradeArguments(args.source_root, args.pueue, args.pueued, args.output,
                            baseline=args.baseline, candidate_version=version, scenario="scheduler-upgrade")
