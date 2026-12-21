"""Shared lifetime termination facts for policy and inspection fixtures."""

from datetime import datetime, timezone
import unittest

from scripts.acceptance.evidence.digests import sha
from scripts.acceptance.evidence.encoding import canonical_go_json


class TerminationFixture(unittest.TestCase):
    def setUp(self):
        self.created = (datetime(2026, 10, 16, tzinfo=timezone.utc), 0)
        self.deadline = (datetime(2026, 10, 16, 0, 1, tzinfo=timezone.utc), 0)
        self.root = "a" * 32
        self.task = "b" * 32
        self.registration = "c" * 64

    def termination(self, cause="completed"):
        return {
            "schema_version": 1, "root_id": self.root, "task_id": self.task,
            "registration_sha256": self.registration, "launch_count": 0,
            "launch_set_sha256": sha(canonical_go_json([])), "cause": cause,
            "scope_empty": True, "observed_at": "2026-10-16T00:00:30Z",
        }
