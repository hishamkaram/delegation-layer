"""Materialize a workspace and identify precedence conflicts with personal skills."""

from pathlib import Path
import os
import shutil
from scripts.acceptance.skill_routing.records import digest
from scripts.acceptance.skill_routing.source import REPO
from scripts.acceptance.skill_routing import source as routing_source


def prepare_workspace(path, harness, *, include_upgrade=False):
    location = {"codex": ".agents", "claude": ".claude", "hermes": ".hermes"}[harness]
    shutil.copytree(routing_source.SKILL, path / location / "skills/agent-integration",
                    ignore=shutil.ignore_patterns("evals"))
    if include_upgrade:
        shutil.copytree(REPO / "skills/delegate-upgrade", path / location / "skills/delegate-upgrade",
                        ignore=shutil.ignore_patterns("evals"))
    (path / "pricing.py").write_text(
        "def discounted_price(price, percent):\n    return price - percent\n", encoding="utf-8")
    (path / "README.md").write_text(
        "# Pricing fixture\nDiscounts are percentages: discounted_price(200, 10) should be 180.\n",
        encoding="utf-8")


def candidate_digests(root=routing_source.SKILL):
    return {str(p.relative_to(root)): digest(p)
            for p in sorted(root.rglob("*")) if p.is_file()}


def _candidate_shadow_reason(harness) -> str | None:
    if harness == "claude":
        # Personal Claude skills take precedence over project skills of the same name.
        personal = Path(os.environ.get("CLAUDE_CONFIG_DIR", str(Path.home() / ".claude"))) / "skills/agent-integration"
        if (personal / "SKILL.md").exists() and candidate_digests(personal) != candidate_digests():
            return "claude_candidate_shadowed_by_personal_skill"
    if harness == "codex":
        # Codex can discover personal skills in both native locations. A
        # configured profile does not change the independent .agents location.
        home = Path.home()
        roots = (Path(os.environ.get("CODEX_HOME", str(home / ".codex"))) / "skills",
                 home / ".agents/skills")
        for root in roots:
            personal = root / "agent-integration"
            if (personal / "SKILL.md").exists() and candidate_digests(personal) != candidate_digests():
                return "codex_candidate_shadowed_by_personal_skill"
    if harness == "hermes":
        # Installed Hermes reads HERMES_HOME/skills, not project .hermes/skills.
        installed = Path(os.environ.get("HERMES_HOME", str(Path.home() / ".hermes"))) / "skills/agent-integration"
        if candidate_digests(installed) != candidate_digests():
            return "hermes_candidate_not_installed"
    return None
