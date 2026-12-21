"""Isolated directory fixture for fault tests across the acceptance owners."""

from pathlib import Path
import tempfile
import unittest


class OwnershipFixture(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="foundation-owner-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
