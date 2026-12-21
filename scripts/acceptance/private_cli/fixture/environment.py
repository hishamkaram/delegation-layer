"""Prepare the fixture brief and deterministic provider environment."""

import os


def configure_private_environment(home, lifetime, provider_bin, temporary_root):
    brief = lifetime.base / "brief.md"
    brief.write_text("Reply with the requested acceptance sentence.\n")
    brief.chmod(0o600)
    lifetime.env.update(
        {
            "HOME": str(home),
            "PATH": str(provider_bin)
            + os.pathsep
            + str(lifetime.old_install)
            + os.pathsep
            + str(lifetime.old_libexec)
            + os.pathsep
            + "/usr/bin:/bin",
            "XDG_CONFIG_HOME": str(home / ".config"),
            "XDG_DATA_HOME": str(home / ".local" / "share"),
            "LANG": "C.UTF-8",
            "LC_ALL": "C.UTF-8",
        }
    )
    if temporary_root is not None:
        lifetime.env["TMPDIR"] = str(temporary_root)
    return brief
