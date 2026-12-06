# Gateway and guarded local connectors

Use the [Gateway connection guide](https://github.com/hishamkaram/delegation-layer/blob/main/docs/gateway-connect.md)
for browser/headless connection and access policy. Preserve saved root
and profile choices under the main skill's [root selection rule](../SKILL.md#3-prepare-separate-paths-and-a-finite-brief).
Ordinary local, SSH, Teams and scheduler commands remain in the
[command reference](command-reference.md).

## Guarded local connectors

Operator-managed connectors use the public guarded context, resolve, result,
filesystem, models and origin contracts described in the
[connector contract](https://github.com/hishamkaram/delegation-layer/blob/main/docs/connector-contract.md).
Native alone validates provider/model/effort/permission/budget choices. Connection
and workspace approval save routing, not policy seeds or execution ceilings.
New preparation requires an explicit positive budget duration or `unlimited`.
Unlimited requires Native capability `execution-budget-v1`. Other omissions
retain Native defaults. The paired native-parity candidate uses Native options
version 2 with `default_policy: "gateway-v2"`: Native resolves omitted execution
permission to `unrestricted`, while local CLI defaults remain read-only. Explicit
per-task permission is exact. Unsupported unrestricted execution refuses before
launch; never substitute a provider or narrower mode. Legacy version-1 requests
retain their original meaning. Model catalogs and capability options are advisory.

## Device access and Native reads

New SDK profile schema 4 defaults filesystem/cwd access to `unrestricted`.
Workspace restriction is explicit. Reconnect preserves mode, and ordinary legacy
migration preserves `workspaces` even with no approvals. Inspect/change access
through the profile owner, never private JSON:

```sh
delegate gateway access show --json
delegate gateway access set unrestricted --json
delegate gateway access set workspaces --json
delegate gateway access migrate --adopt-unrestricted --json
```

Historical saved execution-policy removal needs its existing acceptance flag.
Installation upgrade does not adopt broader access. Access mode, provider
permission and explicit budget are separate choices. No existing task is rewritten.

Use the returned current revision with version-2 device selection:
`scope_id: "device-filesystem"`, `absolute_path` XOR canonical
`absolute_path_base64`, and `access_revision`. Native retains normal account OS
semantics, including absolute symlinks and byte names. Never synthesize a `/`
workspace approval, strip unsupported flags or guess a root token. Existing root
device-path use requires supported explicit offline cutover; compiled support
alone does not establish root readiness.

`task-read` and `native-read` are typed root-guarded passive APIs. Cloud tools
expose local/attributed task history, request/effective configuration, status,
events/log/result ranges and the closed Native metadata catalog. A local task
reference grants no mutation authority; attributed tasks retain their original
operation checks. Reply/steer retain stable message IDs and full immutable guards.
No read may adopt a task, launch, repair or publish evidence. Follow the
[current observation and completeness rules](result-handling.md#current-native-reads).

For historical task controls, `--expected-project-sha256` compares SHA256 of the
exact saved token bytes instead of requiring the vanished project's raw token.
It is not a fresh project selection and cannot authorize fresh dispatch or
scoped model discovery. Preserve the original root, origin and spec guards.

Guarded Native continuation accepts a distinct stable successor ID and fresh
successor origin:

```sh
delegate continue --root ABS --task PREDECESSOR --budget 10m --id SUCCESSOR --brief /absolute/brief.txt --expected-root ROOT_TOKEN --expected-project-sha256 PROJECT_TOKEN_SHA --expected-origin /absolute/private/predecessor-origin.json --expected-spec-sha256 PREDECESSOR_SPEC_SHA --origin /absolute/private/successor-origin.json --json
```

Keep successor ID and both immutable origins across uncertainty. Native inherits
the frozen project/workspace constraint. Gateway implements `prepare_continuation`;
source support alone does not establish installed-provider or cloud-client
acceptance. Attribute live evidence to the observed client application separately
from the provider event format; a Codex log does not identify which application
read it. Do not substitute another dispatch or infer full-provider, native macOS,
new-origin/recovery or cloud acceptance from one tested case. Ordinary task creation, continuation
and recovery rules in the [command reference](command-reference.md) remain unchanged.

## Gateway capacity failures

Before choosing a remedy for a Gateway control failure, preserve its inner
`component`, `stage`, `reason_code`, `retryable` and `next_action`, retained IDs
and dated `last_observation`. Follow the supplied owner action. Known reasons
distinguish routing/transport/connector occupancy, fixed size bounds and
temporary-storage failure; no failure proves Native task closure.

The paired Gateway uses `capacity_unattributed` when the source did not report
the precise capacity. Older Gateways can retain `capacity_unavailable`; older
peers may omit the component. Preserve valid future reason fields without
inventing a pool, OS pressure or retry delay. A later successful read or closing
applications does not identify the earlier cause. An outer client error label
is not a Native or Gateway failure-stage observation.

Do not treat permanent size failure as a timed occupancy retry. Keep the same
request/operation identity, and preserve stale observation age independently of
the current control failure. These rules add no task send, retry, repair or
configuration authority and do not replace Native's resource-admission rules.
See the [Gateway error contract](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/contracts.md#limits-and-errors).

## Scoped model discovery

An already selected restricted Gateway connector uses Native's saved path approval. It
keeps the root/project tokens local and supplies the exact workspace token bytes
through a private regular file (not JSON, no added newline):

```sh
delegate models --root ABS --provider PROVIDER_ID --cwd CANONICAL_PROJECT --expected-root ROOT_TOKEN --expected-workspace-file /absolute/private/workspace-token --relative-project team/service --json
```

The three guards are required together; the file is bounded to 1 MiB. Native
derives the path binding. A supplied cwd must match it; omitting cwd derives
it. Do not decode/regenerate a token or replace this with a historical project
SHA. Physical approvals are not accepted by this new route. Each native command
starts through the existing project-aware lifetime; custody/finish errors cannot
become model facts. Setup and work share the saved absolute inspection deadline.
Ordinary `models`, task budgets and local/SSH/Scheduler/TUI defaults are unchanged.

For unrestricted device cwd, the connector uses the typed device-path contract
and current access revision instead of fabricating a workspace token. Native
alone resolves/validates cwd and retains inspection process custody.

## Filesystem observations

Use the typed device selector in unrestricted mode, or the connector's returned
scope ID and relative selector in workspace-restricted mode. No manual alias
or permanent project pin is needed. Approve an ancestor once; new child projects
need no new approval. Whole `/tmp` is automatic on Linux. macOS resolves user
temp through trusted `getconf DARWIN_USER_TEMP_DIR` and includes shared
`/tmp`/`/private/tmp`, with canonical deduplication. A lookup failure stays an
explicit discovery error.

The public local CLI accepts a strict JSON regular file or stdin:

```sh
printf '%s\n' '{}' | delegate filesystem scopes --request - --json
delegate filesystem list --root ABS --request /absolute/private/list.json --json
delegate filesystem read --root ABS --request /absolute/private/read.json --json
delegate filesystem inspect --root ABS --request /absolute/private/inspect.json --json
delegate filesystem git --root ABS --request /absolute/private/git.json --json
```

Requests are at most 1 MiB; `--control-timeout` defaults to `30s` and cannot
exceed `30s`. Pure scopes `{}` needs no root. Other operations retain the root
guard. Lists have at most 100 entries; reads return at most 65536 requested
regular-file bytes. Round-trip opaque cursors/versions and base64 names exactly.
Hidden files, hard links, non-UTF-8 names and binary requested content are not
filtered or secret-scanned. Special entries can be listed/inspected, but not
read as content. Restricted-scope symlinks stay within that scope; device scope
uses normal account OS resolution. Git inspection
reports structural `candidate`/`partial` evidence, never definitive validation.
See [observation results](result-handling.md#filesystem-and-model-observations)
and the [local request contract](https://github.com/hishamkaram/delegation-layer/blob/main/docs/connector-contract.md#read-only-filesystem-observations).

## Connector profile upgrade

For an existing connector profile, review the preview before an authorized
migration:

```sh
delegate gateway upgrade --preview --json
delegate gateway upgrade --accept-execution-policy-removal --json
```

The acceptance flag authorizes removing obsolete saved execution policy. The
command uses existing Native and
OS service owners, compares the saved source before replacement, and preserves
registration, credentials, original root, disabled approvals/revisions, pins and
history. Follow blockers; do not replace state, copy an executable or repeat
login as a shortcut. See the [upgrade guide](https://github.com/hishamkaram/delegation-layer/blob/main/docs/gateway-connect.md#native-root-and-profile).

On macOS, accepted maintenance automatically runs in the same user's existing
GUI domain, including calls from SSH. It preserves the validated service PATH,
or a pending invocation's saved PATH after uninstall. It copies no other SSH
environment or credentials. Preview remains passive. Pending reconciliation
retains the exact Native operation; uncertain invocation/cleanup does not
authorize another launch. A clean `gateway_upgrade_not_started` permits only a
later explicit same-profile invocation after exact-job cleanup; preserve the
saved operation and PATH. `gateway_upgrade_review_required` preserves Native's
`stop_and_report`, never retry guidance. Follow the reported next action for
the same profile; see the [upgrade recovery guide](https://github.com/hishamkaram/delegation-layer/blob/main/docs/troubleshooting.md#gateway-upgrade-and-scope-errors).
Same-path replacement still uses Native's installation upgrade procedure.

For `gateway_source_conflict`, preserve any top-level `source_conflict.stage`
and `source_conflict.cause`, then inspect the same root/profile with
`delegate gateway upgrade --preview --observe-invocation --json` when installed
help supports it. The dated `upgrade.invocation_observation` distinguishes
observed/absent/not_applicable/unobserved and returns retained target plus
scope/source/target equalities only after a validated read. It does not read
child progress or authorize an accepted retry, binary switch or record reset.
Use the [observation contract](https://github.com/hishamkaram/delegation-layer/blob/main/docs/gateway-connect.md#native-root-and-profile)
before a dependent original-intent decision. The existing owner still enforces
all current constraints. Keep returned installation paths out of logs/errors;
retain whole faults when a sole-comparison detail is unavailable.

For `gateway_upgrade_uncertain` with `inspect_same_profile`, stop that attempt.
When installed help supports it, use the separate passive
`delegate gateway upgrade --preview --observe-progress --json` with the same
root/profile. It adds validated recorded result/proof/marker facts; the immutable
mode stays unchanged. Read `has_upgrade_progress` before interpreting old phase
or verification flags; unsupported phases are omitted with `phase_supported:
false`. Preserve parsed Native operation references and recorded constraints.
No result, elapsed deadline or marker proves job absence, closure or eligibility.
The read does no launchd/alive probe, cleanup or Native/service work. Do not retry,
retarget, guess a latest operation or reconcile history from another completed
Native operation. Follow the [progress contract](https://github.com/hishamkaram/delegation-layer/blob/main/docs/gateway-connect.md#native-root-and-profile)
before a dependent recovery decision; retain faults when progress is unreadable.

Before an authorized retained-current recovery, read the
[constrained recovery contract](https://github.com/hishamkaram/delegation-layer/blob/main/docs/gateway-connect.md#constrained-retained-current-recovery)
and preserve the passive progress response. Where installed help supports it,
`gateway upgrade --accept-execution-policy-removal --resume-retained-current`
lets the owner select the original retained target/PATH under the profile lock.
This recovery is macOS-only. Initial entry requires the exact failed supervisor-transition class; already
no-new constrained requests use existing reconciliation without relaxing that
constraint. Keep the same root/profile. The mode skips Ensure, including
ReadyCurrent, and requires fresh passive readiness before SDK CAS/service start;
it does not prove that earlier maintenance had no effects or identify its OP.
Preserve `gateway_upgrade_resume_absent`, `gateway_upgrade_resume_incomplete` or
`gateway_upgrade_resume_not_eligible` with `inspect_same_profile`; a refusal ends
the attempt. Do not auto-retry, reset,
retarget or infer provider/Cloud readiness. The owner retires the prior seed
only through normal replacement publication, so retain its progress first.

`gateway_upgrade_resume_unsupported` means the host feature is unsupported, not
an ineligible observed record. `gateway_upgrade_target_unavailable` means target
lookup/validation failed; `gateway_upgrade_target_changed` means canonical path
resolution changed. Preserve `inspect_same_profile`, the original selection and
whole faults. Do not treat either target error as corrupt metadata or select a
fallback to make it pass.

For local status/doctor, `identity_in_use=true` with unknown credential state is
a successful unobserved-credentials response. ID/generation may be omitted and
zero expiry is unset, not an observed expiry. Preserve the withheld facts; do not
backfill them, name the lease holder, infer online/authentication, or repeat an
accepted upgrade to satisfy an identity assertion. Root checks and owner-client
connectivity observations remain separate.

For `gateway_native_readiness_required`, preserve `inspect_same_profile`: Native
observed a pending transition or handoff that the no-new restriction cannot
perform. Do not bypass it with Ensure. Older retained children may keep the
legacy `gateway_source_conflict` without a detail; preserve the actual code and
never reconstruct an erased reason or operation from that shape.

## Gateway root context repair

```text
delegate gateway repair-context [--profile ABS] [--json]
delegate gateway repair-context [--profile ABS] --confirm CHALLENGE --offline-cutover-confirmed [--json]
```

Prepare is passive; confirmation explicitly accepts a same-path/same-inode
device-number change for the original root. Follow the
[repair procedure and response decisions](delegate-upgrade.md#explicit-gateway-root-context-repair)
for exact root/profile selection, human attestation, compatibility and failure
handling. Never auto-confirm or retry uncertain work.
