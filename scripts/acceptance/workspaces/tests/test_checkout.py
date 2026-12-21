"""Workspace identity and sibling checkout separation."""

from __future__ import annotations
from pathlib import Path
import unittest
import scripts.acceptance.workspaces.scenarios.lineage as lineage
from scripts.acceptance.workspaces.tests.ancestry import BASE_OID
from scripts.acceptance.workspaces.tests.ancestry import CHILD_ID
from scripts.acceptance.workspaces.tests.ancestry import PARENT_ID
from scripts.acceptance.workspaces.tests.ancestry import ROOT_ID


class CheckoutIdentityTests(unittest.TestCase):
    def _facts(self, identifier, path, ref, base=BASE_OID):
        return lineage.CheckoutFacts(identifier, path, base, ref)

    def test_workspace_json_must_publish_path_and_owned_base_pin(self):
        workspace: dict[str, object] = {"id": PARENT_ID, "path": "/c/a/checkout", "base_oid": BASE_OID,
                     "base_ref": "refs/delegate/" + ROOT_ID + "/workspaces/" + PARENT_ID + "/base"}
        self.assertEqual(lineage.checkout_facts(workspace).base_ref, workspace["base_ref"])
        for key in ("path", "base_oid", "base_ref"):
            with self.subTest(missing=key), self.assertRaises(RuntimeError):
                lineage.checkout_facts({k: v for k, v in workspace.items() if k != key})
        with self.assertRaises(RuntimeError):
            lineage.checkout_facts({**workspace, "base_ref": "refs/heads/main"})

    def test_sibling_requires_distinct_identity_pin_and_unnested_paths(self):
        container = Path("/c")
        parent = self._facts(PARENT_ID, "/c/a/checkout", "refs/delegate/r/a/base")
        child = self._facts(CHILD_ID, "/c/b/checkout", "refs/delegate/r/b/base")
        lineage.require_sibling_checkouts(parent, child, container)
        cases = {
            "identity": self._facts(PARENT_ID, "/c/b/checkout", child.base_ref),
            "pin": self._facts(CHILD_ID, "/c/b/checkout", parent.base_ref),
            "base": self._facts(CHILD_ID, "/c/b/checkout", child.base_ref, base="9" * 40),
            "container": self._facts(CHILD_ID, "/elsewhere/checkout", child.base_ref),
            "nested": self._facts(CHILD_ID, "/c/a/checkout/inner", child.base_ref),
        }
        for name, candidate in cases.items():
            with self.subTest(name), self.assertRaises(RuntimeError):
                lineage.require_sibling_checkouts(parent, candidate, container)


if __name__ == "__main__":
    unittest.main()
