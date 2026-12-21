"""Release unconsumed directory tokens held by a test."""

from scripts.acceptance.directories import operations as directories_operations


def _release_live_directory_tokens(entries):
    """Release only unconsumed test authorities through the shared owner."""
    for entry in reversed(tuple(entries)):
        if not getattr(entry, "_consumed", False):
            directories_operations.release_owned_directory(entry)
