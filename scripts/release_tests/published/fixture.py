"""Local published-consumer fixtures with controlled network and installation ports."""

import base64
import contextlib
import hashlib
import io
import json
import os
from argparse import Namespace
from pathlib import Path
import tarfile
import unittest
from unittest.mock import patch

from scripts.release_verification import contract as archive_contract
from scripts.release_verification import host
from scripts.release_verification import installation
from scripts.release_verification.archive import gate
from scripts.release_tests.release_fixture import FixtureTree
from scripts.acceptance.evidence import source as commands
from scripts.release_verification.published import consumer as published
from scripts.release_verification.published import contract as rules
from scripts.acceptance.evidence.source import command
from scripts.release_verification.ports import ConsumerPorts
from scripts.release_tests.fault import ChildFault


TAG = "v1.2.3"


REVISION = "a" * 40


RELEASE_COMMIT = "c" * 40


SECRET = "published-test-secret-must-not-be-forwarded"


REPO = "owner/repository"


SKILL_SOURCE = {
    "SKILL.md": b"# skill\n",
    "references/a.md": b"reference a\n",
    "scripts/run.sh": b"#!/bin/sh\nexit 0\n",
}


def git_blob(data):
    return hashlib.sha1(b"blob %d\0" % len(data) + data).hexdigest()


def integrity(data):
    return "sha512-" + base64.b64encode(hashlib.sha512(data).digest()).decode()


def package_tarball(skill, *, version="1.2.3",
                    before: tuple[tuple[str, bytes], ...] = (),
                    after: tuple[tuple[str, bytes], ...] = ()):
    buffer = io.BytesIO()
    members = {"package/package.json": json.dumps({"name": "delegation-layer", "version": version}).encode()}
    members.update({f"package/skills/agent-integration/{path}": data for path, data in skill.items()})
    members["package/install.sh"] = b"#!/bin/sh\n"
    with tarfile.open(fileobj=buffer, mode="w:gz") as bundle:
        for name, data in (*before, *sorted(members.items()), *after):
            info = tarfile.TarInfo(name)
            info.size = len(data)
            bundle.addfile(info, io.BytesIO(data))
    return buffer.getvalue()


