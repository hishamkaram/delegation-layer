"""An installed predecessor with real executable paths and identity records."""

from pathlib import Path
import tempfile
import unittest
from scripts.acceptance.evidence.files import write_json


class InstalledCase(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="delegate-upgrade-records-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.state = self.root / "state"
        self.supervisor = self.state / ".supervisor"
        self.libexec = self.root / "libexec"
        self.supervisor.mkdir(parents=True)
        self.libexec.mkdir()
        self.binding = {"executable_identity": "installed-path-v1", "observed_version": "4.0.4", "config_path": "/fixture/old-config.yml",
                        "config_digest": "a" * 64, "resolved_config_sha256": "d" * 64,
                        "endpoint": "unix:/fixture/a.sock"}
        for name, field in (("pueue", "client"), ("pueued", "daemon")):
            executable = self.libexec / name
            executable.write_text("original fixture program source\n")
            executable.chmod(0o700)
            self.binding[field + "_executable"] = str(executable)
        write_json(self.supervisor / "supervisor.identity.json", {"schema_version": 1, "binding": self.binding})
        write_json(self.supervisor / "daemon.identity.json", {
            "executable_identity": "installed-path-v1", "executable": str(self.libexec / "pueued")})
        for name in ("transition.lock", "bootstrap.lock"):
            (self.supervisor / name).touch()
