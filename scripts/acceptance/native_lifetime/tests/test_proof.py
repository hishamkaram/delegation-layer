import contextlib
import hashlib
import io
import json
import os
import tempfile
import unittest
import sys
from pathlib import Path
from unittest.mock import patch


repository_root = str(Path(__file__).resolve().parents[4])
if repository_root not in sys.path:
    sys.path.insert(0, repository_root)

from scripts.acceptance.processes.control.contracts import BoundedCommandResult
from scripts.acceptance.testing.record_fixtures import object_at
from scripts.acceptance.testing.resources import open_descriptors

if __package__ in {None, ""}:
    sys.path.insert(0, str(Path(__file__).resolve().parents[4]))

from scripts.acceptance.native_lifetime import cli as proof
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.native_lifetime.contract import _primitive_digest, native_go_architecture, validate_receipt


def expected_source() -> tuple[str, str, str]:
    return ("3" * 40, "4" * 64, "5" * 64)


def fixture_receipt(host_os: str, backend: str, assurance_name: str) -> dict[str, object]:
    primitive_name = {
        ("linux", "cgroup-v2"): "cgroup-v2 cgroup.kill with setsid descendant",
        ("linux", "process-group"): "Linux private session with owner-bound process termination",
        ("darwin", "process-group"): "Darwin private session with process identity-checked termination",
    }[(host_os, backend)]
    observation = (
        "setsid descendant terminated; command Wait consumed once; scope empty and destroyed"
        if backend == "cgroup-v2"
        else "prepared child terminated; command Wait consumed once; scope empty and destroyed"
    )
    primitive: dict[str, object] = {
        "schema_version": 2,
        "host_os": host_os,
        "host_kernel": "Linux 6.8.0" if host_os == "linux" else "Darwin 25.0.0",
        "architecture": "amd64" if host_os == "linux" else "arm64",
        "backend": backend,
        "assurance": assurance_name,
        "test": "TestNativeBackendProof",
        "primitive": primitive_name,
        "observed": observation,
        "plan_sha256": "1" * 64,
        "scope_identity_sha256": "2" * 64,
        "source": {
            "revision": "3" * 40,
            "package_sha256": "4" * 64,
            "gate_sha256": "5" * 64,
        },
        "binary": {
            "name": "lifetime.test",
            "path": "/installed/lifetime.test",
            "size_bytes": 1024,
            "go_version": "go1.27.2",
        },
        "verdict": "passed",
    }
    primitive_bytes = json.dumps(primitive, separators=(",", ":"), ensure_ascii=True).encode("ascii")
    limits = [
        "fixture_only_no_live_provider_acceptance",
        "application_lifetime_owner_lease_not_exercised",
        "cooperative_scope_owner_loss_remains_unverifiable"
        if backend == "process-group"
        else "cgroup_proof_limited_to_recorded_kernel_and_exercised_primitive",
    ]
    return {
        "schema_version": 2,
        "claim_class": "native-lifetime",
        "primitive_receipt": primitive,
        "assurance_receipt": {
            "schema_version": 1,
            "primitive_receipt_sha256": hashlib.sha256(primitive_bytes).hexdigest(),
            "assurance": assurance_name,
            "owner": "native proof test process",
            "lease": "test invocation owns the created scope until cleanup",
            "proof": "production Prepare selected the backend; CreatePrepared created it; the observed child was waited and the scope was proven empty before destruction",
            "unresolved_limits": limits,
        },
        "last_stage": "scope-released",
        "cleanup_status": "released",
        "retained_evidence": [],
        "unresolved_evidence": [],
        "failure": {"code": "none", "stage": "", "message": ""},
        "verdict": "passed",
    }


