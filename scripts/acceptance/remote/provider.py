"""Finite Pi protocol installation for the destination container."""

from __future__ import annotations


PROVIDER = "pi:json"
# A maintained finite native-protocol fixture, not a real provider account.
# Its generated source is installed once and executed in place through a mount.
PI_SOURCE = r"""#!/usr/bin/python3
import json,os,sys,time,uuid
from pathlib import Path
if "--version" in sys.argv:
 print("pi remote fixture 1.0.0");sys.exit(0)
if "--help" in sys.argv:
 print("--mode --tools --model --thinking --session --session-dir --no-extensions --offline --list-models");sys.exit(0)
if "--list-models" in sys.argv:
 print("provider model context max-out thinking images\nfixture bounded 128000 8192 enabled enabled");sys.exit(0)
request=json.loads(sys.stdin.read())
if os.environ.get("LANG")!=request.get("expected_lang"):
 raise RuntimeError("selected locale did not reach the finite provider")
task=request.get("task_id")
if not isinstance(task,str) or len(task)!=32 or any(c not in "0123456789abcdef" for c in task):
 raise RuntimeError("fixture task identity required")
receipts=Path("/root/.pi/remote-fixture-invocations")/task
receipts.mkdir(mode=0o700,parents=True,exist_ok=True)
with (receipts/(uuid.uuid4().hex+".json")).open("x") as receipt:
 json.dump({"task_id":task,"pid":os.getpid()},receipt)
print(json.dumps({"type":"session","id":str(uuid.uuid4())}),flush=True)
print(json.dumps({"type":"agent_start"}),flush=True)
print(json.dumps({"type":"turn_start"}),flush=True)
if request.get("gate") is True:
 deadline=time.monotonic()+25
 while not Path("/remote/snapshot-release").exists() and time.monotonic()<deadline:
  time.sleep(0.05)
 if not Path("/remote/snapshot-release").exists():raise RuntimeError("owned snapshot gate timed out")
time.sleep(min(max(float(request.get("delay",0)),0),45))
if request.get("extra_file") is True:
 Path("provider-created.txt").write_text("created by finite provider\n")
answer=str(request.get("answer","remote SSH fixture completed"))
message={"role":"assistant","content":[{"type":"text","text":answer}],"stopReason":"stop"}
for event in ({"type":"message_start","message":{"role":"assistant","content":[]}},
 {"type":"message_end","message":message},{"type":"turn_end","message":message,"toolResults":[]},
 {"type":"agent_end","messages":[message]}):
 print(json.dumps(event),flush=True)
"""
