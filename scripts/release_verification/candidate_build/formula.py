"""Render the candidate Homebrew formula from built checksums."""

from __future__ import annotations

from scripts.release_verification.candidate.inventory import CHECKSUMS_PATH
from scripts.release_verification.candidate.inventory import HOMEBREW_FORMULA_PATH
from scripts.release_verification.candidate_build.context import BuildContext, run
from scripts.release_verification.candidate_build.output import write_new


RENDER_TIMEOUT_SECONDS = 60


def render_formula(context: BuildContext) -> None:
    formula = run(
        context, "render-formula",
        ["bash", "scripts/render-homebrew-formula.sh", context.request.tag,
         str(context.output / CHECKSUMS_PATH)],
        cwd=context.clone, timeout=RENDER_TIMEOUT_SECONDS, capture=True)
    write_new(context.output / HOMEBREW_FORMULA_PATH, formula)
