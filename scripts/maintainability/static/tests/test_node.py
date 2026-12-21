"""Keep installed JavaScript dependencies reproducible and outside Go package discovery."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

from scripts.maintainability.static import node, runtime


class JavaScriptInstallationTests(unittest.TestCase):
    def test_matching_lock_and_installed_dependencies_verify(self):
        with JavaScriptInstallationFixture() as root, mock.patch.object(runtime, "ROOT", root), mock.patch.object(
                runtime, "require_banner") as banner:
            node.node_tools(install=False)
        self.assertTrue(any(call.args[1] == "v1.2.3" for call in banner.call_args_list))

    def test_stale_or_missing_lock_is_rejected_before_invoking_node(self):
        for name in ("package.json", "package-lock.json"):
            for missing in (False, True):
                with self.subTest(name=name, missing=missing), JavaScriptInstallationFixture() as root:
                    installed = root / "bin/.lint-js" / name
                    if missing:
                        installed.unlink()
                    else:
                        installed.write_text('{"stale": true}')
                    with mock.patch.object(runtime, "ROOT", root), mock.patch.object(runtime, "require_banner") as banner:
                        with self.assertRaises((OSError, ValueError)):
                            node.node_tools(install=False)
                    banner.assert_not_called()

    def test_missing_installed_dependency_is_rejected(self):
        with JavaScriptInstallationFixture() as root:
            (root / "bin/.lint-js/node_modules/globals/package.json").unlink()
            with mock.patch.object(runtime, "ROOT", root), mock.patch.object(runtime, "require_banner"):
                with self.assertRaises((OSError, ValueError)):
                    node.node_tools(install=False)

    def test_stale_installed_dependency_is_rejected(self):
        with JavaScriptInstallationFixture() as root:
            package = root / "bin/.lint-js/node_modules/@eslint/js/package.json"
            package.write_text('{"name":"@eslint/js","version":"0.0.1"}')
            with mock.patch.object(runtime, "ROOT", root), mock.patch.object(runtime, "require_banner"):
                with self.assertRaisesRegex(ValueError, "dependency"):
                    node.node_tools(install=False)

    def test_install_uses_copied_lock_without_package_scripts(self):
        with JavaScriptInstallationFixture() as root:
            source = root / "tools/lint"
            destination = root / "bin/.lint-js"
            (destination / "package-lock.json").write_text('{"stale": true}')

            def install(command):
                self.assertEqual(command[:2], ["npm", "ci"])
                self.assertIn("--ignore-scripts", command)
                self.assertEqual(Path(command[command.index("--prefix") + 1]), destination)
                for name in ("package.json", "package-lock.json"):
                    self.assertEqual((destination / name).read_bytes(), (source / name).read_bytes())

            with mock.patch.object(runtime, "ROOT", root), mock.patch.object(
                    runtime, "checked", side_effect=install) as npm, mock.patch.object(runtime, "require_banner"):
                node.node_tools(install=True)
            npm.assert_called_once()


    def test_node_install_keeps_transitive_go_source_out_of_package_inventory(self):
        with JavaScriptInstallationFixture() as root:
            module = "example.invalid/static-tools-fixture"
            (root / "go.mod").write_text(f"module {module}\n\ngo 1.27.0\n")
            (root / "fixture.go").write_text("package fixture\n")
            environment = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local",
                               GOPROXY="off", GOSUMDB="off")
            before = go_packages(root, environment)
            self.assertEqual(before, [module])

            def install(command):
                destination = Path(command[command.index("--prefix") + 1])
                manifest = json.loads((destination / "package.json").read_text())
                for name, version in manifest["dependencies"].items():
                    metadata = destination / "node_modules" / name / "package.json"
                    metadata.parent.mkdir(parents=True, exist_ok=True)
                    metadata.write_text(json.dumps({"name": name, "version": version}))
                transitive = destination / "node_modules/flatted/golang"
                transitive.mkdir(parents=True)
                (transitive / "fixture.go").write_text("package flatted\n")

            with mock.patch.object(runtime, "ROOT", root), mock.patch.object(
                    runtime, "checked", side_effect=install), mock.patch.object(runtime, "require_banner"):
                node.node_tools(install=True)
            self.assertEqual(go_packages(root, environment), before)

            # Prove this observes Go's loader rather than an empty or filtered scan.
            visible = root / "bin/visible-node-tools/node_modules/flatted/golang"
            visible.mkdir(parents=True)
            (visible / "fixture.go").write_text("package flatted\n")
            expected = sorted([module, module + "/bin/visible-node-tools/node_modules/flatted/golang"])
            self.assertEqual(go_packages(root, environment), expected)


def go_packages(root: Path, environment: dict[str, str]) -> list[str]:
    result = subprocess.run(["go", "list", "./..."], cwd=root, env=environment,
                            capture_output=True, text=True, check=True, timeout=30)
    return sorted(result.stdout.splitlines())


class JavaScriptInstallationFixture:
    def __enter__(self) -> Path:
        self.temporary = tempfile.TemporaryDirectory()
        self.root = Path(self.temporary.name)
        dependencies = {"eslint": "1.2.3", "@eslint/js": "2.3.4", "globals": "3.4.5"}
        manifest = {"private": True, "dependencies": dependencies}
        lock = {"lockfileVersion": 3, "packages": {"": {"dependencies": dependencies}}}
        for base in (self.root / "tools/lint", self.root / "bin/.lint-js"):
            base.mkdir(parents=True)
            (base / "package.json").write_text(json.dumps(manifest))
            (base / "package-lock.json").write_text(json.dumps(lock))
        for name, version in dependencies.items():
            package = self.root / "bin/.lint-js/node_modules" / name / "package.json"
            package.parent.mkdir(parents=True)
            package.write_text(json.dumps({"name": name, "version": version}))
        return self.root

    def __exit__(self, exception_type, exception, traceback):
        self.temporary.cleanup()


if __name__ == "__main__":
    unittest.main()
