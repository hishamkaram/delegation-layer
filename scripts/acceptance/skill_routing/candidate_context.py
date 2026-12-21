"""Opt-in native candidate selection without changing user settings or logins."""

from collections import Counter
from dataclasses import dataclass
import json
import os
from pathlib import Path
import re

from scripts.acceptance.skill_routing.records import digest as _digest


@dataclass(frozen=True)
class PreparedContext:
    arguments: tuple[str, ...]
    skill: Path
    evidence: dict[str, object]


class PreparedSkillConfigurationChanged(ValueError):
    """The opt-in context would change an unrelated visible skill selection."""


PREPARED_CODEX_SHELL_CONTROLS = (
    "allow_login_shell=false", "features.shell_snapshot=false", "features.shell_snapshot_v2=false",
)


def _texts(document: object) -> list[str]:
    if not isinstance(document, list):
        raise ValueError("invalid native candidate prompt context")
    texts = []
    for item in document:
        if not isinstance(item, dict) or not isinstance(item.get("content", []), list):
            raise ValueError("invalid native candidate prompt context item")
        for block in item.get("content", []):
            if isinstance(block, dict) and isinstance(block.get("text"), str):
                texts.append(block["text"])
    return texts


def _skill_metadata(document: object) -> list[tuple[str, Path]]:
    """Resolve the native visible skill listing, including its root aliases."""
    text = "\n".join(_texts(document))
    aliases = {}
    for alias, root in re.findall(r"^- `([^`]+)` = `([^`]+)`$", text, re.MULTILINE):
        if alias in aliases and aliases[alias] != root:
            raise ValueError("ambiguous native skill root alias")
        aliases[alias] = root
    entries = []
    for name, entry in re.findall(r"^- ([^\n]+?): [^\n]*\(file: ([^)]+)\)", text, re.MULTILINE):
        first, separator, rest = entry.partition("/")
        path = Path(aliases[first]) / rest if separator and first in aliases else Path(entry)
        if not path.is_absolute() or path.name != "SKILL.md" or ".." in path.parts:
            raise ValueError("native skill metadata contains an unresolved candidate path")
        entries.append((name, path))
    return entries


def available_skill_paths(document: object) -> list[Path]:
    """Compare only the metadata this exact native prompt exposes."""
    return [path for _name, path in _skill_metadata(document)]


def skill_paths(document: object) -> list[Path]:
    """Return explicit agent-integration entries, excluding mentions in other descriptions."""
    return [path for name, path in _skill_metadata(document) if name.split(":")[-1] == "agent-integration"]


def verify_visible_skill_selection(baseline: object, prepared: object, skill: Path):
    """Permit only replacement of the baseline's explicit target skill entries."""
    paths = skill_paths(prepared)
    if len(paths) != 1 or paths[0].resolve() != skill.resolve():
        raise ValueError("native prompt context did not uniquely discover the candidate skill")
    expected = Counter(path.resolve() for path in available_skill_paths(baseline))
    expected.subtract(path.resolve() for path in skill_paths(baseline))
    expected[skill.resolve()] += 1
    if Counter(path.resolve() for path in available_skill_paths(prepared)) != expected:
        raise PreparedSkillConfigurationChanged(
            "prepared context changed unrelated visible skills; use a dedicated native context")


def _disable_arguments(paths: set[Path]) -> list[str]:
    entries = ["{path=" + json.dumps(str(path)) + ",enabled=false}" for path in sorted(paths, key=str)]
    return ["-c", "skills.config=[" + ",".join(entries) + "]"]


def _personal_paths() -> set[Path]:
    home = Path.home()
    paths = set()
    for root in (Path(os.environ.get("CODEX_HOME", str(home / ".codex"))) / "skills", home / ".agents/skills"):
        skill = root / "agent-integration/SKILL.md"
        paths.update((skill, skill.resolve()))
    return paths


def _selected_plugin_skill(skill: Path) -> bool:
    """A personal symlink into another profile's cache does not activate that plugin."""
    cache = Path(os.environ.get("CODEX_HOME", str(Path.home() / ".codex"))) / "plugins/cache"
    return any(skill.is_relative_to(root) for root in (cache, cache.resolve()))


def require_source(skill: Path, source: Path):
    if not skill.is_file() or skill.read_bytes() != (source / "skills/agent-integration/SKILL.md").read_bytes():
        raise ValueError("prepared native candidate does not match current source")


