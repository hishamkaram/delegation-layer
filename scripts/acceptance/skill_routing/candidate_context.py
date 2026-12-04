"""Opt-in native candidate selection without changing user settings or logins."""

from dataclasses import dataclass
from collections import Counter
from collections.abc import Mapping, Sequence
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import stat
from typing import Literal

from scripts.acceptance.evidence.bounded_files import BoundedReadError
from scripts.acceptance.evidence.bounded_files import read_bounded_regular_file
from scripts.acceptance.evidence.files import digest as evidence_digest
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.skill_routing import plugin_startup


@dataclass(frozen=True)
class PreparedContext:
    arguments: tuple[str, ...]
    skill: Path
    evidence: dict[str, object]


class PreparedSkillConfigurationChanged(ValueError):
    """The opt-in context would change an unrelated visible skill selection."""


class FirstFetchProfileUnverified(ValueError):
    """The selected native context has not proven its native-only plugin baseline."""


MAX_PLUGIN_INVENTORY_BYTES = 128 * 1024
MAX_FIRST_FETCH_SNAPSHOT_METADATA_BYTES = 64 * 1024
MAX_FIRST_FETCH_PROGRESS_BYTES = 8 * 1024 * 1024
_BUILTIN_PLUGIN_ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]*@builtin\Z")


@dataclass(frozen=True)
class NativePluginBaseline:
    sha256: str
    builtin_ids: tuple[str, ...]


def _unique_inventory_object(pairs: list[tuple[str, object]]) -> dict[str, object]:
    record: dict[str, object] = {}
    for key, value in pairs:
        if key in record:
            raise ValueError("native plugin inventory has duplicate fields")
        record[key] = value
    return record


def _builtin_plugin_ids(inventory: object) -> tuple[str, ...]:
    if not isinstance(inventory, list):
        raise FirstFetchProfileUnverified("native plugin inventory must be an array")
    identities: set[str] = set()
    for entry in inventory:
        if not isinstance(entry, dict):
            raise FirstFetchProfileUnverified("native plugin inventory contains a malformed record")
        identity = entry.get("id")
        # Claude reserves the builtin namespace; enablement and display metadata
        # do not establish provenance. See plugins/marketplace-reference#reserved-names.
        if (not isinstance(identity, str) or _BUILTIN_PLUGIN_ID.fullmatch(identity) is None or
                identity in identities or not isinstance(entry.get("version"), str) or
                not isinstance(entry.get("scope"), str) or not isinstance(entry.get("enabled"), bool)):
            raise FirstFetchProfileUnverified("native plugin inventory has external, ambiguous or malformed plugins")
        if "installPath" in entry or "mcpServers" in entry:
            raise FirstFetchProfileUnverified("native built-in plugin has ambiguous installed origin")
        identities.add(identity)
    return tuple(sorted(identities))


def require_native_plugin_baseline(path: Path) -> NativePluginBaseline:
    """Bind the native inventory bytes and derive only validated public built-in IDs."""
    try:
        data = read_bounded_regular_file(path, MAX_PLUGIN_INVENTORY_BYTES)
        inventory = json.loads(data, object_pairs_hook=_unique_inventory_object)
    except (BoundedReadError, UnicodeError, ValueError, RecursionError) as error:
        raise FirstFetchProfileUnverified("native plugin inventory is unavailable or malformed") from error
    return NativePluginBaseline(hashlib.sha256(data).hexdigest(), _builtin_plugin_ids(inventory))


def prepare_first_fetch(owner, executable: str) -> dict[str, object]:
    """Check this invocation's profile/cwd before serving a ZIP or starting a model."""
    try:
        help_path = owner.capture("prepared-plugin-list-help", [executable, "plugin", "list", "--help"])
        help_text = read_bounded_regular_file(help_path, MAX_PLUGIN_INVENTORY_BYTES).decode("utf-8")
        if "--json" not in help_text:
            raise FirstFetchProfileUnverified("installed Claude lacks native JSON plugin inventory")
        inventory = owner.capture("prepared-plugin-inventory", [executable, "plugin", "list", "--json"])
        baseline = require_native_plugin_baseline(inventory)
        return {"first_fetch_inventory_sha256": baseline.sha256,
                "first_fetch_builtin_ids": list(baseline.builtin_ids)}
    except (BoundedReadError, OSError, UnicodeError, ValueError, RuntimeError) as error:
        raise FirstFetchProfileUnverified("native-only first-fetch plugin baseline was not verified") from error


