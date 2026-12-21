"""Constrain invocation-local diagnosis and validate the effective controls."""

from pathlib import Path
import json
import re
from scripts.acceptance.skill_routing.records import digest
from scripts.acceptance.skill_routing.records import read_json
from scripts.acceptance.skill_routing.sandbox import verify_network_boundary
from scripts.acceptance.skill_routing import source as routing_source


DIAGNOSIS_DISABLED_FEATURES = (
    "hooks", "plugins", "remote_plugin", "apps", "multi_agent", "multi_agent_v2",
    "browser_use", "computer_use", "image_generation", "skill_mcp_dependency_install",
)


def diagnosis_arguments(workspace, fixture):
    """Native, invocation-local controls; preserve the user's auth installation."""
    disabled = []
    for root in (Path.home() / ".agents/skills", Path.home() / ".codex/skills"):
        skill = root / "agent-integration"
        for path in (skill, skill / "SKILL.md", skill.resolve(), (skill / "SKILL.md").resolve()):
            disabled.append({"path": str(path), "enabled": False})
    arguments = ["--ignore-user-config", "--ignore-rules", "--add-dir", str(fixture),
                 "-c", "project_doc_max_bytes=0", "-c", 'web_search="disabled"',
                 "-c", "mcp_servers={}", "-c", "agents.enabled=false", "-c", "notify=[]",
                 "-c", "developer_instructions=" + json.dumps(read_json(routing_source.SKILL / "references/routing-rule.json")),
                 "-c", "sandbox_workspace_write.network_access=false",
                 "-c", "skills.bundled.enabled=false",
                 "-c", "skills.config=[" + ",".join(
                     "{path=" + json.dumps(entry["path"]) + ",enabled=false}"
                     for entry in disabled) + "]"]
    for feature in DIAGNOSIS_DISABLED_FEATURES:
        arguments.extend(("--disable", feature))
    return arguments


def validate_diagnosis_context(document, workspace):
    """Accept only the copied skill and a model-free local tool surface."""
    if not isinstance(document, list):
        raise ValueError("invalid native prompt context")
    texts, namespaces = [], []
    for item in document:
        if not isinstance(item, dict):
            raise ValueError("invalid native prompt context")
        if item.get("type") == "additional_tools":
            tools = item.get("tools")
            if not isinstance(tools, list) or not all(isinstance(tool, dict) for tool in tools):
                raise ValueError("invalid native tool context")
            namespaces.extend(tool.get("name") for tool in tools)
        content = item.get("content", [])
        if not isinstance(content, list):
            raise ValueError("invalid native instruction context")
        for block in content:
            if isinstance(block, dict) and isinstance(block.get("text"), str):
                texts.append((item.get("role"), block["text"]))
    if not namespaces or any(name not in ("functions", "clock") for name in namespaces):
        raise ValueError("native context still exposes external collaboration/tools")
    rule = read_json(routing_source.SKILL / "references/routing-rule.json")
    instruction_blocks = [index for index, (role, text) in enumerate(texts)
                          if role == "developer" and text == rule]
    if len(instruction_blocks) != 1:
        raise ValueError("exact candidate routing instruction was not established")
    rule_prefix = rule.split(". ", 1)[0]
    for index, (_, block) in enumerate(texts):
        if index == instruction_blocks[0]:
            continue
        metadata = "### Available skills" in block
        if rule_prefix in block or (not metadata and ("Delegate" in block or "agent-integration" in block)):
            raise ValueError("additional delegation instructions contaminate the candidate context")
    text = "\n".join(text for _, text in texts)
    aliases = dict(re.findall(r"- `([^`]+)` = `([^`]+)`", text))
    entries = re.findall(r"^- [^\n]*agent-integration[^\n]*\(file: ([^)]+)\)", text, re.MULTILINE)
    candidate = workspace / ".agents/skills/agent-integration/SKILL.md"
    paths = []
    for entry in entries:
        first, separator, rest = entry.partition("/")
        paths.append(Path(aliases[first]) / rest if separator and first in aliases else Path(entry))
    if paths != [candidate] or candidate.read_bytes() != (routing_source.SKILL / "SKILL.md").read_bytes():
        raise ValueError("candidate-only skill context was not established")
    return {"candidate_skill": str(candidate), "tool_namespaces": namespaces,
            "routing_rule_sha256": digest(routing_source.SKILL / "references/routing-rule.json")}


def verify_diagnosis_controls(owner, executable, workspace, *, ownership, model=None):
    """Exercise the native boundaries without invoking a model."""
    help_text = owner.capture("diagnosis-help", [executable, "exec", "--help"]).read_text()
    if any(flag not in help_text for flag in ("--ignore-user-config", "--ignore-rules", "--disable")):
        raise RuntimeError("diagnosis isolation requires unavailable native controls")
    proof = verify_network_boundary(owner, executable, ownership=ownership)
    # debug prompt-input has no ignore-user-config/add-dir flags. Explicitly
    # override its instruction/integration sources using the same settings;
    # exec additionally ignores user configuration. This is a conservative
    # gate: an unexpected tool surface blocks the paid invocation.
    fixture = workspace.parent / "fixture"
    arguments = diagnosis_arguments(workspace, fixture)
    omitted = {"--ignore-user-config", "--ignore-rules", "--add-dir", str(fixture)}
    arguments = [argument for argument in arguments if argument not in omitted]
    if model is not None:
        arguments.extend(("-c", "model=" + json.dumps(model)))
    context = owner.capture("diagnosis-context", [executable, *arguments, "debug", "prompt-input"])
    validated = validate_diagnosis_context(read_json(context), workspace)
    return dict(validated, network_and_ipc_connections="denied", proof_sha256=digest(proof),
                context_sha256=digest(context), disabled_features=list(DIAGNOSIS_DISABLED_FEATURES),
                routing_delivery="inline-isolated", legacy_notify="disabled")
