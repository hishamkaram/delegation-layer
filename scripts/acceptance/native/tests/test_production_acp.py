"""The native harness proves production OpenCode ACP from admitted task records."""

from argparse import Namespace
from collections.abc import Mapping

from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock

from scripts.acceptance.testing.statfault import failing_lstat
from scripts.acceptance.native.tests.support import fixture_record
from scripts.acceptance.native import workflow as gate
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.evidence.files import digest
from scripts.acceptance.evidence.files import read_json
from scripts.acceptance.evidence.files import write_json
from scripts.acceptance.native import operations as operations_impl
from scripts.acceptance.native.production_acp import ProductionAcpEvidence
from scripts.acceptance.native.production_acp import production_acp_marker


ROOT = "e" * 32
FRESH = "1" * 32
RESUME = "2" * 32
PREDICATE = {"adapter": "opencode:run", "mode": "workspace-write",
             "version": "acp-v2", "sha256": "f" * 64}
HISTORICAL_PREDICATE = {**PREDICATE, "version": "acp-v1"}


class AcpTask:
    """One on-disk admitted OpenCode task with the records the core writes."""

    def __init__(self, base: Path, task_id: str, *, prior: Mapping[str, object] | None = None,
                 predicate: Mapping[str, object] = PREDICATE):
        self.task_id = task_id
        self.directory = base / "tasks" / task_id
        (self.directory / "raw").mkdir(parents=True)
        self.record: dict[str, object] = {"root_id": ROOT, "task_id": task_id, "provider": "opencode:run",
                       "requested_config": {"permission": "workspace-write"},
                       "prior_session": prior}
        write_json(self.directory / "task.json", self.record)
        self.spec_digest = digest(self.directory / "task.json")
        self.meta: dict[str, object] = {"root_id": ROOT, "task_id": task_id, "spec_sha256": self.spec_digest,
                     "requested_config": {"permission": "workspace-write"},
                     "effective_config": {"policy": {"profile_revision": "opencode-acp-v1"}},
                     "predicate": dict(predicate)}
        self.write_meta()
        write_json(self.directory / "provider.exit", {
            "task_id": task_id, "predicate": dict(predicate), "exit_code": 0, "error": "",
            "raw_manifest": [{"path": "raw/stderr"}, {"path": "raw/stdout"}],
            "manifest_sha256": "a" * 64,
        })
        write_json(self.directory / "outcome.json", {
            "task_id": task_id, "verdict": "committed", "predicate": dict(predicate),
            "evidence_sha256": "a" * 64,
        })

    def write_meta(self) -> None:
        write_json(self.directory / "meta.json", self.meta, replace=True)
        self.meta_digest = digest(self.directory / "meta.json")
        write_json(self.directory / "provider.ref.json", {
            "root_id": ROOT, "task_id": self.task_id, "provider": "opencode:run",
            "spec_sha256": self.spec_digest, "meta_sha256": self.meta_digest,
            "conversation_id": "ses-acp-1",
        }, replace=True)

    def marker(self, committed: bool = True) -> dict[str, object]:
        return production_acp_marker(
            task_id=self.task_id, directory=self.directory, record=self.record, meta=self.meta,
            meta_digest=self.meta_digest, spec_digest=self.spec_digest, committed=committed)


class ProductionAcpMarkerTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="native-production-acp-")
        self.addCleanup(temporary.cleanup)
        self.base = Path(temporary.name)
        self.fresh = AcpTask(self.base, FRESH)

    def test_committed_acp_task_projects_bound_digests_without_raw_output(self):
        marker = self.fresh.marker()
        self.assertEqual(marker, {
            "task_id": FRESH, "session_id": "ses-acp-1", "predecessor_task_id": None,
            "profile_revision": "opencode-acp-v1", "predicate_version": "acp-v2",
            "predicate_sha256": "f" * 64, "spec_sha256": self.fresh.spec_digest,
            "meta_sha256": self.fresh.meta_digest, "noninteractive": True,
            "interaction_journal": "absent", "publication": "committed",
            "manifest_sha256": "a" * 64,
            "seal_sha256": digest(self.fresh.directory / "provider.exit"),
            "outcome_sha256": digest(self.fresh.directory / "outcome.json"),
        })

    def test_resume_binds_the_exact_predecessor_session(self):
        prior = {"provider": "opencode:run", "predecessor_task_id": FRESH,
                 "conversation_id": "ses-acp-1"}
        self.assertEqual(AcpTask(self.base, RESUME, prior=prior).marker()["predecessor_task_id"], FRESH)
        for key, value in (("conversation_id", "ses-fresh-fallback"),
                           ("predecessor_task_id", "not-a-task"), ("provider", "codex:exec")):
            with self.subTest(key=key):
                task = AcpTask(self.base / key, RESUME, prior={**prior, key: value})
                with self.assertRaisesRegex(AcceptanceFailure, "exact predecessor ACP session"):
                    task.marker()

    def test_legacy_run_or_wrong_predicate_is_never_production_acp(self):
        for label, change, message in (
                ("native-v2 run", {"effective_config": {"policy": {"profile_revision": "opencode-native-v2"}}},
                 "production OpenCode ACP profile"),
                ("pure profile", {"effective_config": {}}, "production OpenCode ACP profile"),
                ("run predicate", {"predicate": {**PREDICATE, "version": "native-v1"}},
                 "production ACP predicate"),
                ("other adapter", {"predicate": {**PREDICATE, "adapter": "codex:exec"}},
                 "production ACP predicate")):
            with self.subTest(label=label):
                task = AcpTask(self.base / label.replace(" ", "-"), FRESH)
                task.meta = {**task.meta, **change}
                task.write_meta()
                with self.assertRaisesRegex(AcceptanceFailure, message):
                    task.marker()

    def test_coherent_historical_acp_task_is_not_current_production_acp(self):
        committed = AcpTask(self.base / "committed", FRESH, predicate=HISTORICAL_PREDICATE)
        unpublished = AcpTask(self.base / "unpublished", FRESH, predicate=HISTORICAL_PREDICATE)
        (unpublished.directory / "outcome.json").unlink()
        for label, task, publishes in (("committed", committed, True),
                                       ("unpublished", unpublished, False)):
            with self.subTest(source=label):
                with self.assertRaisesRegex(AcceptanceFailure,
                                            "does not bind the production ACP predicate"):
                    task.marker(committed=publishes)
        control = AcpTask(self.base / "current", FRESH)
        self.assertEqual(control.marker()["predicate_version"], "acp-v2")

    def test_interactive_request_or_interaction_journal_is_refused(self):
        for target in ("record", "meta"):
            with self.subTest(target=target):
                task = AcpTask(self.base / target, FRESH)
                requested = getattr(task, target)["requested_config"]
                requested["interactive"] = True
                with self.assertRaisesRegex(AcceptanceFailure, "requested interactive"):
                    task.marker()
        for entry in ("interaction", ".interaction.lock", "raw/interaction"):
            with self.subTest(entry=entry):
                task = AcpTask(self.base / entry.replace("/", "-"), FRESH)
                (task.directory / entry).mkdir()
                with self.assertRaisesRegex(AcceptanceFailure, "user interaction journal"):
                    task.marker()

    def test_an_uninspectable_journal_entry_keeps_its_label_and_cause(self):
        denied = PermissionError(13, "injected permission denied")
        with failing_lstat(self.fresh.directory / "interaction", denied), \
                self.assertRaisesRegex(AcceptanceFailure,
                                       f"task {FRESH} interaction entry interaction cannot be inspected") as raised:
            self.fresh.marker()
        self.assertIs(raised.exception.__cause__, denied)

    def test_session_and_core_seal_tampering_is_refused(self):
        reference = read_json(self.fresh.directory / "provider.ref.json")
        write_json(self.fresh.directory / "provider.ref.json",
                        {**reference, "meta_sha256": "0" * 64}, replace=True)
        with self.assertRaisesRegex(AcceptanceFailure, "exact ACP session binding"):
            self.fresh.marker()
        for index, (name, change) in enumerate((
                ("provider.exit", {"predicate": {**PREDICATE, "version": "native-v1"}}),
                ("provider.exit", {"raw_manifest": [{"path": "raw/interaction"}]}),
                ("outcome.json", {"verdict": "rejected"}),
                ("outcome.json", {"evidence_sha256": "b" * 64}))):
            with self.subTest(name=name, change=change):
                task = AcpTask(self.base / f"seal-{index}", FRESH)
                record = read_json(task.directory / name)
                write_json(task.directory / name, {**record, **change}, replace=True)
                with self.assertRaisesRegex(AcceptanceFailure, "committed production ACP core seal"):
                    task.marker()

    def test_uncommitted_timeout_source_records_only_that_it_published_nothing(self):
        (self.fresh.directory / "outcome.json").unlink()
        marker = self.fresh.marker(committed=False)
        self.assertEqual(
            (marker["publication"], marker["manifest_sha256"], marker["seal_sha256"],
             marker["outcome_sha256"]), ("unpublished", None, None, None))
        published = AcpTask(self.base / "published", FRESH)
        with self.assertRaisesRegex(AcceptanceFailure, "published an outcome"):
            published.marker(committed=False)


    def test_timeout_resume_pair_projects_the_current_predicate_and_unchanged_profile(self):
        source = AcpTask(self.base / "source", FRESH)
        (source.directory / "outcome.json").unlink()
        prior = {"provider": "opencode:run", "predecessor_task_id": FRESH,
                 "conversation_id": "ses-acp-1"}
        resume = AcpTask(self.base / "resume", RESUME, prior=prior)
        owner = ProductionAcpEvidence()
        owner.record(FRESH, source.marker(committed=False))
        owner.record(RESUME, resume.marker())
        receipt = owner.receipt({"timeout_source": FRESH, "timeout_resume": RESUME})
        self.assertEqual((receipt["schema_version"], receipt["profile_revision"],
                          receipt["predicate_version"]), (1, "opencode-acp-v1", "acp-v2"))
        turns = {alias: fixture_record(turn) for alias, turn in fixture_record(receipt["tasks"]).items()}
        self.assertEqual({alias: (turn["publication"], turn["predicate_version"],
                                  turn["profile_revision"])
                          for alias, turn in turns.items()},
                         {"timeout_source": ("unpublished", "acp-v2", "opencode-acp-v1"),
                          "timeout_resume": ("committed", "acp-v2", "opencode-acp-v1")})
        self.assertEqual(turns["timeout_resume"]["predecessor_task_id"], FRESH)


