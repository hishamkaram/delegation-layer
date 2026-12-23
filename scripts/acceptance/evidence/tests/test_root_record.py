"""Root identity readers preserve the explicit root capability boundary."""

import json
from pathlib import Path
import tempfile
import unittest

from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.records import _state_root_identity
from scripts.acceptance.evidence.validation import AcceptanceFailure
from scripts.acceptance.lifetime.closure import validate_managed_lifetime_closure


DEVICE_PATH_FEATURES = (
    "namespace-admission-v1",
    "namespace-mutation-lease-v1",
    "workspace-constrained-connector-v1",
    "connector-path-project-v1",
    "device-path-context-v1",
)


class RootRecordContractTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="root-record-contract-")
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name)
        self.record = {
            "schema_version": 1,
            "root_id": "0123456789abcdef0123456789abcdef",
            "created_at": "2026-10-13T00:00:00Z",
        }

    def write_root(self, extra):
        (self.state / "root.json").write_text(json.dumps({**self.record, **extra}), encoding="utf-8")

    def read_with(self, extra):
        self.write_root(extra)
        return _state_root_identity(self.state, "fixture root")

    def test_legacy_and_known_capability_preserve_identity(self):
        expected = self.read_with({})
        for features in ([], ["namespace-admission-v1"], ["namespace-mutation-lease-v1"],
                         ["namespace-admission-v1", "namespace-mutation-lease-v1"],
                         ["namespace-admission-v1", "namespace-admission-v1"],
                         ["namespace-admission-v1", "namespace-mutation-lease-v1",
                          "workspace-constrained-connector-v1"],
                         ["workspace-constrained-connector-v1", "namespace-mutation-lease-v1",
                          "namespace-admission-v1", "workspace-constrained-connector-v1"],
                         ["namespace-admission-v1", "namespace-mutation-lease-v1",
                          "workspace-constrained-connector-v1", "connector-path-project-v1"],
                         list(DEVICE_PATH_FEATURES)):
            with self.subTest(features=features):
                self.assertEqual(self.read_with({"required_features": features}), expected)

    def test_empty_root_accepts_retention_independently_of_connector_features(self):
        for features in (list(DEVICE_PATH_FEATURES), ["task-retention-v1"],
                         ["task-retention-v1", *DEVICE_PATH_FEATURES]):
            with self.subTest(features=features):
                self.write_root({"required_features": features})
                self.assertEqual(
                    validate_managed_lifetime_closure(self.state, ()),
                    {"root_id": self.record["root_id"], "tasks": {}, "inspections": {}},
                )
                self.assertEqual({entry.name for entry in self.state.iterdir()}, {"root.json"})

    def test_retirement_record_cannot_prove_requested_lifetime_closure(self):
        self.write_root({"required_features": ["task-retention-v1"]})
        (self.state / "tasks").mkdir()
        task_id = "b" * 32
        retired = self.state / ".retention" / "ids" / f"{task_id}.json"
        retired.parent.mkdir(parents=True)
        # Mirrors validRetirementRecord in internal/task/retirement/record_test.go.
        retired.write_bytes(canonical_go_json({
            "schema_version": 1,
            "root_id": self.record["root_id"],
            "task_id": task_id,
            "request_sha256": "1" * 64,
            "meta_sha256": "2" * 64,
            "closure_kind": "registered-native",
            "closure_reference": "lifetime/worker-wait.json",
            "closure_reference_sha256": "3" * 64,
            "publication": "committed",
            "outcome_evidence_sha256": "4" * 64,
            "session_release_sha256": "5" * 64,
            "source": {"inode": 2, "parent_inode": 3},
            "closed_at": "2026-12-01T00:00:00Z",
            "retired_at": "2026-12-10T00:00:00Z",
        }))
        with self.assertRaisesRegex(AcceptanceFailure, f"ordinary task directory is missing for {task_id}"):
            validate_managed_lifetime_closure(self.state, (task_id,))

    def test_retention_does_not_bypass_root_validation(self):
        for field, value, reason in (
                ("schema_version", True, "schema mismatch"),
                ("root_id", "not-a-root", "no valid root identity"),
                ("created_at", "2026-02-30T00:00:00Z", "not a valid timestamp"),
                ("context_binding", {}, "unknown or missing fields")):
            with self.subTest(field=field):
                self.write_root({"required_features": ["task-retention-v1"], field: value})
                with self.assertRaisesRegex(AcceptanceFailure, reason):
                    validate_managed_lifetime_closure(self.state, ())

    def test_retention_does_not_supply_connector_dependencies(self):
        for feature, reason in (
                ("workspace-constrained-connector-v1", "workspace constraint requires"),
                ("connector-path-project-v1", "path project requires"),
                ("device-path-context-v1", "device path context requires")):
            with self.subTest(feature=feature):
                self.write_root({"required_features": ["task-retention-v1", feature]})
                with self.assertRaisesRegex(AcceptanceFailure, reason):
                    validate_managed_lifetime_closure(self.state, ())

    def test_device_path_feature_requires_path_project_feature(self):
        features = [feature for feature in DEVICE_PATH_FEATURES
                    if feature != "connector-path-project-v1"]
        with self.assertRaisesRegex(AcceptanceFailure, "device path context requires path project support"):
            self.read_with({"required_features": features})

    def test_device_path_feature_preserves_transitive_dependencies(self):
        for missing in DEVICE_PATH_FEATURES[:3]:
            features = [feature for feature in DEVICE_PATH_FEATURES if feature != missing]
            with self.subTest(missing=missing):
                with self.assertRaisesRegex(AcceptanceFailure, "requires connector namespace"):
                    self.read_with({"required_features": features})

    def test_device_path_feature_does_not_bypass_root_validation(self):
        for field, value in (("schema_version", True), ("root_id", "not-a-root"),
                             ("created_at", "not-a-timestamp")):
            with self.subTest(field=field):
                with self.assertRaises(AcceptanceFailure):
                    self.read_with({"required_features": list(DEVICE_PATH_FEATURES), field: value})

    def test_workspace_feature_requires_both_namespace_features(self):
        for features in (["workspace-constrained-connector-v1"],
                         ["namespace-admission-v1", "workspace-constrained-connector-v1"],
                         ["namespace-mutation-lease-v1", "workspace-constrained-connector-v1"]):
            with self.subTest(features=features):
                with self.assertRaisesRegex(AcceptanceFailure, "requires connector namespace features"):
                    self.read_with({"required_features": features})

    def test_path_feature_requires_namespace_and_workspace_features(self):
        dependencies = ["namespace-admission-v1", "namespace-mutation-lease-v1",
                        "workspace-constrained-connector-v1"]
        for missing in range(len(dependencies)):
            features = [feature for index, feature in enumerate(dependencies) if index != missing]
            features.append("connector-path-project-v1")
            with self.subTest(missing=dependencies[missing]):
                with self.assertRaisesRegex(AcceptanceFailure, "requires connector namespace"):
                    self.read_with({"required_features": features})

    def test_unknown_or_malformed_required_features_are_rejected(self):
        for features in (None, True, "namespace-admission-v1", [1], [None], ["future-v2"],
                         ["task-retention-v1", "future-v2"], ["task-retention-v1", None],
                         ["task-retention-v1", "root-context-binding-v1"],
                         ["namespace-admission-v1", "future-v2"],
                         ["workspace-constrained-connector-v1", "future-v2"],
                         [*DEVICE_PATH_FEATURES, "future-v2"], [*DEVICE_PATH_FEATURES, None]):
            with self.subTest(features=features):
                with self.assertRaisesRegex(AcceptanceFailure, "unsupported required features"):
                    self.read_with({"required_features": features})

    def test_unknown_root_fields_remain_rejected(self):
        for features in (["namespace-admission-v1"], list(DEVICE_PATH_FEATURES)):
            with self.subTest(features=features):
                with self.assertRaisesRegex(AcceptanceFailure, "unknown or missing fields"):
                    self.read_with({"required_features": features, "unknown": True})
