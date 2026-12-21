"""Finite generated executable pairs at the package installation seam."""

from pathlib import Path


def materialize_candidate_pair(_source_root, destination, delegate_source="#!/bin/sh\nexit 0\n"):
    """Model the build edge from original fixture source; never read an installed file."""
    for name, source in (("delegate", delegate_source), ("delegate-run", "#!/bin/sh\nexit 0\n")):
        target = destination / name
        target.write_text(source)
        target.chmod(0o700)


def materialize_supervisor_pair(destination):
    """Model extraction with original finite fixture source, without executing it."""
    for name in ("pueue", "pueued"):
        target = destination / name
        target.write_text("#!/bin/sh\nexit 0\n")
        target.chmod(0o700)


def ready_path(value: object) -> Path:
    if not isinstance(value, Path):
        raise AssertionError("the prepared fixture must have an initialized path")
    return value
