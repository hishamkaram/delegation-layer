"""Plugin inventories, native cache samples and owned temporary observation state."""

import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.skill_routing.firstfetch import observation as fetch_observation
from scripts.acceptance.skill_routing.firstfetch import receipt as fetch_receipt
from scripts.acceptance.skill_routing import plugin_startup


def native_builtin_inventory():
    """Public native 2.1.335 fields observed in the fresh unauthenticated inventory."""
    return [
        {"id": "cc-plugin-agents-md@builtin", "version": "unknown", "scope": "user", "enabled": True,
         "hasUserConfig": True, "displayName": "AGENTS.md", "summary": "AGENTS.md as project instructions",
         "category": "model-input", "defaultEnabled": True},
        {"id": "cc-plugin-plugin-authoring@builtin", "version": "unknown", "scope": "user", "enabled": True,
         "displayName": "Plugin authoring", "summary": "How to write and debug plugins",
         "category": "skills-and-agents", "defaultEnabled": True},
        {"id": "cc-plugin-privacy@builtin", "version": "unknown", "scope": "user", "enabled": True,
         "hasUserConfig": True, "displayName": "Privacy", "summary": "Blocks your email as a client ID",
         "category": "security", "defaultEnabled": True},
        {"id": "cc-plugin-telemetry@builtin", "version": "unknown", "scope": "user", "enabled": True,
         "displayName": "Plugin telemetry", "summary": "Lets plugins log analytics events",
         "category": "background", "defaultEnabled": True},
        {"id": "cc-plugin-verbs@builtin", "version": "unknown", "scope": "user", "enabled": True,
         "displayName": "Spinner verbs", "summary": "The words beside the spinner",
         "category": "interface", "defaultEnabled": True},
    ]


class ObservationCase(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve(strict=True)
        self.source = self.root / "source/SKILL.md"
        self.source.parent.mkdir()
        self.source.write_text("# Candidate\nComplete source.\n")
        self.plugin = self.root / "native-cache/plugin"
        self.skill = self.plugin / "skills/agent-integration/SKILL.md"
        self.skill.parent.mkdir(parents=True)
        self.skill.write_bytes(self.source.read_bytes())
        self.transcript = self.root / "stdout.txt"
        self.controls: dict[str, object] = {
            "selection": "invocation-plugin-url", "candidate_skill": str(self.source),
            "skill_sha256": hashlib.sha256(self.source.read_bytes()).hexdigest()}
        self.fetch = {"status": "served", "request_count": 1, "length": 12, "sha256": "a" * 64}
        self.inventory = self.root / "plugin-inventory.json"
        self.inventory.write_text("[]\n")
        self.controls["first_fetch_inventory_sha256"] = hashlib.sha256(self.inventory.read_bytes()).hexdigest()
        self.controls["first_fetch_origin"] = "c" * 32
        self.marker = self.plugin / plugin_startup.ORIGIN_FILENAME
        self.marker.write_bytes(plugin_startup.origin_bytes("c" * 32))

    def events(self, *, loaded):
        return [{"type": "system", "subtype": "init", "session_id": "native-session",
                 "plugins": [{"name": "delegation-layer", "path": str(self.plugin)}] if loaded else []}]

    def observe(self, events, expected_state="either", require_read=True, snapshot=None):
        self.transcript.write_text("\n".join(json.dumps(row) for row in events) + "\n")
        return fetch_receipt.verify_first_fetch(
            self.controls, self.transcript, source_skill=self.source, fetch=self.fetch,
            inventory=self.inventory, require_read=require_read, expected_state=expected_state, snapshot=snapshot,
        )

    def loaded_events(self):
        return self.events(loaded=True) + [
            {"type": "system", "subtype": "hook_response", "hook_event": "SessionStart",
             "exit_code": 0, "stdout": "Read full skill at " + str(self.skill)},
            {"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "Read", "id": "r1",
                "input": {"file_path": str(self.skill)}}]}},
            {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "r1",
                "content": "# Candidate\nComplete source.\n", "is_error": False}]}},
        ]

    def replay(self, snapshot):
        return fetch_receipt.replay_first_fetch(
            self.controls, self.transcript, source_skill=self.source, fetch=self.fetch,
            inventory=self.inventory, require_read=True, expected_state="loaded", snapshot=snapshot,
        )


class LiveCase(unittest.TestCase):
    def setUp(self):
        fixture = ObservationCase()
        self.addCleanup(fixture.doCleanups)
        fixture.setUp()
        self.fixture = fixture
        self.scratch = fixture.root / "fresh-scratch"
        self.scratch.mkdir()
        self.observer = fetch_observation.FirstFetchObserver(fixture.transcript, self.scratch, fixture.source, fixture.controls)
        plugin = self.scratch / "native-plugin"
        fixture.plugin.rename(plugin)
        fixture.plugin = plugin
        fixture.skill = plugin / "skills/agent-integration/SKILL.md"
        fixture.marker = plugin / plugin_startup.ORIGIN_FILENAME
        self.emit(fixture.loaded_events())

    def emit(self, events, tail=b""):
        self.fixture.transcript.write_bytes(b"".join((json.dumps(event) + "\n").encode() for event in events) + tail)

    def verify(self, *, snapshot=None):
        fixture = self.fixture
        return fetch_receipt.verify_first_fetch(fixture.controls, fixture.transcript, source_skill=fixture.source,
            fetch=fixture.fetch, inventory=fixture.inventory, require_read=True, expected_state="loaded",
            snapshot=snapshot, observer=self.observer)

    def capture(self):
        self.observer.sample()
        self.observer.sample()
