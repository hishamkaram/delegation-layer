"""Read legacy custody pools only for registered placements below the owned roots.

These fixture checks observe a static directory tree. They do not establish
safety against concurrent replacement.
"""

import json
import os
from pathlib import Path
import stat

from scripts.acceptance.directories.policy import require
from scripts.acceptance.directories.policy import require_private_directory
from scripts.acceptance.evidence.encoding import canonical_go_json
from scripts.acceptance.evidence.validation import _hex_digest
from scripts.acceptance.lifetime.policy import validate_custody_placement
from scripts.acceptance.private_cli.noexec.registration import CUSTODY_NAMESPACE_KINDS


POOL_IDENTITY_NAME = ".identity"
POOL_VIEWS_NAME = "views"
MAX_REPORTED_PENDING_NAMESPACES = 8
POOL_IDENTITY_VERSION = 1
MAX_POOL_IDENTITY_BYTES = 256
# The only mode privatestat.Check accepts for a private regular file.
POOL_IDENTITY_MODE = 0o600


def custody_release_pending(closures, owned_roots):
    """Return the owner namespaces still holding views in each recorded fixture-owned pool.

    Pools come only from validated registrations; registrations without a
    placement keep their existing contract. A pool outside every owned root is
    refused before anything beneath it is read. A missing, replaced or aliased
    pool root or marker, a views directory or owner entry that is not a private
    directory of this user, or conflicting identities for one pool, is a
    concrete fault and raises; it never reads as released. An empty result is ready.
    """
    owned = tuple(Path(root).resolve() for root in owned_roots)
    pools = {}
    for kind in CUSTODY_NAMESPACE_KINDS:
        for identity, closure in sorted(closures.get(kind, {}).items()):
            registration = closure.get("registration")
            if registration is None or "custody_placement" not in registration:
                continue
            label = "%s %s" % (kind[:-1], identity)
            placement = validate_custody_placement(registration["custody_placement"], label + " custody placement")
            recorded = pools.setdefault(placement["pool_root"], (label, placement["pool_id"]))
            require(
                recorded[1] == placement["pool_id"],
                "%s and %s record conflicting identities for custody pool %s"
                % (recorded[0], label, placement["pool_root"]),
            )
    pending = []
    for pool_root_text, (label, pool_id) in sorted(pools.items()):
        pool_root = Path(pool_root_text)
        require(
            any(root in pool_root.parents for root in owned),
            label + " custody pool is outside the fixture-owned roots: " + pool_root_text,
        )
        (canonical,) = _resolve_existing(label, pool_root)
        require(canonical == pool_root, label + " custody pool root is not canonical")
        require(_pool_marker_id(label, pool_root) == pool_id, label + " custody pool marker does not match its registration")
        pending.extend(pool_root_text + "/" + POOL_VIEWS_NAME + "/" + name for name in _pool_view_owners(label, pool_root))
    return tuple(pending)


def describe_pending_custody(pending):
    """Bound a pending-release diagnostic to a few owner namespace paths and the total count."""
    shown = ", ".join(pending[:MAX_REPORTED_PENDING_NAMESPACES])
    hidden = len(pending) - MAX_REPORTED_PENDING_NAMESPACES
    return "%d owner namespaces: %s%s" % (len(pending), shown, " and %d more" % hidden if hidden > 0 else "")


def _pool_view_owners(label, pool_root):
    """Return the owner namespaces present in a private views directory of the pool.

    ReleasePending observes only its requested namespace; this fixture reader
    conservatively checks every entry like that requested link of Go's
    observeDirectory. An entry released after the listing is absent; any other
    entry that is not a private directory of this user is a concrete fault.
    """
    views = pool_root / POOL_VIEWS_NAME
    try:
        info = views.lstat()
    except FileNotFoundError:
        info = None
    except OSError as error:
        raise RuntimeError(label + " custody pool views are unreadable: " + str(error)) from error
    # Fixture layout assertion, not the product contract: Prepare creates views
    # before a placement is recorded, so a prepared registered pool without it
    # is not this fixture's layout. ReleasePending itself accepts a missing views.
    require(info is not None, label + " fixture layout assertion failed: registered custody pool has no views directory")
    require_private_directory(
        info, label + " custody pool views is not a private directory of this user", owner_uid=os.geteuid()
    )
    try:
        names = sorted(entry.name for entry in views.iterdir())
    except OSError as error:
        raise RuntimeError(label + " custody pool views are unreadable: " + str(error)) from error
    return [name for name in names if _view_owner_present(label, views / name)]


def _view_owner_present(label, owner):
    try:
        info = owner.lstat()
    except FileNotFoundError:
        return False
    except OSError as error:
        raise RuntimeError(label + " custody pool view owner " + owner.name + " is unreadable: " + str(error)) from error
    require_private_directory(
        info,
        label + " custody pool view owner " + owner.name + " is not a private directory of this user",
        owner_uid=os.geteuid(),
    )
    return True


def _resolve_existing(label, *paths):
    try:
        return tuple(path.resolve(strict=True) for path in paths)
    except OSError as error:
        raise RuntimeError(label + " custody pool or its comparison root is unreadable: " + str(error)) from error


def _pool_marker_id(label, pool_root):
    """Return the marker id of a private pool root; refuse a root or marker Go refuses statically.

    Mirrors proveIdentity's root check, requirePrivateInfo (a real directory
    owned by the effective user without group or world bits), then
    requireIdentityFile (a bounded regular file owned by the effective user
    with exactly mode 0600) and decodePoolIdentity (only the bytes Go's
    json.Marshal writes for a version 1 record with a 64-lowercase-hex id).
    """
    marker = pool_root / POOL_IDENTITY_NAME
    try:
        require_private_directory(
            pool_root.lstat(),
            label + " custody pool root is not a private directory of this user",
            owner_uid=os.geteuid(),
        )
        info = marker.lstat()
        require(
            stat.S_ISREG(info.st_mode) and info.st_size <= MAX_POOL_IDENTITY_BYTES,
            label + " custody pool identity marker is not a bounded regular file",
        )
        require(
            info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == POOL_IDENTITY_MODE,
            label + " custody pool identity marker has an unsafe owner or mode",
        )
        raw = marker.read_bytes()
        record = json.loads(raw)
    except OSError as error:
        raise RuntimeError(label + " custody pool identity marker is unreadable: " + str(error)) from error
    except ValueError as error:
        raise RuntimeError(label + " custody pool identity marker is not JSON") from error
    pool_id = record.get("pool_id") if isinstance(record, dict) else None
    require(
        _hex_digest(pool_id)
        and raw == canonical_go_json({"version": POOL_IDENTITY_VERSION, "pool_id": pool_id}, newline=False),
        label + " custody pool identity marker is not the canonical version 1 record",
    )
    return pool_id