class NativeLifetimeProofTests(unittest.TestCase):
    def test_gate_clears_only_the_selected_receipt_before_preflight(self) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output = root / "chosen.json"
            output.write_text("previous proof", encoding="utf-8")
            sibling = root / "chosen.json.tmp"
            sibling.write_bytes(b"another invocation")
            identity = sibling.stat()
            with patch.object(proof, "native_os", side_effect=RuntimeError("preflight failed")), \
                    self.assertRaisesRegex(RuntimeError, "preflight failed"):
                proof.run_gate(output, root)
            self.assertFalse(output.exists())
            self.assertTrue(sibling.is_file())
            self.assertEqual(sibling.read_bytes(), b"another invocation")
            self.assertEqual(sibling.stat().st_ino, identity.st_ino)

    def test_gate_validates_the_actual_receipt_bytes_after_wait(self) -> None:
        host = BoundedCommandResult(0, b"linux\namd64\nlinux\namd64\n")
        receipt = json.dumps(fixture_receipt("linux", "process-group", "cooperative"))
        for encoding, status in (("utf-8", 0), ("utf-16", 1)):
            with self.subTest(encoding=encoding), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                output = root / "proof.json"
                stderr = root / "stderr"
                stderr.write_bytes(b"")
                diagnostics = io.StringIO()
                result = io.StringIO()

                def finish(**_kwargs):
                    self.assertFalse(output.exists())
                    output.write_bytes(receipt.encode(encoding))
                    return 0

                with patch.object(proof, "native_os", return_value="linux"), \
                        patch.object(proof.platform, "machine", return_value="x86_64"), \
                        patch.object(proof, "source_fingerprint", return_value=expected_source()), \
                        patch.object(proof, "run_bounded_command", return_value=host), \
                        patch.object(proof.shutil, "which", return_value="/installed/go"), \
                        patch.object(proof.Processes, "start") as start, \
                        contextlib.redirect_stdout(result), contextlib.redirect_stderr(diagnostics):
                    start.return_value.wait.side_effect = finish
                    start.return_value.output.return_value = b""
                    start.return_value.stderr_path = stderr
                    self.assertEqual(proof.run_gate(output, root), status)
                start.return_value.wait.assert_called_once()
                if status:
                    self.assertIn("not valid UTF-8 JSON", diagnostics.getvalue())
                    self.assertNotIn("native lifetime proof receipt:", result.getvalue())
                else:
                    self.assertIn("native lifetime proof receipt:", result.getvalue())

    def test_gate_releases_capture_pins_on_setup_and_start_failures(self) -> None:
        host = BoundedCommandResult(0, b"linux\namd64\nlinux\namd64\n")
        for setup in (True, False):
            with self.subTest(stage="setup" if setup else "start"), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary).resolve()
                owner = proof.DirectoryOwner()
                release = owner.release
                primary = OSError("setup refused") if setup else RuntimeError("start refused")
                diagnostics = io.StringIO()

                def settle():
                    release()
                    if not setup:
                        raise OSError("release refused")

                barrier = patch.object(os, "fsync", side_effect=primary) if setup else contextlib.nullcontext()
                before = open_descriptors()
                with patch.object(proof, "native_os", return_value="linux"), \
                        patch.object(proof.platform, "machine", return_value="x86_64"), \
                        patch.object(proof, "source_fingerprint", return_value=expected_source()), \
                        patch.object(proof, "run_bounded_command", return_value=host), \
                        patch.object(proof.shutil, "which", return_value="/installed/go"), \
                        patch.object(proof, "DirectoryOwner", return_value=owner), \
                        patch.object(owner, "release", side_effect=settle) as released, \
                        patch.object(proof.Processes, "start", side_effect=primary) as start, \
                        contextlib.redirect_stderr(diagnostics), barrier:
                    try:
                        with self.assertRaises((OSError, RuntimeError)) as raised:
                            proof.run_gate(root / "proof.json", root)
                        self.assertEqual(open_descriptors(), before)
                        released.assert_called_once()
                        self.assertIs(raised.exception, primary)
                        if setup:
                            start.assert_not_called()
                        else:
                            start.assert_called_once()
                            self.assertIn("release refused", " ".join(primary.__notes__))
                            self.assertIn("capture release failed", diagnostics.getvalue())
                        self.assertEqual(len(list(root.glob("proof-processes-*"))), 1)
                    finally:
                        if not released.called:
                            release()

    def test_accepts_installed_path_metadata_without_program_digest(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        receipt["schema_version"] = 2
        primitive = object_at(receipt, "primitive_receipt")
        primitive["schema_version"] = 2
        primitive["binary"] = {
            "name": "lifetime.test", "path": "/installed/lifetime.test",
            "size_bytes": 1024, "go_version": "go1.27.3",
        }
        object_at(receipt, "assurance_receipt")["primitive_receipt_sha256"] = hashlib.sha256(
            canonical_go_json(primitive, newline=False)).hexdigest()
        self.assertEqual(validate_receipt(receipt, "linux", "amd64", expected_source()), [])

    def test_primitive_data_digest_matches_go_unicode_and_html_encoding(self) -> None:
        primitive = {"binary": {
            "name": "lifetime.test", "path": "/installed/café<&>/lifetime.test",
            "size_bytes": 1, "go_version": "go1.27.3",
        }}
        # Same independent byte fixture as TestNativeProofInstalledBinaryJSONParity.
        encoded = ('{"binary":{"name":"lifetime.test",'
                   '"path":"/installed/café\\u003c\\u0026\\u003e/lifetime.test",'
                   '"size_bytes":1,"go_version":"go1.27.3"}}').encode("utf-8")
        self.assertEqual(_primitive_digest(primitive), hashlib.sha256(encoded).hexdigest())

    def test_installed_binary_metadata_refuses_malformed_or_legacy_hash_shapes(self) -> None:
        for changes in (
                {"path": "relative/lifetime.test"},
                {"path": "/installed/../lifetime.test"},
                {"path": "/installed/\x00/lifetime.test"},
                {"path": "/installed/another-name"},
                {"path": None}, {"path": []},
                {"sha256": "a" * 64},
                {"size_bytes": True}, {"size_bytes": 0},
                {"size_bytes": -1}, {"size_bytes": 1 << 63},
        ):
            with self.subTest(changes=changes):
                receipt = fixture_receipt("linux", "process-group", "cooperative")
                self.assertEqual(validate_receipt(receipt, "linux", "amd64", expected_source()), [])
                primitive = object_at(receipt, "primitive_receipt")
                object_at(primitive, "binary").update(changes)
                object_at(receipt, "assurance_receipt")["primitive_receipt_sha256"] = hashlib.sha256(
                    canonical_go_json(primitive, newline=False)).hexdigest()
                expected = ("test binary identity is incomplete" if "sha256" in changes else
                            "test binary installed path is invalid" if "path" in changes else
                            "test binary size metadata is invalid")
                self.assertEqual(validate_receipt(receipt, "linux", "amd64", expected_source()), [expected])

    def test_unencodable_primitive_returns_validation_error(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        object_at(receipt, "primitive_receipt", "binary")["path"] = "/installed/\ud800/lifetime.test"
        self.assertIn("primitive receipt cannot be canonically encoded",
                      validate_receipt(receipt, "linux", "amd64", expected_source()))

    def test_binary_size_metadata_has_no_obsolete_content_read_budget(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        primitive = object_at(receipt, "primitive_receipt")
        object_at(primitive, "binary")["size_bytes"] = 512 * 1024 * 1024
        object_at(receipt, "assurance_receipt")["primitive_receipt_sha256"] = hashlib.sha256(
            canonical_go_json(primitive, newline=False)).hexdigest()
        self.assertEqual(validate_receipt(receipt, "linux", "amd64", expected_source()), [])

    def test_old_program_hash_proof_schema_is_explicitly_refused(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        receipt["schema_version"] = 1
        primitive = object_at(receipt, "primitive_receipt")
        primitive["schema_version"] = 1
        del object_at(primitive, "binary")["path"]
        object_at(primitive, "binary")["sha256"] = "a" * 64  # Historical receipt data only.
        object_at(receipt, "assurance_receipt")["primitive_receipt_sha256"] = hashlib.sha256(
            canonical_go_json(primitive, newline=False)).hexdigest()
        errors = validate_receipt(receipt, "linux", "amd64", expected_source())
        self.assertIn("receipt schema or claim class is invalid", errors)
        self.assertIn("primitive proof verdict is invalid", errors)
        self.assertIn("test binary identity is incomplete", errors)

    def test_json_containers_in_primitive_verdict_return_validation_errors(self) -> None:
        for verdict in ([], {}):
            with self.subTest(verdict=verdict):
                receipt = fixture_receipt("linux", "process-group", "cooperative")
                object_at(receipt, "primitive_receipt")["verdict"] = verdict
                errors = validate_receipt(receipt, "linux", "amd64", expected_source())
                self.assertIn("primitive proof verdict is invalid", errors)

    def test_json_containers_in_failure_code_return_validation_errors(self) -> None:
        for code in ([], {}):
            with self.subTest(code=code):
                receipt = fixture_receipt("linux", "process-group", "cooperative")
                receipt["verdict"] = "failed"
                receipt["failure"] = {"code": code, "stage": "scope-released", "message": "failure"}
                errors = validate_receipt(receipt, "linux", "amd64", expected_source())
                self.assertIn("receipt failure details are invalid", errors)

    def test_json_containers_in_cleanup_status_return_validation_errors(self) -> None:
        for status in ([], {}):
            with self.subTest(status=status):
                receipt = fixture_receipt("linux", "process-group", "cooperative")
                receipt["cleanup_status"] = status
                errors = validate_receipt(receipt, "linux", "amd64", expected_source())
                self.assertIn("receipt cleanup status is missing or unresolved", errors)

    def test_maps_uname_architecture_to_go_architecture(self) -> None:
        self.assertEqual(native_go_architecture("x86_64"), "amd64")
        self.assertEqual(native_go_architecture("aarch64"), "arm64")
        self.assertEqual(native_go_architecture("arm64"), "arm64")

    def test_accepts_each_native_backend_row(self) -> None:
        cases = (
            ("linux", "amd64", "cgroup-v2", "exact"),
            ("linux", "amd64", "process-group", "cooperative"),
            ("darwin", "arm64", "process-group", "cooperative"),
        )
        for host_os, arch, backend, assurance_name in cases:
            with self.subTest(host_os=host_os, backend=backend):
                receipt = fixture_receipt(host_os, backend, assurance_name)
                self.assertEqual(validate_receipt(receipt, host_os, arch, expected_source()), [])

    def test_rejects_inconclusive_or_missing_receipt_fields(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        receipt["verdict"] = "inconclusive"
        del receipt["assurance_receipt"]
        errors = validate_receipt(receipt, "linux", "amd64", expected_source())
        self.assertIn("native lifetime proof verdict is not passed", errors)
        self.assertIn("primitive and assurance receipts are required", errors)

    def test_rejects_backend_that_disagrees_with_native_matrix(self) -> None:
        receipt = fixture_receipt("darwin", "process-group", "cooperative")
        primitive = object_at(receipt, "primitive_receipt")
        self.assertIsInstance(primitive, dict)
        primitive["backend"] = "cgroup-v2"
        errors = validate_receipt(receipt, "darwin", "arm64", expected_source())
        self.assertIn("receipt backend and assurance do not match the native backend matrix", errors)

    def test_rejects_changed_primitive_without_assurance_rebinding(self) -> None:
        receipt = fixture_receipt("linux", "cgroup-v2", "exact")
        primitive = object_at(receipt, "primitive_receipt")
        self.assertIsInstance(primitive, dict)
        primitive["observed"] = "different observation"
        errors = validate_receipt(receipt, "linux", "amd64", expected_source())
        self.assertIn("assurance receipt does not bind the primitive receipt", errors)

    def test_rejects_different_host_architecture(self) -> None:
        errors = validate_receipt(
            fixture_receipt("linux", "process-group", "cooperative"), "linux", "arm64", expected_source()
        )
        self.assertIn("receipt host does not match the native runner", errors)

    def test_binds_each_prelaunch_source_identity_field(self) -> None:
        field_errors = {
            "revision": "receipt source revision does not match the pre-launch fingerprint",
            "package_sha256": "receipt source package hash does not match the pre-launch fingerprint",
            "gate_sha256": "receipt source gate hash does not match the pre-launch fingerprint",
        }
        for field, expected_error in field_errors.items():
            with self.subTest(field=field):
                receipt = fixture_receipt("linux", "process-group", "cooperative")
                source = object_at(receipt, "primitive_receipt", "source")
                self.assertIsInstance(source, dict)
                source[field] = "f" * (40 if field == "revision" else 64)
                errors = validate_receipt(receipt, "linux", "amd64", expected_source())
                self.assertIn(expected_error, errors)

    def test_success_binds_cleanup_and_resource_evidence(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        receipt["cleanup_status"] = "scope-retained"
        receipt["retained_evidence"] = ["native-scope:scope_identity_sha256=2" * 32]
        receipt["unresolved_evidence"] = ["destroy-empty-failed"]
        errors = validate_receipt(receipt, "linux", "amd64", expected_source())
        self.assertIn("passed receipt cleanup is not released", errors)
        self.assertIn("passed receipt retains unresolved resource evidence", errors)

    def test_failed_receipt_requires_structured_failure_shape(self) -> None:
        receipt = fixture_receipt("linux", "process-group", "cooperative")
        receipt["verdict"] = "failed"
        primitive = object_at(receipt, "primitive_receipt")
        self.assertIsInstance(primitive, dict)
        primitive["verdict"] = "failed"
        object_at(receipt, "assurance_receipt")["primitive_receipt_sha256"] = hashlib.sha256(
            json.dumps(primitive, separators=(",", ":"), ensure_ascii=True).encode("ascii")
        ).hexdigest()
        receipt["cleanup_status"] = "scope-retained"
        receipt["retained_evidence"] = ["native-scope:scope_identity_sha256=" + "2" * 64]
        receipt["unresolved_evidence"] = ["destroy-empty-failed"]
        receipt["failure"] = {"code": "destroy-empty-failed", "stage": "scope-released"}
        errors = validate_receipt(receipt, "linux", "amd64", expected_source())
        self.assertIn("receipt failure details are incomplete or unexpected", errors)


if __name__ == "__main__":
    unittest.main()
