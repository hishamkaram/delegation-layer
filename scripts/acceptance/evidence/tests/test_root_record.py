"""Root identity readers preserve the explicit connector capability boundary."""

import json
from pathlib import Path
import tempfile
import unittest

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

    def read_with(self, extra):
        (self.state / "root.json").write_text(json.dumps({**self.record, **extra}), encoding="utf-8")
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

    def test_device_path_empty_root_uses_managed_closure_reader(self):
        (self.state / "root.json").write_text(
            json.dumps({**self.record, "required_features": list(DEVICE_PATH_FEATURES)}),
            encoding="utf-8",
        )
        self.assertEqual(
            validate_managed_lifetime_closure(self.state, ()),
            {"root_id": self.record["root_id"], "tasks": {}, "inspections": {}},
        )
        self.assertEqual({entry.name for entry in self.state.iterdir()}, {"root.json"})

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
