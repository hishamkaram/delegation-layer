"""Allowlisted projection of canonical destination controls."""

from __future__ import annotations


# Selected canonical control records are read only inside this owned fixture.
# Only these scalar facts leave it; environments, raw output and native
# process authority never enter retained diagnostics.
CONTROL_EVIDENCE_CODE = r"""import json,os,stat,sys
from pathlib import Path
root=Path("/state/tasks")
keys=set("schema_version root_id task_id owner_kind scope_kind assurance deadline unlimited created_at started_at requested_at replied_at observed_at budget_nanos budget_unlimited diagnostic_nanos cause result exit_code absence_proof terminated acknowledged state action numeric_task_id status stage code".split())
fixed=("task.json","meta.json","submit.json","supervisor.ref.json","provider.start","provider.started.json","outcome.json","lifetime/intent.json","lifetime/registration.json","lifetime/worker.json","lifetime/worker-wait.json","lifetime/terminated.json")
result={}
for task in sys.argv[1:]:
 if len(task)!=32 or any(c not in "0123456789abcdef" for c in task):raise RuntimeError("invalid owned task")
 base=root/task
 names=list(fixed)
 for sub in ("stop","lifetime"):
  directory=base/sub
  if directory.is_dir():
   names.extend(str(p.relative_to(base)) for p in sorted(directory.glob("*.json"))[:16])
 records={}
 for name in dict.fromkeys(names):
  path=base/name
  try:
   fd=os.open(path,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
  except FileNotFoundError:
   records[name]={"present":False};continue
  try:
   info=os.fstat(fd)
   if not stat.S_ISREG(info.st_mode):raise RuntimeError("control evidence must be regular")
   with os.fdopen(fd,"rb",closefd=False) as stream:data=stream.read(65537)
   if len(data)>65536:records[name]={"present":True,"summary":"over_bound"};continue
   value=json.loads(data)
   if not isinstance(value,dict):raise RuntimeError("control evidence must be an object")
   summary={k:v for k,v in value.items() if k in keys and (v is None or isinstance(v,(str,int,bool))) and (not isinstance(v,str) or len(v)<=256)}
   records[name]={"present":True,"facts":summary}
  finally:os.close(fd)
 receipts=Path("/root/.pi/remote-fixture-invocations")/task
 result[task]={"records":records,"actual_fixture_invocations":len(list(receipts.glob("*.json")))}
print(json.dumps(result,sort_keys=True))
"""
