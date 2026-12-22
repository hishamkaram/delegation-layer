"""Isolated fake build tools with controlled failure modes."""

from __future__ import annotations

from pathlib import Path
import sys


FETCH_SCRIPT = """#!/usr/bin/env bash
set -euo pipefail
root="${1:-.release/pueue}"
for platform in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
    mkdir -p "${root}/${platform}"
    printf 'pueue %s\\n' "${platform}" >"${root}/${platform}/pueue"
    printf 'pueued %s\\n' "${platform}" >"${root}/${platform}/pueued"
done
"""


PREAMBLE = """#!{python}
import json, os, pathlib, subprocess, sys
ROOT = pathlib.Path(__file__).resolve().parents[{depth}]
MODE = (ROOT / "modes" / "{tool}").read_text().split() if (ROOT / "modes" / "{tool}").exists() else []
with (ROOT / "environment.log").open("a") as log:
    log.write(json.dumps(sorted(os.environ)) + "\\n")
"""


FAKE_GO = """
args = sys.argv[1:]
if args == ["version"]:
    print("go version go%s linux/amd64" % ("1.25.8" if "old" in MODE else "1.27.3"))
elif args == ["env", "GOROOT"]:
    print(ROOT / ("elsewhere" if "foreign-root" in MODE else "goroot"))
elif args[:2] == ["version", "-m"]:
    revision, modified = pathlib.Path(args[2]).read_text().split("stamp:")[1].split()[0].split(":")
    print(args[2] + ": go1.27.3\\n\\tpath\\texample.invalid/delegate\\n\\tbuild\\tvcs=git")
    print("\\tbuild\\tvcs.revision=" + revision + "\\n\\tbuild\\tvcs.modified=" + modified)
else:
    sys.exit(64)
"""


FAKE_GORELEASER = """
import gzip, hashlib, io, tarfile
args = sys.argv[1:]
if args == ["--version"]:
    print("GoReleaser banner\\nGitVersion:    2.18.1\\nGitCommit:     deadbeef")
    sys.exit(0)
if args != ["release", "--clean", "--skip=publish"] or "fail" in MODE:
    sys.exit(3)
def git(*words):
    return subprocess.run(["git", *words], capture_output=True, text=True, check=True).stdout.strip()
tag = git("describe", "--exact-match", "--tags", "--match", "v*")
if git("status", "--porcelain"):
    sys.exit(4)
head, version = git("rev-parse", "HEAD"), tag[1:]
revision = "f" * 40 if "wrong-revision" in MODE else head
stamp = "stamp:%s:%s\\n" % (revision, "true" if "modified" in MODE else "false")
dist, checksums = pathlib.Path("dist"), []
dist.mkdir()
for os_name, arch in (("darwin", "amd64"), ("darwin", "arm64"), ("linux", "amd64"), ("linux", "arm64")):
    name = "delegation-layer_%s_%s_%s.tar.gz" % (version, os_name.title(), arch)
    bundle = pathlib.Path(".release/pueue") / os_name / arch
    members = {"delegate": b"delegate " + stamp.encode(), "delegate-run": b"run " + stamp.encode(),
               "pueue": (bundle / "pueue").read_bytes(), "pueued": (bundle / "pueued").read_bytes()}
    if "missing-pueue" in MODE and (os_name, arch) == ("darwin", "arm64"):
        del members["pueued"]
    raw = io.BytesIO()
    with gzip.GzipFile(fileobj=raw, mode="wb", mtime=0) as zipped, tarfile.open(fileobj=zipped, mode="w") as tar:
        for member, data in members.items():
            info = tarfile.TarInfo(member)
            info.size, info.mode, info.mtime = len(data), 0o755, 0
            tar.addfile(info, io.BytesIO(data))
    digest = hashlib.sha256(raw.getvalue()).hexdigest()
    if "corrupt-checksum" in MODE and (os_name, arch) == ("linux", "amd64"):
        digest = "0" * 64
    if not ("drop-archive" in MODE and (os_name, arch) == ("linux", "arm64")):
        (dist / name).write_bytes(raw.getvalue())
    checksums.append("%s  %s" % (digest, name))
if "extra-checksum" in MODE:
    checksums.append("%s  other-asset.sbom" % ("e" * 64))
(dist / "checksums.txt").write_text("\\n".join(checksums) + "\\n")
"""


FAKE_NPM = """
import gzip, io, tarfile
args = sys.argv[1:]
if args[:3] != ["pack", "--ignore-scripts", "--json"] or args[3] != "--pack-destination":
    sys.exit(64)
version = json.loads(pathlib.Path("package.json").read_text())["version"]
name = "wrong.tgz" if "wrong-name" in MODE else "delegation-layer-%s.tgz" % version
manifest = {"name": "delegation-layer", "version": version,
            "bin": {"delegate": "scripts/installer/cli/launch.mjs",
                    "delegation-layer": "scripts/install-agent-integration.mjs"}}
checksums = pathlib.Path("release/checksums.txt").read_bytes()
members = {"package.json": json.dumps(manifest).encode(),
           "release/checksums.txt": b"other" if "wrong-checksums" in MODE else checksums}
for script in manifest["bin"].values():
    members[script] = b"#!/usr/bin/env node\\n"
if "missing-launcher" in MODE:
    del members["scripts/installer/cli/launch.mjs"]
raw = io.BytesIO()
with gzip.GzipFile(fileobj=raw, mode="wb", mtime=0) as zipped, tarfile.open(fileobj=zipped, mode="w") as tar:
    for member, data in members.items():
        info = tarfile.TarInfo("package/" + member)
        info.size, info.mode = len(data), 0o755 if member.endswith(".mjs") else 0o644
        tar.addfile(info, io.BytesIO(data))
pathlib.Path(args[4], name).write_bytes(raw.getvalue())
if "stray-file" in MODE:
    pathlib.Path(args[4], "stray.txt").write_text("stray")
print(json.dumps([{"filename": name}]))
"""


FAKE_NODE = """
print("v22.11.0")
"""


def _write_tool(path: Path, body: str, *, tool: str, depth: int) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(PREAMBLE.format(python=sys.executable, tool=tool, depth=depth) + body)
    path.chmod(0o755)
