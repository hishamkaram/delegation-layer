"""Published verification credential isolation."""

import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[3]))

from scripts.release_tests.published.fixture import SECRET, PublishedBase


class PublishedAuthTests(PublishedBase):
    def test_hosted_default_still_requires_a_token(self):
        with patch.dict(os.environ):
            os.environ.pop("GH_TOKEN")
            self.assertEqual(self.publish(), 1)
        self.assertEqual(self.receipt()["failure"]["code"], "github_auth_unavailable")

    def test_local_config_mode_forwards_no_token_to_github_commands(self):
        config = self.root / "ghconfig"
        config.mkdir()
        (config / "hosts.yml").write_text("github.com:\n  user: someone\n", encoding="utf-8")
        with patch.dict(os.environ, {"GH_CONFIG_DIR": str(config)}):
            self.assertEqual(self.publish(github_auth="local-config"), 0)
        github = [call for call in self.world.calls if call["argv"][0] == "gh"]
        self.assertTrue(github)
        for call in github:
            self.assertNotIn("GH_TOKEN", call["env"])
            self.assertNotIn(SECRET, json.dumps(call["argv"]))
        self.assertNotIn(SECRET, self.receipt_path.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
