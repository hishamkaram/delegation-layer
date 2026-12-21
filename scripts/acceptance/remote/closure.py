"""In-container probes for managed task and supervisor closure."""

from __future__ import annotations


CLOSURE_CODE = r"""
import json,sys
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from scripts.acceptance.private_cli.supervisor import await_managed_lifetime_closure
closure=await_managed_lifetime_closure(Path(sys.argv[2]),tuple(sys.argv[3:]),timeout=30)
print(json.dumps({"closed":True,"tasks":sorted(closure["tasks"])}))
"""
SHUTDOWN_CODE = r"""
import json,os,secrets,sys
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from scripts.acceptance.private_cli.supervisor import shutdown_private_supervisor
from scripts.acceptance.directories.operations import DirectoryOwner
state=Path(sys.argv[2]);owner=DirectoryOwner()
capture=owner.create("remote shutdown captures",Path("/cleanup-capture-"+secrets.token_hex(8)),Path("/"))
shutdown_private_supervisor(Path(sys.argv[3]),state/".supervisor"/"pueue.yml",dict(os.environ),
 timeout=30,state=state,task_ids=tuple(sys.argv[4:]),capture_root=capture)
owner.rollback()
print(json.dumps({"supervisor_closed":True}))
"""