PREPARED_CODEX_SHELL_CONTROLS = (
    "allow_login_shell=false", "features.shell_snapshot=false", "features.shell_snapshot_v2=false",
)


def _digest(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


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


def _events(path: Path) -> list[dict]:
    result = []
    for line in path.read_text().splitlines():
        if not line.strip():
            continue
        event = json.loads(line)
        if not isinstance(event, dict):
            raise ValueError("invalid native routing event")
        result.append(event)
    return result


def _claude_read(events: list[dict], skill: Path, source: str) -> bool:
    requested = set()
    completed = set()
    bash_commands = {}
    for event in events:
        message = event.get("message")
        if not isinstance(message, dict) or not isinstance(message.get("content"), list):
            continue
        for block in message["content"]:
            if not isinstance(block, dict):
                continue
            if (event.get("type") == "assistant" and block.get("type") == "tool_use"
                    and block.get("name") == "Read" and isinstance(block.get("input"), dict)
                    and block["input"].get("file_path") == str(skill) and isinstance(block.get("id"), str)):
                offset, limit = block["input"].get("offset", 1), block["input"].get("limit", 2000)
                if type(offset) is int and offset == 1 and type(limit) is int and limit >= len(source.splitlines()):
                    requested.add(block["id"])
            if (event.get("type") == "assistant" and block.get("type") == "tool_use"
                    and block.get("name") == "Bash" and isinstance(block.get("input"), dict)
                    and isinstance(block["input"].get("command"), str) and isinstance(block.get("id"), str)):
                bash_commands[block["id"]] = block["input"]["command"]
            if (event.get("type") == "user" and block.get("type") == "tool_result"
                    and block.get("is_error") is not True and isinstance(block.get("tool_use_id"), str)
                    and (isinstance(block.get("content"), str) and block["content"].strip()
                         or isinstance(block.get("content"), list) and any(
                             isinstance(part, dict) and part.get("type") == "text"
                             and isinstance(part.get("text"), str) and part["text"].strip()
                             for part in block["content"]))):
                completed.add(block["tool_use_id"])
                command = bash_commands.get(block["tool_use_id"])
                if command is not None:
                    content = block["content"]
                    output = content if isinstance(content, str) else "\n".join(
                        part["text"] for part in content if isinstance(part, dict) and part.get("type") == "text"
                        and isinstance(part.get("text"), str))
                    if _shell_read(command, output, skill, source):
                        return True
    return bool(requested & completed) or _claude_skill_load(events, skill, source)


def _claude_skill_load(events: list[dict], skill: Path, source: str) -> bool:
    """Accept Claude's observed Skill tool protocol only with its full native body."""
    body = source
    if source.startswith("---\n"):
        frontmatter = source.split("\n---\n", 1)
        if len(frontmatter) != 2:
            return False
        body = frontmatter[1]
    requested = set()
    launched = False
    for event in events:
        message = event.get("message")
        if not isinstance(message, dict) or not isinstance(message.get("content"), list):
            continue
        for block in message["content"]:
            if not isinstance(block, dict):
                continue
            if (event.get("type") == "assistant" and block.get("type") == "tool_use"
                    and block.get("name") == "Skill" and isinstance(block.get("input"), dict)
                    and block["input"].get("skill") == "delegation-layer:agent-integration"
                    and isinstance(block.get("id"), str)):
                requested.add(block["id"])
            if (event.get("type") == "user" and block.get("type") == "tool_result"
                    and isinstance(block.get("tool_use_id"), str) and block["tool_use_id"] in requested
                    and block.get("is_error") is not True
                    and block.get("content") == "Launching skill: delegation-layer:agent-integration"):
                launched = True
            if (launched and event.get("type") == "user" and block.get("type") == "text"
                    and isinstance(block.get("text"), str)):
                heading, _, loaded = block["text"].partition("\n")
                if (heading == "Base directory for this skill: " + str(skill.parent)
                        and loaded.strip() == body.strip()):
                    return True
    return False


def _shell_read(command: str, output: str, skill: Path, source: str, *, relative_candidate: str | None = None) -> bool:
    """Recognize literal reads only; do not evaluate shell syntax or resolve variables."""
    if not skill.is_absolute() or not source.strip() or source.strip() not in output:
        return False
    try:
        wrapper = shlex.split(command)
        if len(wrapper) == 3 and wrapper[1] in ("-c", "-lc") and Path(wrapper[0]).name in ("sh", "bash", "zsh"):
            command = wrapper[2]
        separators = ";&|()\n"
        lexer = shlex.shlex(command, posix=True, punctuation_chars=separators)
        lexer.whitespace = " \t\r"
        lexer.whitespace_split = True
        segments = [[]]
        for token in lexer:
            if all(character in separators for character in token):
                segments.append([])
            else:
                segments[-1].append(token)
    except ValueError:
        return False
    literal_reads = [segment for segment in segments if segment and Path(segment[0]).name in ("cat", "sed")]
    if any(str(skill) in segment[1:] for segment in literal_reads):
        return True
    if relative_candidate is None or any(token in ("cd", "pushd", "popd") for segment in segments for token in segment):
        return False
    return any(relative_candidate in segment[1:] for segment in literal_reads)


def _codex_read(events: list[dict], skill: Path, source: str, workspace: Path) -> bool:
    # This is the harness's recorded submission workspace, not a shell CWD
    # evaluator or a claim about arbitrary per-call path/inode identity.
    relative = ".agents/skills/agent-integration/SKILL.md"
    relative_candidate = (
        relative if workspace.is_absolute() and skill.is_absolute() and skill.parts[-4:] == Path(relative).parts
        and skill.parents[3].resolve(strict=False) == workspace.resolve(strict=False) else None
    )
    for event in events:
        item = event.get("item")
        if (event.get("type") != "item.completed" or not isinstance(item, dict)
                or item.get("type") != "command_execution" or item.get("exit_code") != 0
                or item.get("status") != "completed" or not isinstance(item.get("command"), str)
                or not isinstance(item.get("aggregated_output"), str)):
            continue
        if _shell_read(item["command"], item["aggregated_output"], skill, source, relative_candidate=relative_candidate):
            return True
    return False


def verify_run(harness: str, controls: dict, transcript: Path, *, source_skill: Path,
               require_read: bool) -> dict[str, object]:
    """Model prose is never identity, hook or read evidence."""
    skill = Path(controls["candidate_skill"])
    if _digest(source_skill) != controls.get("skill_sha256"):
        raise ValueError("prepared candidate no longer matches current source")
    source = source_skill.read_text()
    events = _events(transcript)
    if harness == "claude":
        plugin = skill.parents[2]
        initialized = any(
            event.get("type") == "system" and event.get("subtype") == "init"
            and isinstance(event.get("plugins"), list)
            and [{"name": row.get("name"), "path": row.get("path")} for row in event["plugins"]
                 if isinstance(row, dict) and row.get("name") == "delegation-layer"]
            == [{"name": "delegation-layer", "path": str(plugin)}]
            for event in events)
        hooked = any(event.get("type") == "system" and event.get("subtype") == "hook_response"
                     and event.get("hook_event") == "SessionStart" and event.get("exit_code") == 0
                     and isinstance(event.get("stdout"), str) and str(skill) in event["stdout"]
                     for event in events)
        if not initialized or not hooked:
            raise ValueError("candidate plugin initialization and routing hook were not observed")
        read = _claude_read(events, skill, source)
    elif harness == "codex":
        if controls.get("selection") != "invocation-skill-overrides":
            raise ValueError("Codex candidate context was not verified")
        read = _codex_read(events, skill, source, transcript.resolve().parent / "workspace")
    else:
        raise ValueError("unsupported prepared native harness")
    if require_read and not read:
        raise ValueError("actual successful candidate skill read was not observed")
    return {"candidate_read": read, "read_required": require_read, "native_context_verified": True,
            "native_hook_observed": harness == "claude"}


@dataclass(frozen=True)
class _FirstFetchContext:
    source: bytes
    plugin: Path | None
    marker: bytes
    builtin_ids: tuple[str, ...]
    session: str


def _first_fetch_plugin(initializations: Sequence[Mapping[str, object]]) -> tuple[str, Path | None]:
    if not initializations:
        raise ValueError("first-fetch native initialization was not observed")
    sessions: set[str] = set()
    loaded_paths: set[str] = set()
    for event in initializations:
        session = event.get("session_id")
        if not isinstance(session, str) or not session:
            raise ValueError("first-fetch native initialization identity is ambiguous")
        sessions.add(session)
        plugins, errors = event.get("plugins"), event.get("plugin_errors", [])
        if not isinstance(plugins, list) or not isinstance(errors, list) or errors:
            raise ValueError("first-fetch plugin readiness is unknown or failed")
        for plugin in plugins:
            if not isinstance(plugin, dict):
                raise ValueError("first-fetch native plugin inventory is malformed")
            if plugin.get("name") == "delegation-layer":
                path = plugin.get("path")
                if not isinstance(path, str) or not Path(path).is_absolute():
                    raise ValueError("first-fetch native candidate path is unavailable")
                loaded_paths.add(path)
    if len(sessions) != 1:
        raise ValueError("first-fetch native initialization identity is ambiguous")
    if len(loaded_paths) > 1:
        raise ValueError("first-fetch native candidate identity is ambiguous")
    return next(iter(sessions)), Path(next(iter(loaded_paths))) if loaded_paths else None


@dataclass(frozen=True)
class _NativeFileSample:
    data: bytes
    identity: tuple[int, int, int, int]


@dataclass(frozen=True)
class _NativePluginSample:
    session: str
    plugin: Path
    prefix: bytes
    marker: _NativeFileSample
    skill: _NativeFileSample


@dataclass(frozen=True)
class _NativeObservation:
    state: Literal["pending", "invalid", "captured"]
    sample: _NativePluginSample | None = None
    reason: Literal["window_unobserved", "native_evidence_invalid", "source_changed"] | None = None


class FirstFetchObservationUnverified(ValueError):
    """The native measurement window did not establish usable file evidence."""

    def __init__(self, reason: Literal["window_unobserved", "native_evidence_invalid", "source_changed",
                                       "launch_scratch_unverified"]):
        super().__init__("native first-fetch observation unverified: " + reason)
        self.reason = reason


def _root_plugin_prefix(data: bytes) -> tuple[str, Path | None, bytes] | None:
    roots: list[tuple[dict[str, object], int]] = []
    position = 0
    for line in data.splitlines(keepends=True):
        if not line.endswith(b"\n"):
            break  # Only an incomplete trailing record is pending.
        position += len(line)
        if not line.strip():
            continue
        event = json.loads(line, object_pairs_hook=_unique_inventory_object)
        if not isinstance(event, dict):
            raise ValueError("native first-fetch progress is not an object")
        if (event.get("type") == "system" and event.get("subtype") == "init" and
                event.get("parent_tool_use_id") is None):
            roots.append((event, position))
    if not roots:
        return None
    if len(roots) != 1:
        raise ValueError("native first-fetch progress has multiple root initializations")
    event, end = roots[0]
    session, plugin = _first_fetch_plugin([event])
    return session, plugin, data[:end]


def _sample_native_file(root: Path, path: Path, limit: int) -> _NativeFileSample:
    if not path.is_relative_to(root) or ".." in path.relative_to(root).parts:
        raise ValueError("native first-fetch file is outside the launch scratch")
    try:
        canonical = path.resolve(strict=True)
    except RuntimeError as error:
        raise ValueError("native first-fetch file has a symlink loop") from error
    if not path.is_relative_to(root) or canonical != path:
        raise ValueError("native first-fetch file is outside the canonical launch scratch")
    directory = os.open(root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        parts = path.relative_to(root).parts
        for part in parts[:-1]:
            nested = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=directory)
            os.close(directory)
            directory = nested
        descriptor = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
        try:
            before = os.fstat(descriptor)
            if not stat.S_ISREG(before.st_mode) or before.st_size > limit:
                raise ValueError("native first-fetch file is nonregular or oversized")
            chunks: list[bytes] = []
            remaining = limit + 1
            while remaining:
                chunk = os.read(descriptor, remaining)
                if not chunk:
                    break
                chunks.append(chunk)
                remaining -= len(chunk)
            after = os.fstat(descriptor)
            identity = (before.st_dev, before.st_ino, before.st_size, before.st_mtime_ns)
            if (identity != (after.st_dev, after.st_ino, after.st_size, after.st_mtime_ns) or
                    sum(map(len, chunks)) != before.st_size):
                raise ValueError("native first-fetch file changed during measurement")
            return _NativeFileSample(b"".join(chunks), identity)
        finally:
            os.close(descriptor)
    finally:
        os.close(directory)


class FirstFetchObserver:
    """Own one bounded measurement during a borrowed synchronous poll callback."""

    def __init__(self, transcript: Path, scratch: Path, source_skill: Path, controls: Mapping[str, object]):
        self.transcript = transcript
        try:
            self.scratch = scratch.resolve(strict=True)
            if scratch.is_symlink() or not self.scratch.is_dir() or any(self.scratch.iterdir()):
                raise FirstFetchObservationUnverified("launch_scratch_unverified")
        except (OSError, RuntimeError) as error:
            raise FirstFetchObservationUnverified("launch_scratch_unverified") from error
        self.source_skill = source_skill
        try:
            self.source_size = source_skill.stat().st_size
        except OSError as error:
            raise FirstFetchObservationUnverified("source_changed") from error
        if self.source_size > plugin_startup.MAX_ARCHIVE_BYTES:
            raise FirstFetchObservationUnverified("source_changed")
        self.source_sha256 = controls.get("skill_sha256")
        origin = controls.get("first_fetch_origin")
        if not isinstance(origin, str):
            raise FirstFetchObservationUnverified("native_evidence_invalid")
        self.marker_size = len(plugin_startup.origin_bytes(origin))
        self.observation = _NativeObservation("pending")

    def sample(self) -> None:
        if self.observation.state != "pending":
            return
        try:
            if not self.transcript.exists() and not self.transcript.is_symlink():
                return
            data = read_bounded_regular_file(self.transcript, MAX_FIRST_FETCH_PROGRESS_BYTES)
            identity = _root_plugin_prefix(data)
            if identity is None or identity[1] is None:
                return
            session, plugin, prefix = identity
            if plugin is None:
                raise ValueError("native first-fetch plugin path is unavailable")
        except (BoundedReadError, OSError, UnicodeError, ValueError, RecursionError):
            self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")
            return
        try:
            source = read_bounded_regular_file(self.source_skill, self.source_size)
            if hashlib.sha256(source).hexdigest() != self.source_sha256:
                raise ValueError("native first-fetch reviewed source changed")
        except (BoundedReadError, OSError, ValueError):
            self.observation = _NativeObservation("invalid", reason="source_changed")
            return
        try:
            previous = self.observation.sample
            if previous is not None and (previous.session, previous.plugin, previous.prefix) != (session, plugin, prefix):
                raise ValueError("native first-fetch initialization changed during measurement")
            current = _NativePluginSample(session, plugin, prefix,
                _sample_native_file(self.scratch, plugin / plugin_startup.ORIGIN_FILENAME, self.marker_size),
                _sample_native_file(self.scratch, plugin / "skills/agent-integration/SKILL.md", self.source_size))
            if self.observation.sample == current:
                self.observation = _NativeObservation("captured", current)
            else:
                self.observation = _NativeObservation("pending", current)
        except FileNotFoundError:
            # A missing leaf inside a retained root is not an expired session
            # directory. lstat does not follow an unsafe replacement symlink.
            try:
                plugin.lstat()
            except FileNotFoundError:
                self.observation = _NativeObservation("invalid", reason="window_unobserved")
            except OSError:
                self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")
            else:
                self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")
        except (BoundedReadError, OSError, UnicodeError, ValueError, RecursionError):
            # Observation failures never abandon an admitted task mid-run.
            self.observation = _NativeObservation("invalid", reason="native_evidence_invalid")

    def require_valid_state(self) -> None:
        if self.observation.state == "invalid":
            raise FirstFetchObservationUnverified(self.observation.reason or "native_evidence_invalid")

    def verified_files(self, context: _FirstFetchContext) -> tuple[bytes, bytes]:
        observed = self.observation
        self.require_valid_state()
        if observed.state != "captured" or observed.sample is None:
            raise FirstFetchObservationUnverified("window_unobserved")
        try:
            data = read_bounded_regular_file(self.transcript, MAX_FIRST_FETCH_PROGRESS_BYTES)
            identity = _root_plugin_prefix(data)
        except (BoundedReadError, UnicodeError, ValueError, RecursionError) as error:
            raise FirstFetchObservationUnverified("native_evidence_invalid") from error
        sample = observed.sample
        if (identity is None or identity[:2] != (sample.session, sample.plugin) or
                identity[2] != sample.prefix or not data.startswith(sample.prefix) or
                (context.session, context.plugin) != (sample.session, sample.plugin)):
            raise FirstFetchObservationUnverified("native_evidence_invalid")
        return sample.marker.data, sample.skill.data


def _first_fetch_context(controls: Mapping[str, object], transcript: Path, *, source_skill: Path,
                         fetch: Mapping[str, object], inventory: Path,
                         expected_state: str) -> _FirstFetchContext:
    """Derive the native origin and current source from bound controls and transcript."""
    count, length, digest = fetch.get("request_count"), fetch.get("length"), fetch.get("sha256")
    if (controls.get("selection") != "invocation-plugin-url" or fetch.get("status") != "served"
            or type(count) is not int or count < 1 or type(length) is not int or length < 1
            or not isinstance(digest, str) or re.fullmatch(r"[0-9a-f]{64}", digest) is None):
        raise ValueError("first-fetch acceptance lacks a completed native archive fetch")
    if expected_state not in {"loaded", "not-loaded", "either"}:
        raise ValueError("invalid expected first-fetch startup state")
    baseline = require_native_plugin_baseline(inventory)
    if baseline.sha256 != controls.get("first_fetch_inventory_sha256"):
        raise ValueError("first-fetch native plugin inventory evidence changed")
    # Historical successful receipts had a genuinely empty list and no ID view.
    # A nonempty native baseline must carry its exact derived public ID list.
    if controls.get("first_fetch_builtin_ids", []) != list(baseline.builtin_ids):
        raise ValueError("first-fetch native built-in inventory evidence changed")
    origin = controls.get("first_fetch_origin")
    if not isinstance(origin, str):
        raise ValueError("first-fetch archive origin is unavailable")
    expected_marker = plugin_startup.origin_bytes(origin)
    try:
        source = read_bounded_regular_file(source_skill, source_skill.stat().st_size)
    except BoundedReadError as error:
        raise ValueError("first-fetch source skill is not a bounded regular file") from error
    if hashlib.sha256(source).hexdigest() != controls.get("skill_sha256"):
        raise ValueError("first-fetch candidate no longer matches current source")
    initializations = [event for event in _events(transcript)
                       if event.get("type") == "system" and event.get("subtype") == "init"]
    session, plugin = _first_fetch_plugin(initializations)
    state = "loaded" if plugin is not None else "not-loaded"
    if expected_state not in {state, "either"}:
        raise ValueError("first-fetch startup did not match the selected expected state")
    return _FirstFetchContext(source, plugin, expected_marker, baseline.builtin_ids, session)


def _first_fetch_observation(context: _FirstFetchContext, controls: Mapping[str, object], transcript: Path,
                             source_skill: Path, require_read: bool,
                             marker: bytes, skill: bytes) -> dict[str, object]:
    # Keep historical empty-baseline observation equality during summary replay.
    baseline = {"native_builtin_ids": list(context.builtin_ids)} if context.builtin_ids else {}
    if context.plugin is None:
        return {**baseline, "startup_state": "not-loaded", "fetch_observed": True,
                "candidate_read": False, "read_required": require_read,
                "native_context_verified": False, "native_hook_observed": False,
                "native_fetched_origin_verified": False, "loading_reason": "unverified"}
    if marker != context.marker:
        raise ValueError("first-fetch loaded plugin origin does not match the served archive")
    if skill != context.source:
        raise ValueError("first-fetched native candidate does not match current source")
    observation = verify_run(
        "claude", {**controls, "candidate_skill": str(context.plugin / "skills/agent-integration/SKILL.md")},
        transcript, source_skill=source_skill, require_read=require_read,
    )
    return {**baseline, "startup_state": "loaded", "fetch_observed": True,
            "native_fetched_origin_verified": True, **observation}


def verify_first_fetch(controls: Mapping[str, object], transcript: Path, *, source_skill: Path,
                       fetch: Mapping[str, object], inventory: Path, require_read: bool,
                       expected_state: str, snapshot: Path | None = None,
                       observer: FirstFetchObserver | None = None) -> dict[str, object]:
    """Verify actual native files once, optionally preserving only measured data."""
    if observer is not None:
        observer.require_valid_state()
    context = _first_fetch_context(controls, transcript, source_skill=source_skill, fetch=fetch,
                                   inventory=inventory, expected_state=expected_state)
    if context.plugin is None:
        return _first_fetch_observation(context, controls, transcript, source_skill, require_read, b"", b"")
    if observer is not None:
        marker, skill = observer.verified_files(context)
    else:
        try:
            marker = read_bounded_regular_file(context.plugin / plugin_startup.ORIGIN_FILENAME, len(context.marker))
        except BoundedReadError as error:
            raise ValueError("first-fetch loaded plugin origin is unverified") from error
        try:
            skill = read_bounded_regular_file(context.plugin / "skills/agent-integration/SKILL.md", len(context.source))
        except BoundedReadError as error:
            raise ValueError("first-fetched native candidate does not match current source") from error
    observation = _first_fetch_observation(context, controls, transcript, source_skill, require_read, marker, skill)
    if snapshot is not None:
        write_json(snapshot, {
            "plugin_path": str(context.plugin), "source_skill_sha256": controls["skill_sha256"],
            "transcript_sha256": evidence_digest(transcript),
            "origin_marker_base64": base64.b64encode(marker).decode("ascii"),
            "candidate_skill_base64": base64.b64encode(skill).decode("ascii"),
        })
    return observation


def read_first_fetch_snapshot(snapshot: Path, source_size: int) -> bytes:
    """Use one data bound for both receipt hashing and later observation replay."""
    # Actual source bytes have exactly this base64 size; allow 64 KiB for the
    # native path, fixed marker, hashes and JSON framing, never an unbounded copy.
    bound = 4 * ((source_size + 2) // 3) + MAX_FIRST_FETCH_SNAPSHOT_METADATA_BYTES
    try:
        return read_bounded_regular_file(snapshot, bound)
    except BoundedReadError as error:
        raise ValueError("first-fetch observed data snapshot is unavailable or malformed") from error


def replay_first_fetch(controls: Mapping[str, object], transcript: Path, *, source_skill: Path,
                       fetch: Mapping[str, object], inventory: Path, require_read: bool,
                       expected_state: str, snapshot: Path) -> dict[str, object]:
    """Recheck retained measured bytes without requiring a live native temp directory."""
    context = _first_fetch_context(controls, transcript, source_skill=source_skill, fetch=fetch,
                                   inventory=inventory, expected_state=expected_state)
    try:
        saved = json.loads(read_first_fetch_snapshot(snapshot, len(context.source)))
    except (UnicodeError, ValueError) as error:
        raise ValueError("first-fetch observed data snapshot is unavailable or malformed") from error
    fields = {"plugin_path", "source_skill_sha256", "transcript_sha256",
              "origin_marker_base64", "candidate_skill_base64"}
    if (context.plugin is None or not isinstance(saved, dict) or set(saved) != fields
            or any(not isinstance(value, str) for value in saved.values())
            or saved["plugin_path"] != str(context.plugin)
            or saved["source_skill_sha256"] != controls.get("skill_sha256")
            or saved["transcript_sha256"] != evidence_digest(transcript)):
        raise ValueError("first-fetch observed data snapshot does not bind this native observation")
    try:
        marker = base64.b64decode(saved["origin_marker_base64"], validate=True)
        skill = base64.b64decode(saved["candidate_skill_base64"], validate=True)
    except ValueError as error:
        raise ValueError("first-fetch observed data snapshot has invalid byte encoding") from error
    return _first_fetch_observation(context, controls, transcript, source_skill, require_read, marker, skill)
