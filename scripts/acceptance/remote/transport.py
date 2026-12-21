"""Destination wrapper for deliberately withholding an admission acknowledgment."""

from __future__ import annotations


# This finite transport fixture withholds the first admission response after
# the real source-built endpoint has completed it. Exit zero models a lost
# response without an endpoint failure; exit 17 deliberately reports endpoint
# failure after acceptance. The first must reconnect automatically; the second
# must retain uncertainty until explicit reconciliation of the same request.
LOST_ACK_SOURCE = r"""#!/usr/bin/python3
import json,struct,subprocess,sys,time
from pathlib import Path
def read_frame(stream):
 header=stream.read(4)
 if len(header)!=4:raise RuntimeError("incomplete frame")
 size=struct.unpack(">I",header)[0]
 if size<1 or size>1048576:raise RuntimeError("bad frame")
 data=stream.read(size)
 if len(data)!=size:raise RuntimeError("incomplete payload")
 return header+data,data
control,body=read_frame(sys.stdin.buffer)
request=json.loads(body)
wire=bytearray(control)
remaining=request.get("intent",{}).get("brief",{}).get("length",0) if request.get("operation") in ("admit","reconcile") else 0
while remaining:
 raw,data=read_frame(sys.stdin.buffer)
 if len(data)>remaining:raise RuntimeError("excess data")
 wire.extend(raw);remaining-=len(data)
result=subprocess.run([__DELEGATE__,"remote","serve","--stdio"],input=bytes(wire),stdout=subprocess.PIPE,check=False)
if result.returncode:sys.exit(result.returncode)
response=json.loads(result.stdout[4:4+struct.unpack(">I",result.stdout[:4])[0]])
if request.get("operation")=="admit" and response.get("existing") is True:
 task=request.get("task_id")
 if not isinstance(task,str) or len(task)!=32 or any(c not in "0123456789abcdef" for c in task):raise RuntimeError("invalid fixture task")
 # Admission alone may still be stashed. Require actual provider startup before
 # either lost-response simulation, so this exercises recovery of running work.
 receipts=Path("/root/.pi/remote-fixture-invocations")/task
 deadline=time.monotonic()+10
 while time.monotonic()<deadline:
  count=len(list(receipts.glob("*.json")))
  if count==1:break
  if count>1:raise RuntimeError("duplicate fixture invocation before acknowledgment loss")
  time.sleep(0.05)
 else:raise RuntimeError("accepted fixture did not start before acknowledgment loss")
 Path("/lost-ack-"+task).write_text("started provider response intentionally withheld\n")
 sys.exit(__ACK_EXIT__)
sys.stdout.buffer.write(result.stdout);sys.stdout.buffer.flush()
"""
