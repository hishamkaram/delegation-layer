"""Require the full chain for every unrecognized change."""

import unittest

from scripts.change_scope.changes import Change
from scripts.change_scope.selection import content_path, requires_full


class ContentPolicyTests(unittest.TestCase):
    def test_only_known_content_families_are_light(self):
        light = (
            "README.md", "CONTRIBUTING.md", "AGENTS.md", "docs/installation.md",
            "agents/_data/product-boundary.md", "skills/docs-updater/SKILL.md",
            "skills/agent-integration/references/interaction.md",
            "plugins/delegation-layer/skills/agent-integration/SKILL.md",
            "plugins/delegation-layer/skills/agent-integration/references/workspaces.md",
            "diagrams/components/architecture.json", "diagrams/lead-interface/sequence.json",
            "diagrams/components/index.html", "diagrams/lead-interface/index.html",
            "diagrams/components/light.svg", "diagrams/lead-interface/light.svg",
            "diagrams/components/dark.svg", "diagrams/lead-interface/dark.svg",
            "diagrams/components/light.png", "diagrams/lead-interface/light.png",
            "diagrams/components/dark.png", "diagrams/lead-interface/dark.png",
            "diagrams/SHA256SUMS",
        )
        for path in light:
            with self.subTest(path=path):
                self.assertFalse(requires_full((Change(path, "100644", "100644", "M"),)))
        full = (
            "UNFAMILIAR.md", "internal/app/README.md", "scripts/README.md",
            "docs/assets/delegation-layer-hero.jpg", "docs/assets/notes.md",
            "docs/assets/demo/video.mp4", "docs/assets/overview/banner.png",
            "diagrams/components/sequence.json", "diagrams/lead-interface/architecture.json",
            "diagrams/components/extra.html", "diagrams/lead-interface/image.png",
            "diagrams/components/dark.svg.bak", "diagrams/lead-interface/nested/light.png",
            "diagrams/unrecognized/index.html", "diagrams/terminal-workbench/light.svg",
            "diagrams/components.architecture.json", "diagrams/lead-interface.dark.png",
            "docs/something.json", "skills/new-skill/SKILL.md",
            "skills/agent-integration/routing-rule.json", "skills/agent-integration/evals/cases.json",
            "plugins/delegation-layer/hooks/session-start.sh", "diagrams/new.html",
            "Makefile", ".github/workflows/ci.yml", "scripts/py",
            "go.mod", "package.json", "install.sh", "internal/app/app.go",
        )
        for path in full:
            with self.subTest(path=path):
                self.assertTrue(requires_full((Change(path, "100644", "100644", "M"),)))

    def test_empty_mixed_mode_and_type_changes_are_full(self):
        self.assertTrue(requires_full(()))
        ordinary = Change("README.md", "100644", "100644", "M")
        code = Change("cmd/delegate/main.go", "100644", "100644", "M")
        self.assertTrue(requires_full((ordinary, code)))
        for old, new, status in (("100644", "100755", "M"), ("100755", "100755", "M"),
                                 ("100644", "120000", "T"), ("160000", "160000", "M")):
            with self.subTest(old=old, new=new, status=status):
                self.assertTrue(requires_full((Change("docs/guide.md", old, new, status),)))
        self.assertFalse(requires_full((Change("docs/new.md", "000000", "100644", "A"),)))
        self.assertFalse(requires_full((Change("docs/old.md", "100644", "000000", "D"),)))

    def test_unsafe_paths_are_not_content_exemptions(self):
        for path in ("/README.md", "docs/../code.md", "./README.md", "docs//guide.md", ""):
            with self.subTest(path=path):
                self.assertFalse(content_path(path))
