"""Controlled ZIP entries and members for loader tests."""

from scripts.release_tests.candidate.distribution import manifest_bytes, payload_files
from scripts.release_tests.candidate.container import Member, members


FORMULA = "delegation-layer.rb"


def entries_with(index_name: str, member: Member, files=None) -> tuple[list[Member], dict[str, bytes]]:
    """The valid payload with one member replaced."""
    files = payload_files() if files is None else files
    entries = members(files, manifest_bytes(files))
    return [member if entry.name == index_name else entry for entry in entries], files
