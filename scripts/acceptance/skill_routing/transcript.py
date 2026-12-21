"""Verify native candidate reads and hooks from their correlated transcript evidence."""

import json
from pathlib import Path
import shlex

from scripts.acceptance.skill_routing.records import digest as _digest


def read_events(path: Path) -> list[dict]:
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
    events = read_events(transcript)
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