def _claude_bootstrap(owner, source: Path, delegate: Path):
    """Make the owned root shim a complete in-place selection for the real plugin hook."""
    selected = {"delegate-run": delegate.with_name("delegate-run"),
                "pueue": Path(owner.client), "pueued": Path(owner.daemon_path)}
    directory = owner.run / "candidate-bin"
    for name, executable in selected.items():
        executable = executable.resolve(strict=True)
        if not executable.is_file() or not os.access(executable, os.X_OK):
            raise ValueError("prepared candidate requires installed " + name)
        (directory / name).symlink_to(executable)
    owner.processes.environment["DELEGATION_LAYER_INSTALL_DIR"] = str(directory)
    plugin = source / "plugins/delegation-layer"
    capture = owner.capture("prepared-plugin-bootstrap", ["/usr/bin/env", "CLAUDE_PLUGIN_ROOT=" + str(plugin),
                                                          "/bin/sh", str(plugin / "scripts/ensure-delegate.sh")])
    return {"bootstrap_stdout_sha256": _digest(capture)}


def prepare(owner, executable: str, harness: str, workspace: Path, source: Path,
            delegate: Path, *, model: str | None = None, routing_arguments: tuple[str, ...] = (),
            plugin_url: str | None = None) -> PreparedContext:
    """Only validated native observations permit the opt-in path to bypass a shadow."""
    if harness == "claude":
        skill = source / "plugins/delegation-layer/skills/agent-integration/SKILL.md"
        require_source(skill, source)
        help_path = owner.capture("prepared-native-help", [executable, "--help"])
        help_text = help_path.read_text()
        plugin_flag = "--plugin-url" if plugin_url is not None else "--plugin-dir"
        if any(flag not in help_text for flag in (plugin_flag, "--settings", "--include-hook-events")):
            raise ValueError("installed Claude lacks prepared candidate controls")
        arguments = (plugin_flag, plugin_url or str(source / "plugins/delegation-layer"), "--settings",
                     json.dumps({"skillOverrides": {"agent-integration": "off"}}), "--include-hook-events")
        return PreparedContext(arguments, skill, {
            "harness": harness, "candidate_skill": str(skill), "skill_sha256": _digest(skill),
            "selection": "invocation-plugin-url" if plugin_url is not None else "invocation-plugin",
            **_claude_bootstrap(owner, source, delegate),
        })
    if plugin_url is not None:
        raise ValueError("native first-fetch plugin acceptance supports only Claude")
    if harness != "codex":
        raise ValueError("prepared native context supports only Claude and Codex")
    skill = workspace / ".agents/skills/agent-integration/SKILL.md"
    require_source(skill, source)
    disabled = _personal_paths()
    model_arguments = ["-c", "model=" + json.dumps(model)] if model is not None else []
    shell_arguments = [argument for control in PREPARED_CODEX_SHELL_CONTROLS for argument in ("-c", control)]
    discovery = owner.capture("prepared-discovery-context", [executable, *routing_arguments, *shell_arguments,
                                                             *model_arguments, "debug", "prompt-input"])
    baseline = json.loads(discovery.read_text())
    targets = skill_paths(baseline)
    for path in targets:
        if path.resolve() != skill.resolve():
            if _selected_plugin_skill(path):
                raise PreparedSkillConfigurationChanged(
                    "selected native plugin cache provides a conflicting skill; use a dedicated native context")
            disabled.update((path, path.resolve()))
    arguments = [*shell_arguments, *_disable_arguments(disabled)]
    context = owner.capture("prepared-native-context", [executable, *routing_arguments, *arguments, *model_arguments,
                                                        "debug", "prompt-input"])
    prepared_document = json.loads(context.read_text())
    verify_visible_skill_selection(baseline, prepared_document, skill)
    require_source(skill, source)
    return PreparedContext(tuple(arguments), skill, {
        "harness": harness, "candidate_skill": str(skill), "skill_sha256": _digest(skill),
        "selection": "invocation-skill-overrides", "disabled_skills": [str(path) for path in sorted(disabled, key=str)],
        "discovery_sha256": _digest(discovery), "context_sha256": _digest(context),
        "visible_skill_comparison": "baseline-with-target-replaced",
        "routing_arguments": list(routing_arguments),
        "shell_controls": list(PREPARED_CODEX_SHELL_CONTROLS),
    })
