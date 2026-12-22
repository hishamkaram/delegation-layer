"""Release-shaped archives and the exact files from the source checkout."""

from __future__ import annotations

from pathlib import Path
import hashlib
import io
import json
import tarfile

from scripts.release_verification.host import platform_identity


REPO_ROOT = Path(__file__).resolve().parents[3]


SKILL_ROOT = REPO_ROOT / "skills" / "agent-integration"


def package_version() -> str:
    return json.loads((REPO_ROOT / "package.json").read_text(encoding="utf-8"))["version"]


def fake_binary(name: str, version: str) -> bytes:
    """Shell stand-ins for the activation boundary and pure default-path commands."""
    if name == "delegate":
        return f"""#!/bin/sh
case "$1" in
  upgrade)
    set -eu
    [ "$#" = 9 ] && [ "$2" = --archive ] && [ "$4" = --archive-sha256 ] &&
      [ "$6" = --install-dir ] && [ "$8" = --channel ] && [ "$9" = shell ] || exit 8
    [ "${{#5}}" = 64 ] && [ "$7" = "$DELEGATION_LAYER_INSTALL_DIR" ] || exit 8
    selected="$HOME/.local/share/delegation-layer/installations/shell/releases"
    mkdir -p "$7" "$selected"
    target=$(mktemp -d "$selected/{version}-XXXXXXXX")
    tar -xzf "$3" -C "$target" delegate delegate-run pueue pueued
    ln -s "$target" "$7/.delegate-current"
    for role in pueue pueued delegate-run delegate; do
      ln -s "$7/.delegate-current/$role" "$7/$role"
    done
    ;;
  version) printf 'delegate {version}\\n' ;;
  providers) printf '{{"providers":[]}}\\n' ;;
  capabilities) printf '{{}}\\n' ;;
  supervisor) printf '{{"command":"supervisor","supervisor_control":{{"state":"not_initialized"}}}}\\n' ;;
  *) exit 8 ;;
esac
""".encode()
    if name in {"pueue", "pueued"}:
        return f"#!/bin/sh\nprintf '{name} 4.0.4\\n'\n".encode()
    return b"#!/bin/sh\nexit 0\n"


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def checkout_skill_digests() -> dict[str, str]:
    """Independent oracle: digest the skill files of this checkout, which the package ships."""
    return {
        str(path.relative_to(SKILL_ROOT)): sha256(path.read_bytes())
        for path in sorted(SKILL_ROOT.rglob("*")) if path.is_file()
    }


def write_archive(directory: Path, tag: str, binaries: dict[str, bytes], *, checksum: str | None = None) -> tuple[Path, Path]:
    """Release-shaped archive plus checksums.txt; checksum overrides the recorded digest."""
    name = f"delegation-layer_{tag[1:]}_{platform_identity()['os']}_{platform_identity()['arch']}.tar.gz"
    archive = directory / name
    with tarfile.open(archive, "w:gz") as bundle:
        for member_name, data in binaries.items():
            member = tarfile.TarInfo(member_name)
            member.size, member.mode = len(data), 0o755
            bundle.addfile(member, io.BytesIO(data))
    checksums = directory / "checksums.txt"
    digest = checksum or sha256(archive.read_bytes())
    checksums.write_text(f"{digest}  {name}\n", encoding="ascii")
    return archive, checksums