class FakeWorld:
    """Registry, GitHub and installer behind the injected run port."""

    def __init__(self, extract, skill=None):
        self.extract = extract
        self.calls = []
        self.skill = dict(SKILL_SOURCE if skill is None else skill)
        self.package_skill = dict(self.skill)
        self.tarball = package_tarball(self.package_skill)
        self.npm_latest = "1.2.3"
        self.github_latest = TAG
        self.binary_override = {}
        self.installed_skill = None
        self.stray = False
        self.raise_on = {}
        self.view_overrides = {}
        self.tree_lines = None
        self.blob_override = {}

    def which(self, name):
        return {"npm": "/fake/bin/npm", "node": "/fake/bin/node"}.get(name)

    def ports(self, tree, inherited=None):
        """The simulated run port; ``tree`` observes each original failure before the verifier converts it."""
        def run(*args, **options):
            return tree.observe_operation(lambda: self.run(*args, **options))

        return ConsumerPorts(run=run, which=self.which, inherited=inherited or {})

    def view_document(self):
        document = {
            "name": "delegation-layer", "version": "1.2.3",
            "dist.integrity": integrity(self.tarball),
            "dist.shasum": hashlib.sha1(self.tarball).hexdigest(),
            "dist.tarball": "https://registry.npmjs.org/delegation-layer/-/delegation-layer-1.2.3.tgz",
        }
        document.update(self.view_overrides)
        return document

    def tree_listing(self):
        if self.tree_lines is not None:
            return self.tree_lines
        rows = ["truncated\tfalse", "skills/agent-integration/references\ttree\t040000\t" + "d" * 40 + "\t0"]
        for path, data in sorted(self.skill.items()):
            rows.append(f"skills/agent-integration/{path}\tblob\t100644\t{git_blob(data)}\t{len(data)}")
        return ("\n".join(rows) + "\n").encode()

    def run(self, receipt, name, argv, env, *, capture=False, capture_stderr=False, timeout=30, cwd=None):
        configs = [env.get("npm_config_userconfig"), env.get("npm_config_globalconfig")]
        self.calls.append({"name": name, "argv": list(argv), "env": dict(env), "cwd": cwd,
                           "npmrc_sizes": [os.stat(item).st_size for item in configs if item]})
        if not (argv[0] == "gh" or argv[0].endswith(("/npm", "/brew"))):
            return command(receipt, name, argv, env, capture=capture, capture_stderr=capture_stderr,
                           timeout=timeout, cwd=cwd)
        receipt["commands"].append({"name": name, "argv": list(argv), "exit_code": 0})
        if name in self.raise_on:
            raise self.raise_on[name]
        if argv[0] == "gh":
            return self.github(argv)
        return self.npm(argv) if argv[0].endswith("/npm") else self.brew(argv)

    def brew(self, argv):
        raise AssertionError("unexpected brew call " + " ".join(argv))

    def github(self, argv):
        joined = " ".join(argv)
        if "git/trees/" in joined:
            return self.tree_listing()
        if "releases/latest" in joined:
            return self.github_latest.encode() + b"\n"
        sha = argv[-1].rsplit("/", 1)[-1]
        for path, data in self.skill.items():
            if git_blob(data) == sha:
                return self.blob_override.get(path, data)
        raise AssertionError("unexpected gh call " + joined)

    def npm(self, argv):
        verb = argv[1]
        if verb == "view" and "dist-tags.latest" in argv:
            return json.dumps([self.npm_latest]).encode()
        if verb == "view":
            return json.dumps([self.view_document()]).encode()
        if verb == "pack":
            destination = Path(argv[argv.index("--pack-destination") + 1])
            (destination / "delegation-layer-1.2.3.tgz").write_bytes(self.tarball)
            return json.dumps({"delegation-layer": {
                "name": "delegation-layer", "version": "1.2.3",
                "filename": "delegation-layer-1.2.3.tgz",
                "integrity": self.view_document()["dist.integrity"],
                "shasum": self.view_document()["dist.shasum"],
            }}).encode()
        assert verb == "exec", argv
        tail = argv[argv.index("--") + 2:]
        if tail[0] == "install-cli":
            self.install_binaries(Path(tail[tail.index("--install-dir") + 1]))
        else:
            self.install_skill(Path(tail[tail.index("--target") + 1]))
        return b""

    def binary_source(self, name):
        """Model channel installation from the distribution archive, never installed executable copies."""
        if name in self.binary_override:
            return self.binary_override[name]
        archive = self.extract.parent / archive_contract.expected_archive(host.platform_identity(), TAG)
        with tarfile.open(archive, "r:gz") as bundle:
            source = bundle.extractfile(name)
            if source is None:
                raise AssertionError("fixture archive is missing " + name)
            with source:
                return source.read()

    def install_binaries(self, directory):
        directory.mkdir(parents=True)
        for name in installation.BINARIES:
            data = self.binary_source(name)
            (directory / name).write_bytes(data)
            (directory / name).chmod(0o755)
        if self.stray:
            (directory / "stray").write_bytes(b"x")

    def install_skill(self, directory):
        files = self.skill if self.installed_skill is None else self.installed_skill
        for path, data in files.items():
            (directory / path).parent.mkdir(parents=True, exist_ok=True)
            (directory / path).write_bytes(data)


def binary_script(name):
    if name == "delegate":
        return """#!/bin/sh
case "$1" in
  version) printf 'delegate 1.2.3\\n' ;;
  providers) printf '{"providers":[]}\\n' ;;
  capabilities) printf '{}\\n' ;;
  supervisor) printf '{"command":"supervisor","supervisor_control":{"state":"not_initialized"}}\\n' ;;
  *) exit 8 ;;
esac
"""
    if name in {"pueue", "pueued"}:
        return f"#!/bin/sh\nprintf '{name} 4.0.4\\n'\n"
    return "#!/bin/sh\nexit 0\n"


