"""Publication workflow configuration and expected inputs."""

from __future__ import annotations

import re

from scripts.release_tests.publication.workflow.steps import WORKFLOWS


PUBLICATION_WORKFLOW = "release.yml"


INPUT_NAMES = ("artifact_id", "resume_published")


SOURCE = (WORKFLOWS / PUBLICATION_WORKFLOW).read_text(encoding="utf-8")


def inputs_block() -> str:
    return SOURCE.split("\n    inputs:\n", 1)[1].split("\n\npermissions:", 1)[0]


def mapping(block: str, indent: int) -> dict[str, str]:
    return dict(re.findall(rf"(?m)^ {{{indent}}}([A-Za-z0-9_-]+): (.+)$", block))
