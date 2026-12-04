"""Preparation never launches native work or supplies fresh-turn evidence."""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import replace
import json
import os
from pathlib import Path
import tempfile
import unittest

from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.native.compatibility.fixture import CompatibilityFixture
from scripts.acceptance.native.compatibility.journal import Journal
from scripts.acceptance.native.preparation import (
    HookPreparation, PreparationBlocked, PreparationInputs, requires_preparation, run, validate_wait,
)
from scripts.acceptance.native.workspace import workspace_snapshot


NONCE = "b" * 32


class ControlledClock:
    def __init__(self, action: Callable[[], None] | None = None) -> None:
        self.now = 0.0
        self.action = action
        self.sleeps: list[float] = []

    def clock(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self.now += seconds
        if self.action is not None:
            action, self.action = self.action, None
            action()


class PreparationTests(unittest.TestCase):
    def inputs(self, **changes) -> PreparationInputs:
        temporary = tempfile.TemporaryDirectory(prefix="native-preparation-unit-")
        self.addCleanup(temporary.cleanup)
        parent = Path(temporary.name).resolve()
        owner = DirectoryOwner()
        self.addCleanup(owner.rollback)
        workspace = owner.create("controlled workspace", parent / "workspace", parent).directory
        configuration = owner.create("controlled project config", workspace / ".codex", workspace).directory / "config.toml"
        configuration.write_bytes(b"# controlled fixture declaration\n")
        output = owner.create("controlled output", parent / "output", parent).directory
        fixture = CompatibilityFixture(owner.create("controlled fixture", parent / "fixture", parent), NONCE)
        return replace(PreparationInputs("codex:exec", "mcp", "read-only", workspace,
                                         configuration, output, fixture), **changes)

    def accept(self, inputs: PreparationInputs, *, data: bytes = NONCE.encode(),
               action: Callable[[], None] | None = None) -> ControlledClock:
        def operator() -> None:
            self.assertTrue((inputs.output / "native-preparation.json").is_file())
            if action is not None:
                action()
            (inputs.output / "native-preparation.ready").write_bytes(data)
        return ControlledClock(operator)

    def test_wait_requires_explicit_bounded_integer_seconds(self) -> None:
        self.assertIsNone(validate_wait(None))
        for value in (1, 900):
            self.assertEqual(validate_wait(value), value)
        for value in (False, True, 0, -1, 901, 1.0, float("inf"), "20"):
            with self.subTest(value=value), self.assertRaises(AcceptanceFailure):
                validate_wait(value)

    def test_required_matrix_blocks_before_creating_a_gate_or_waiting(self) -> None:
        for scenario, mode in (("mcp", "read-only"), ("mcp", "workspace-write"),
                               ("mcp-interactive", "read-only"), ("hooks", "workspace-write"),
                               ("hooks-interactive", "workspace-write")):
            with self.subTest(scenario=scenario, mode=mode):
                inputs = self.inputs(scenario=scenario, mode=mode)
                self.assertTrue(requires_preparation(inputs.provider, scenario, mode))
                clock = ControlledClock(lambda: self.fail("pre-paid block must not wait"))
                before = workspace_snapshot(inputs.output.parent)
                with self.assertRaises(PreparationBlocked) as caught:
                    run(inputs, None, clock=clock.clock, sleep=clock.sleep)
                self.assertFalse(caught.exception.retain_sources)
                self.assertEqual(workspace_snapshot(inputs.output.parent), before)
                self.assertEqual(clock.sleeps, [])

    def test_writable_app_mcp_and_unrelated_paths_need_no_mandatory_gate(self) -> None:
        for provider, scenario, mode in (("codex:exec", "mcp-interactive", "workspace-write"),
                                          ("claude:print", "mcp", "read-only"),
                                          ("codex:exec", "plan", "read-only")):
            with self.subTest(provider=provider, scenario=scenario):
                inputs = self.inputs(provider=provider, scenario=scenario, mode=mode)
                self.assertFalse(requires_preparation(provider, scenario, mode))
                self.assertEqual(run(inputs, None), ())
                self.assertEqual(list(inputs.output.iterdir()), [])

    def test_explicit_gate_rejects_unrelated_scenarios_and_invalid_hook_declarations(self) -> None:
        for changes in ({"provider": "claude:print"}, {"scenario": "plan"},
                        {"mode": "unknown"}, {"scenario": "hooks-interactive"}):
            inputs = self.inputs(**changes)
            with self.subTest(changes=changes), self.assertRaises(AcceptanceFailure):
                run(inputs, 1)
            self.assertEqual(list(inputs.output.iterdir()), [])

    def test_timeout_is_bounded_and_retains_sources_without_inventing_ready(self) -> None:
        inputs = self.inputs()
        clock = ControlledClock()
        with self.assertRaisesRegex(PreparationBlocked, "timed out") as caught:
            run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
        self.assertTrue(caught.exception.retain_sources)
        self.assertAlmostEqual(clock.now, 1.0)
        self.assertTrue(all(0 < value <= 0.1 for value in clock.sleeps))
        self.assertFalse((inputs.output / "native-preparation.ready").exists())

    def test_unsafe_input_paths_and_oversized_config_block_before_publication(self) -> None:
        for kind in ("nested-output", "outside-config", "symlink-config", "oversized-config"):
            with self.subTest(kind=kind):
                inputs = self.inputs()
                if kind == "nested-output":
                    inputs = replace(inputs, output=inputs.workspace / ".codex")
                elif kind == "outside-config":
                    outside = inputs.output / "operator-config.toml"
                    outside.write_bytes(b"operator-owned configuration")
                    inputs = replace(inputs, configuration=outside)
                elif kind == "symlink-config":
                    inputs.configuration.unlink()
                    inputs.configuration.symlink_to(inputs.workspace / "missing.toml")
                else:
                    inputs.configuration.write_bytes(b"x" * (1024 * 1024 + 1))
                with self.assertRaises(PreparationBlocked):
                    run(inputs, 1)
                self.assertFalse((inputs.output / "native-preparation.json").exists())

    def test_receipt_is_exact_and_native_profile_remains_operator_owned(self) -> None:
        inputs = self.inputs(scenario="hooks-interactive", mode="workspace-write",
                             hook=HookPreparation("PostToolUse", ".*compatibility_write$", "mcp"))
        profile = inputs.output.parent / "native-profile"
        profile.mkdir()
        secret = b"PRIVATE_PROFILE_CREDENTIAL_DO_NOT_COPY"
        (profile / "auth.json").write_bytes(secret)
        inputs = replace(inputs, codex_home=str(profile))
        profile_before = workspace_snapshot(profile)
        workspace_before = workspace_snapshot(inputs.workspace)
        clock = self.accept(inputs, data=(NONCE + "\n").encode())
        self.assertEqual(run(inputs, 1, clock=clock.clock, sleep=clock.sleep), ())
        data = (inputs.output / "native-preparation.json").read_bytes()
        receipt = json.loads(data)
        self.assertEqual(receipt["workspace"], str(inputs.workspace))
        self.assertEqual(receipt["configuration"], str(inputs.configuration))
        self.assertEqual(receipt["hook"], {"event": "PostToolUse", "matcher": ".*compatibility_write$", "kind": "mcp"})
        self.assertEqual(receipt["nonce"], NONCE)
        self.assertEqual(receipt["ready_path"], str(inputs.output / "native-preparation.ready"))
        self.assertEqual(receipt["codex_home"], {"selector": "CODEX_HOME", "path": str(profile),
            "identity": {"device": profile.stat().st_dev, "inode": profile.stat().st_ino}})
        self.assertNotIn(secret, data)
        self.assertNotIn(inputs.configuration.read_bytes(), data)
        self.assertIn("SAME native profile", " ".join(receipt["instructions"]))
        self.assertIn("Close the native TUI", " ".join(receipt["instructions"]))
        self.assertEqual(workspace_snapshot(inputs.workspace), workspace_before)
        self.assertEqual(workspace_snapshot(profile), profile_before)

    def test_unsafe_or_wrong_readiness_is_rejected_without_following_or_waiting(self) -> None:
        for kind in ("wrong", "spaces", "oversized", "symlink", "directory", "fifo"):
            with self.subTest(kind=kind):
                inputs = self.inputs()
                ready = inputs.output / "native-preparation.ready"
                def operator() -> None:
                    if kind == "symlink":
                        ready.symlink_to(inputs.configuration)
                    elif kind == "directory":
                        ready.mkdir()
                    elif kind == "fifo":
                        os.mkfifo(ready)
                        # No writer or descriptor exists; remove this test-only FIFO
                        # before the directory owner's regular-entry rollback.
                        self.addCleanup(ready.unlink)
                    else:
                        ready.write_bytes({"wrong": b"c" * 32, "spaces": NONCE.encode() + b" ",
                                           "oversized": b"x" * 34}[kind])
                clock = ControlledClock(operator)
                with self.assertRaises(PreparationBlocked) as caught:
                    run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
                self.assertTrue(caught.exception.retain_sources)
                self.assertEqual(len(clock.sleeps), 1)

    def test_a_ready_file_from_before_publication_cannot_authorize_preparation(self) -> None:
        inputs = self.inputs()
        ready = inputs.output / "native-preparation.ready"
        ready.write_text(NONCE)
        with self.assertRaisesRegex(PreparationBlocked, "predates") as caught:
            run(inputs, 1)
        self.assertTrue(caught.exception.retain_sources)
        self.assertFalse((inputs.output / "native-preparation.json").exists())

    def test_workspace_or_exact_config_mutation_blocks_after_readiness(self) -> None:
        for kind in ("workspace", "configuration"):
            with self.subTest(kind=kind):
                inputs = self.inputs()
                def mutate() -> None:
                    if kind == "workspace":
                        (inputs.workspace / "unexpected.txt").write_text("changed during preparation")
                    else:
                        inputs.configuration.write_bytes(b"# changed declaration\n")
                clock = self.accept(inputs, action=mutate)
                with self.assertRaisesRegex(PreparationBlocked, "changed") as caught:
                    run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
                self.assertTrue(caught.exception.retain_sources)

    def test_closed_initialization_failure_is_preserved_as_an_immutable_baseline(self) -> None:
        inputs = self.inputs()
        with Journal(inputs.fixture.path, NONCE, "server") as journal:
            journal.record("started")
            journal.record("initialize", outcome="failed")
            journal.record("eof")
        before = workspace_snapshot(inputs.fixture.path)
        clock = self.accept(inputs)
        baseline = run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
        self.assertEqual(baseline, inputs.fixture.observations())
        self.assertIsInstance(baseline, tuple)
        self.assertEqual([event.event for event in baseline], ["started", "initialize", "eof"])
        self.assertEqual(baseline[1].outcome, "failed")
        self.assertEqual(workspace_snapshot(inputs.fixture.path), before)

    def test_closed_native_setup_without_eof_is_preserved_without_inventing_events(self) -> None:
        for observed in (("started", "protocol-error"), ("started", "initialize", "initialized", "list")):
            with self.subTest(observed=observed):
                inputs = self.inputs()
                with Journal(inputs.fixture.path, NONCE, "server") as journal:
                    for event in observed:
                        journal.record(event)
                before = workspace_snapshot(inputs.fixture.path)
                clock = self.accept(inputs)
                baseline = run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
                self.assertEqual(tuple(event.event for event in baseline), observed)
                self.assertEqual(workspace_snapshot(inputs.fixture.path), before)

    def test_live_writer_cannot_supply_closure_by_recording_eof(self) -> None:
        inputs = self.inputs()
        with Journal(inputs.fixture.path, NONCE, "server") as journal:
            journal.record("started")
            journal.record("eof")
            clock = self.accept(inputs)
            with self.assertRaisesRegex(PreparationBlocked, "writer") as caught:
                run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
        self.assertTrue(caught.exception.retain_sources)

    def test_one_live_writer_among_closed_instances_blocks_the_whole_baseline(self) -> None:
        inputs = self.inputs()
        with Journal(inputs.fixture.path, NONCE, "server") as closed:
            closed.record("started")
            closed.record("eof")
        with Journal(inputs.fixture.path, NONCE, "server") as live:
            live.record("started")
            live.record("eof")
            clock = self.accept(inputs)
            with self.assertRaisesRegex(PreparationBlocked, "writer"):
                run(inputs, 1, clock=clock.clock, sleep=clock.sleep)

    def test_unstamped_empty_or_unsafe_journals_cannot_prove_writer_closure(self) -> None:
        for kind in ("unstamped", "wrong-stamp", "empty", "symlink", "directory", "fifo"):
            with self.subTest(kind=kind):
                inputs = self.inputs()
                with Journal(inputs.fixture.path, NONCE, "server") as journal:
                    journal.record("started")
                    journal.record("eof")
                journal_path = next(inputs.fixture.path.glob("*.jsonl"))
                if kind in ("unstamped", "wrong-stamp"):
                    lines = journal_path.read_bytes().splitlines()
                    first = json.loads(lines[0])
                    first.pop("lease")
                    if kind == "wrong-stamp":
                        first["lease"] = "unknown-protocol"
                    journal_path.write_bytes(json.dumps(first).encode() + b"\n" + b"\n".join(lines[1:]) + b"\n")
                    if kind == "unstamped":
                        self.assertEqual([event.event for event in inputs.fixture.observations()], ["started", "eof"])
                elif kind == "empty":
                    journal_path.write_bytes(b"")
                else:
                    journal_path.unlink()
                    if kind == "symlink":
                        journal_path.symlink_to(inputs.configuration)
                    elif kind == "directory":
                        journal_path.mkdir()
                    elif kind == "fifo":
                        os.mkfifo(journal_path)
                        self.addCleanup(journal_path.unlink)
                before = journal_path.read_bytes() if kind in ("unstamped", "wrong-stamp", "empty") else None
                clock = self.accept(inputs)
                with self.assertRaises(PreparationBlocked) as caught:
                    run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
                self.assertTrue(caught.exception.retain_sources)
                if before is not None:
                    self.assertEqual(journal_path.read_bytes(), before)

    def test_published_writer_with_no_first_record_blocks_during_startup(self) -> None:
        inputs = self.inputs()
        with Journal(inputs.fixture.path, NONCE, "server"):
            clock = self.accept(inputs)
            with self.assertRaisesRegex(PreparationBlocked, "writer") as caught:
                run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
        self.assertTrue(caught.exception.retain_sources)

    def test_tool_hook_or_disconnect_activity_cannot_be_used_as_preparation(self) -> None:
        for event in ("probe", "write", "hook", "call", "disconnect"):
            with self.subTest(event=event):
                inputs = self.inputs()
                with Journal(inputs.fixture.path, NONCE, "server") as journal:
                    journal.record("started")
                    journal.record(event)
                    journal.record("eof")
                clock = self.accept(inputs)
                with self.assertRaisesRegex(PreparationBlocked, "activity") as caught:
                    run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
                self.assertTrue(caught.exception.retain_sources)

    def test_unjournaled_side_effect_or_disconnect_claim_blocks(self) -> None:
        for name in ("effect.txt", "disconnect.claim"):
            inputs = self.inputs()
            marker = inputs.fixture.path / name
            marker.write_text(NONCE + "\n")
            clock = self.accept(inputs)
            with self.subTest(name=name), self.assertRaisesRegex(PreparationBlocked, "claim") as caught:
                run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
            self.assertTrue(caught.exception.retain_sources)
            self.assertTrue(marker.exists())

    def test_uncertain_journal_and_interruption_retain_sources(self) -> None:
        inputs = self.inputs()
        with Journal(inputs.fixture.path, NONCE, "server") as journal:
            journal.record("started")
            journal.record("eof")
        next(inputs.fixture.path.glob("*.jsonl")).write_bytes(b"not-json\n")
        clock = self.accept(inputs)
        with self.assertRaisesRegex(PreparationBlocked, "uncertain") as caught:
            run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
        self.assertTrue(caught.exception.retain_sources)
        inputs = self.inputs()
        def interrupt() -> None:
            raise KeyboardInterrupt()
        clock = ControlledClock(interrupt)
        with self.assertRaisesRegex(PreparationBlocked, "interrupted") as caught:
            run(inputs, 1, clock=clock.clock, sleep=clock.sleep)
        self.assertTrue(caught.exception.retain_sources)


if __name__ == "__main__":
    unittest.main()