class ProductionAcpOwnerTests(unittest.TestCase):
    def test_owner_records_each_task_once_and_requires_exact_coverage(self):
        owner = ProductionAcpEvidence()
        marker: dict[str, object] = {"task_id": FRESH, "publication": "committed"}
        owner.record(FRESH, marker)
        owner.record(FRESH, dict(marker))
        with self.assertRaisesRegex(AcceptanceFailure, "changed its production ACP marker"):
            owner.record(FRESH, {**marker, "publication": "unpublished"})
        with self.assertRaisesRegex(AcceptanceFailure, "marker identity"):
            owner.record(RESUME, marker)
        with self.assertRaisesRegex(AcceptanceFailure, "coverage is incomplete"):
            owner.receipt({"fresh": FRESH, "resume": RESUME})
        receipt = owner.receipt({"fresh": FRESH})
        self.assertEqual((receipt["kind"], receipt["profile_revision"], receipt["tasks"]),
                         ("opencode-production-acp", "opencode-acp-v1", {"fresh": marker}))

    def test_success_receipt_projection_is_opencode_only(self):
        operation = object.__new__(gate.NativeAcceptance)
        operation.provider = "codex:exec"
        self.assertEqual(operations_impl.production_acp_receipt(operation, {"fresh": FRESH}), {})
        operation.provider = "opencode:run"
        with self.assertRaisesRegex(AcceptanceFailure, "coverage is incomplete"):
            operation.production_acp_receipt({"fresh": FRESH})
        operation._production_acp.record(FRESH, {"task_id": FRESH})
        self.assertEqual(fixture_record(operation.production_acp_receipt({"fresh": FRESH})["production_acp"])["tasks"],
                         {"fresh": {"task_id": FRESH}})


class ProductionAcpBindingWiringTests(unittest.TestCase):
    def operation(self, provider: str, task: AcpTask) -> gate.NativeAcceptance:
        operation = object.__new__(gate.NativeAcceptance)
        operation.root_id = ROOT
        operation.provider = provider
        operation._request_binding = Mock(return_value=(
            task.directory, task.record, task.meta, task.meta_digest,
            task.spec_digest, task.directory / "brief.md"))
        operation._validate_task_selection = Mock()
        operation._validate_task_policy = Mock(return_value=PREDICATE)
        operation._validate_task_provider_receipts = Mock(return_value="a" * 64)
        operation._validate_task_outcome = Mock()
        return operation

    def test_task_binding_records_the_marker_from_the_admitted_records(self):
        with tempfile.TemporaryDirectory(prefix="native-acp-binding-") as directory:
            task = AcpTask(Path(directory), FRESH)
            operation = self.operation("opencode:run", task)
            operation.task_binding(FRESH)
            self.assertEqual(fixture_record(operation._production_acp.receipt({"fresh": FRESH})["tasks"])["fresh"],
                             task.marker())
            codex = self.operation("codex:exec", task)
            codex.task_binding(FRESH)
            self.assertEqual(codex.production_acp_receipt({"fresh": FRESH}), {})
            with self.assertRaisesRegex(AcceptanceFailure, "coverage is incomplete"):
                codex._production_acp.receipt({"fresh": FRESH})

            fixture_record(fixture_record(task.meta["effective_config"])["policy"])["profile_revision"] = "opencode-native-v2"
            task.write_meta()
            legacy = self.operation("opencode:run", task)
            with self.assertRaisesRegex(AcceptanceFailure, "production OpenCode ACP profile"):
                legacy.task_binding(FRESH)

    def test_timeout_source_binding_records_an_unpublished_marker(self):
        with tempfile.TemporaryDirectory(prefix="native-acp-timeout-binding-") as directory:
            task = AcpTask(Path(directory), FRESH)
            (task.directory / "outcome.json").unlink()
            operation = self.operation("opencode:run", task)
            operation.state = Path(directory)
            operation.mode = "workspace-write"
            operation.args = Namespace(model=None, effort=None)
            self.assertEqual(operation.timeout_source_binding(FRESH), task.directory)
            marker = fixture_record(operation._production_acp.receipt({"timeout_source": FRESH})["tasks"])
            self.assertEqual(fixture_record(marker["timeout_source"])["publication"], "unpublished")
