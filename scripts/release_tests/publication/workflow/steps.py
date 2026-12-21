"""Publication workflow, job and step extraction."""

from pathlib import Path
import re
import textwrap


WORKFLOWS = Path(__file__).resolve().parents[4] / ".github/workflows"


def workflow_step(source: str, name: str) -> str:
    return source.split(f"      - name: {name}\n", 1)[1].split("\n      - name: ", 1)[0]


def workflow_job(source: str, name: str) -> str:
    jobs = "\n" + source.split("\njobs:\n", 1)[1]
    return re.split(r"\n  [a-z-]+:\n", jobs.split(f"\n  {name}:\n", 1)[1], maxsplit=1)[0]


# The one trusted-main publication job and its one effect step.
PUBLICATION_JOB = "publish"


PUBLISH_STEP = "Publish the tested distribution bytes"


RECEIPT_STEP = "Retain publication result"


PUBLISH_COMMAND = ('python3 scripts/release_verification/publication/cli.py '
                   '--output-dir "${RUNNER_TEMP}/distribution-publication"')


def conditions(text: str, indent: int) -> list[str]:
    """Return each `if:` at one key indent, with its more-indented block-scalar lines.

    Whitespace-only lines stay inside the block while a more-indented line follows.
    """
    return re.findall(rf"(?m)^ {{{indent}}}if:(.*(?:\n(?:[ \t]*\n)*[ ]{{{indent + 1},}}\S.*)*)", text)


def job_steps(body: str) -> dict[str, str]:
    return {chunk.split("\n", 1)[0]: chunk for chunk in body.split("\n      - name: ")[1:]}


def step_script(step: str) -> str:
    inline = re.search(r"(?m)^        run: (?!\|)(.+)$", step)
    if inline:
        return inline.group(1).strip()
    return textwrap.dedent(step.split("run: |\n", 1)[1])
