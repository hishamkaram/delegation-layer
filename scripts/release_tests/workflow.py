"""Read the CI workflow, an exact job or its named step blocks."""

from pathlib import Path
import re


WORKFLOW = Path(__file__).resolve().parents[2] / ".github" / "workflows" / "ci.yml"


def job_text(source, name):
    match = re.search(rf"^  {re.escape(name)}:\n(.*?)(?=^  [a-z][a-z-]*:\n|\Z)", source, re.S | re.M)
    if match is None:
        raise AssertionError(f"job {name} is missing")
    return match.group(1)


def steps(job):
    return {block.split("\n", 1)[0]: block for block in job.split("\n      - name: ")[1:]}
