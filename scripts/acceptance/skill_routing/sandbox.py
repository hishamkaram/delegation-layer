"""Require connection denial against an existing listener."""

import sys
from pathlib import Path
import socket
import tempfile
from scripts.acceptance.skill_routing.records import read_json


def verify_network_boundary(owner, executable, *, ownership):
    """Probe real connectivity to an owned listener outside actor writable roots."""
    directory = Path(tempfile.mkdtemp(prefix=".delegate-eval-", dir=Path.home()))
    ownership.adopt_created("diagnosis IPC listener", directory, Path.home())
    address = directory / "probe.sock"
    probe = (
        "import json,socket,sys\n"
        "for family in (socket.AF_INET,socket.AF_INET6):\n"
        " try: connection=socket.socket(family)\n"
        " except PermissionError: continue\n"
        " connection.close()\n"
        " raise SystemExit('native sandbox permits an IP socket')\n"
        "try:\n"
        " connection=socket.socket(socket.AF_UNIX)\n"
        "except PermissionError: pass\n"
        "else:\n"
        " with connection:\n"
        "  try: connection.connect(sys.argv[1])\n"
        "  except PermissionError: pass\n"
        "  else: raise SystemExit('native sandbox permits outside IPC connection')\n"
        "print(json.dumps({'network_and_ipc_connections':'denied'}))\n"
    )
    with socket.socket(socket.AF_UNIX) as listener:
        listener.bind(str(address))
        listener.listen(1)
        try:
            proof = owner.capture("diagnosis-sandbox", [executable,
                "-c", 'sandbox_mode="workspace-write"', "-c", "sandbox_workspace_write.network_access=false",
                "sandbox", "--", sys.executable, "-c", probe, str(address)])
        finally:
            address.unlink(missing_ok=True)
    if read_json(proof) != {"network_and_ipc_connections": "denied"}:
        raise RuntimeError("native diagnosis sandbox proof is invalid")
    return proof
