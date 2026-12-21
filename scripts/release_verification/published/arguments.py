"""Construct the published request at the CLI boundary."""

from __future__ import annotations

import argparse
from pathlib import Path

from scripts.release_verification.published.contract import PublishedRequest
from scripts.release_verification.published.consumer import verify_published


def request_from_args(args: argparse.Namespace) -> PublishedRequest:
    return PublishedRequest(
        channel=args.channel, tag=args.tag, repo=args.repo, source_revision=args.source_revision,
        archive_receipt=Path(args.archive_receipt), extract_dir=Path(args.extract_dir),
        receipt=Path(args.receipt), github_auth=getattr(args, "github_auth", "environment"),
    )


def run_published(args: argparse.Namespace) -> int:
    return verify_published(request_from_args(args))