class PublishedBase(unittest.TestCase):
    channel = "npm"

    def setUp(self):
        self.open_fixture()
        self.prepare_archive()
        self.assertEqual(self.verify_archive(), 0)
        self.world = FakeWorld(self.extract)

    def open_fixture(self):
        """Open the one test-owned tree, then route every real fixture child through it."""
        self.tree = FixtureTree.open(prefix="published-test", label="published consumer test tree")
        self.addCleanup(self.tree.dispose)
        self.root = self.tree.root
        # Each real child is counted and reports its original failure to the tree before ``command``
        # converts it; a case replaces the counter to inject one fault that launches nothing.
        self.children = ChildFault(lambda argv: False)
        runner = patch.object(commands, "run_bounded_command", self.run_child)
        runner.start()
        self.addCleanup(runner.stop)
        self.runner_temp = self.root / "runner"
        self.assets = self.runner_temp / "delegation-layer-release"
        self.extract = self.assets / "extracted"
        self.assets.mkdir(parents=True)
        self.fake_bin = self.root / "bin"
        self.fake_bin.mkdir()
        self.install_fake_gh()
        self.env_patcher = patch.dict(os.environ, {
            "PATH": f"{self.fake_bin}{os.pathsep}{os.environ.get('PATH', os.defpath)}",
            "GH_TOKEN": SECRET, "HOME": str(self.root), "RUNNER_TEMP": str(self.runner_temp),
        })
        self.env_patcher.start()
        self.addCleanup(self.env_patcher.stop)
        self.archive_receipt = self.root / "archive-receipt.json"
        self.receipt_path = self.root / "published-receipt.json"

    def run_child(self, argv, environment, **options):
        return self.tree.observe_operation(lambda: self.children(argv, environment, **options))

    def reset(self):
        """Close this case's tree and restore every patch, then open a fresh fixture."""
        self.doCleanups()
        self.setUp()

    def settle_port_fault(self, injected):
        """A simulated port fault launched nothing; remove the retained tree once every real child closed."""
        self.assertIs(self.tree.unresolved, injected)
        with contextlib.redirect_stderr(io.StringIO()):
            self.doCleanups()
        self.assertTrue(self.tree.root.is_dir())
        self.assertEqual((self.children.faulted, self.children.unclosed), ([], 0))
        self.tree.remove_retained()
        self.assertFalse(self.tree.root.exists())

    def install_fake_gh(self):
        gh = self.fake_bin / "gh"
        gh.write_text(
            "#!/bin/sh\ncase \"$*\" in\n"
            f"  *'git/ref/tags/{TAG}'*) printf 'refs/tags/{TAG}\\tcommit\\t{RELEASE_COMMIT}\\n' ;;\n"
            f"  *'git/tags/'*) printf 'commit\\t{RELEASE_COMMIT}\\n' ;;\nesac\nexit 0\n",
            encoding="utf-8")
        gh.chmod(0o755)

    def prepare_archive(self):
        info = host.platform_identity()
        archive = self.assets / archive_contract.expected_archive(info, TAG)
        with tarfile.open(archive, "w:gz") as bundle:
            for name in installation.BINARIES:
                data = binary_script(name).encode()
                member = tarfile.TarInfo(name)
                member.size, member.mode = len(data), 0o755
                bundle.addfile(member, io.BytesIO(data))
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (self.assets / "checksums.txt").write_text(f"{digest}  {archive.name}\n", encoding="ascii")

    def verify_archive(self):
        """Drive the real native-acceptance verifier; a passing run retains the archive receipt."""
        args = Namespace(
            receipt=str(self.archive_receipt), assets_dir=str(self.assets),
            extract_dir=str(self.extract), mode="native-acceptance", tag=TAG,
            repo=REPO, source_revision=REVISION)
        stub = {"sha256": "0" * 64, "files": []}
        with patch("scripts.release_verification.archive.gate.source_fingerprint",
                   return_value=stub):
            return gate.verify(args)

    def request(self, **changes):
        values = {
            "channel": self.channel, "tag": TAG, "repo": REPO, "source_revision": REVISION,
            "archive_receipt": self.archive_receipt, "extract_dir": self.extract,
            "receipt": self.receipt_path, "github_auth": "environment",
        }
        values.update(changes)
        return rules.PublishedRequest(**values)

    def publish(self, **changes):
        return published.verify_published(self.request(**changes), ports=self.world.ports(self.tree))

    def receipt(self):
        return json.loads(self.receipt_path.read_text(encoding="utf-8"))

    def workspaces(self):
        return sorted(self.runner_temp.glob("delegation-layer-published-*"))

    def assertFailed(self, code):
        self.assertEqual(self.publish(), 1)
        receipt = self.receipt()
        self.assertEqual(receipt["failure"]["code"], code)
        self.assertEqual(receipt["verdict"], "fail")
        self.assertEqual(receipt["published"]["status"], "partial")
        self.assertEqual(receipt["cleanup"]["status"], "retained-for-investigation")
        self.assertEqual(len(self.workspaces()), 1)
        return receipt
