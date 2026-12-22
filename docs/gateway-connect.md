# Connect Delegate to a Gateway

Use a trusted, self-hosted [Delegation Layer Gateway](https://github.com/hishamkaram/delegation-layer-gateway)
to reach this device from an MCP client. Delegate remains the task execution,
supervision and result owner. Gateway authenticates callers and routes requests;
it does not replace Delegate's task engine.

Native 0.11.0 / Gateway 0.4.0 add unrestricted access defaults and Native read
parity. The [release assessment](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/release-assessment.md)
records validation and deployment limits; GitHub releases own publication status.
Check installed capabilities and `delegate help gateway` before using the
additive commands. Every new task still requires an explicit positive duration
or `unlimited` execution budget.

Install a compatible Delegate build on the device. The Gateway operator first
deploys HTTPS and device connectivity, configures identity and owner policy, and
enables enrollment. Follow the [Gateway deployment guide](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/deployment.md)
for those server-side steps. Examples below use an example hostname and existing
local directories; replace them with your own.

## Browser or headless login

```sh
delegate gateway connect https://gateway.example.com --name mac-home
```

Connection records identity, routing and the local filesystem/cwd access mode.
It does not select or save a provider, model, effort, execution permission or
budget. New profiles default to unrestricted account filesystem/cwd access;
`--access-mode workspaces` selects an explicit restriction. Reconnect preserves
saved policy. Adding a workspace shortcut does not change the mode.

Native owns task options and versioned defaults. New Gateway preparations select
Native's Gateway-v2 policy: omitted execution permission means `unrestricted`;
explicit narrower permission remains exact. Ordinary local CLI defaults and
saved task/continuation permissions stay unchanged. Unsupported full-access
profiles refuse explicitly without a silent fallback. The current implemented
full-access contract is Codex exec; permission bypass alone is not proof of an
unsandboxed provider. `connect` and `workspace` set no execution ceiling.
Budgets remain explicit; unlimited requires Native `execution-budget-v1`.

Use `--name mac-home` to give the device a recognizable display name. Otherwise,
the name defaults to the local hostname. The name can help an MCP client find
the device later; it is not its routing identity.

The command prints the verified login URL and a short user code, then requests
that your desktop open the URL. Finish approval in that browser. A browser
activation failure leaves the same login pending: open the printed URL yourself
and enter the printed code. The activation/chooser request has a five-second
budget. A timeout does not establish that a browser stayed closed. Missing or
unsupported desktop bus access also uses this same printed URL and code;
Delegate does not start a bus or fall back to spawning a browser process.
Approval expires; the command has a ten-minute
deadline. Opening a browser does not establish successful authentication.

On a terminal without a browser, use the same login flow explicitly:

```sh
delegate gateway connect https://gateway.example.com --headless
```

Open the printed URL on another device and enter its code. `--headless` avoids
opening a browser; a person must still approve the login. It is different from
unattended enrollment.

For unattended setup, obtain the private one-time enrollment response through
the Gateway operator's documented token workflow. Store it in an owned regular
0600 file outside the checkout, or provide the JSON through stdin:

```sh
delegate gateway connect https://gateway.example.com --token-file /absolute/private/enrollment.json

delegate gateway connect https://gateway.example.com --token-file - < /absolute/private/enrollment.json
```

Pass the file path or `-`, never the token value as an argument. Enrollment
tokens, certificates and private profiles are not suitable for chat, logs or
source control. A private server CA can be selected with `--ca ABSOLUTE_FILE`;
normal public HTTPS uses the platform trust roots. TLS verification stays on.

After enrollment, connection installs and starts a per-user connector service.
It saves the selected Gateway, installed Delegate executable and Native root
identity in the local profile. It does not approve a workspace or establish
provider authentication. Connecting an existing profile to a different Gateway
fails; use a separate explicit profile for that connection. If the service
manager is unavailable, the command reports failure and retains the completed
enrollment for an explicit retry.

To run in the current terminal instead, opt out of service installation:

```sh
delegate gateway connect https://gateway.example.com --foreground
```

Leave that process running while using the device. For a saved profile, use
`delegate gateway serve` to run the same connector without another login.

## Native root and profile

By default these commands use Delegate's normal configured root resolver. They
do not select a separate task-state directory. The default Gateway profile is
the `gateway` directory inside that resolved root. Use an absolute `--profile`
on each command to select another profile; there is no hidden current-profile
selection. Advanced installations can also select their existing root with
`--root ABSOLUTE_DIRECTORY`.

The profile records the installed executable's canonical path and the original
Native root. During a [managed installation upgrade](installation.md#updates),
Delegate checks the default profile and registered custom profiles, pauses
active connectors and restores their recorded mode. An explicit stop wins.
If you press Ctrl-C in the foreground connector while `--ask` is waiting,
during the pause or while the replacement retries a busy profile, recovery
keeps that connector stopped. Starting it again before you answer makes it
eligible for recovery again. Losing a login session can still allow recovery
of a previously active connector.
A delayed login job cannot undo your stop.
Use the MCP client's device and capability tools to verify that the same
device has reconnected. `delegate gateway doctor --json` checks only local
state. A credential check can briefly hold the identity lock. The upgrade
waits for a confirmed connector or an idle identity before deciding whether
to restart it. During recovery the connector retries a temporary lock
conflict within its startup deadline. If the owner stays unknown, check
the same profile and upgrade status. An older connector can require a manual handoff.

For an explicit profile migration, including removal of an old saved execution
policy, review the preview before authorizing the change.

```sh
delegate gateway upgrade --preview --json
delegate gateway upgrade --accept-execution-policy-removal --json
```

Preview reports profile migration counts and saved/current source selection;
it performs no service or Native command and does not prove readiness. Review
it before explicit acceptance. Preserve the same `--profile` and `--root` on
both commands when using overrides. Quiesce the scheduler and other producers
as described in [installation upgrades](cli-reference.md#installation-upgrades).

Acceptance stops and uninstalls the owned connector service, uses Native's
existing supervisor upgrade owner to complete the current inspection routing,
then verifies admission readiness, the original root and required
public contracts, removes obsolete execution-policy fields, and compares the
saved source before selecting the current installed binary. It then reinstalls
and starts the service. This explicit upgrade also authorizes completion of a
retained, prepared Native handoff using the current installed pair; preview and
status do not. Registration, credentials and their generation, original
root, approvals including disabled entries/revisions, frozen pins and task
history are preserved. No replacement root, copied executable, tmux session or
repeat login is part of this migration.

If Native's private supervisor has not been initialized, the upgrade preserves
startup on first dispatch; it does not start a daemon just to verify the
installation. Existing partial or conflicting state is reported explicitly.
Normal upgrade maintenance is internal to this command and needs no extra
registration step. The explicit recovery option below reduces maintenance
authority for a narrowly supported retained invocation.

On macOS, accepted maintenance runs automatically in the same user's existing
GUI session, including when invoked through SSH. Preview stays passive. The
fixed-purpose maintenance job is separate from the normal connector and is not
installed for login autostart. It preserves PATH from the validated
managed service definition. A retained pending invocation preserves that PATH
even after service removal; only an initial invocation without either source
uses the invoking user's PATH. No other SSH environment or credentials are
copied into the GUI session.

To inspect retained GUI installation facts without accepting an upgrade:

```sh
delegate gateway upgrade --preview --observe-invocation --json
```

Preserve the same root and profile. Ordinary preview stays unchanged. The optional
`upgrade.invocation_observation` reports a dated `observed` request, `absent`
request, `not_applicable` host, or `unobserved` read with its failure. Only an
observed request includes `retained.selected_executable`, `scope_matches`,
`saved_source_matches` and `selected_executable_matches`. These compare the
validated saved request with this caller's current selection. The retained path
is requested installation response data; do not put it in diagnostics or logs.
`observed` describes a retained request read, not a running GUI job or closure.
The command reads no child progress, starts no service or Native command, and
changes no invocation record.

These facts do not identify a historical failed branch, prove readiness or
authorize another accepted invocation. The existing upgrade owner evaluates all
current constraints on a later explicitly chosen request. Do not select another
binary or reset records merely to make a comparison pass.

An actual `gateway_source_conflict` may include top-level `source_conflict.stage`
and `source_conflict.cause`. Causes distinguish `scope_changed`,
`selected_executable_changed`, `saved_source_changed`, `acceptance_changed` and
`runtime_path_changed`; the stage identifies the comparison that refused this
request. Values such as paths, root tokens and runtime PATH remain outside that
error detail. Independent I/O, context or cleanup faults suppress a sole-comparison
detail; preserve the whole failure and next action.
Accepted GUI child results cannot contain a passive invocation observation.
Non-null observation data in that transport is rejected as
`gateway_upgrade_record_invalid` before presentation; absent/null legacy fields
remain compatible.

For `gateway_upgrade_uncertain`, inspect recorded GUI progress separately:

```sh
delegate gateway upgrade --preview --observe-progress --json
```

This mode adds `upgrade.invocation_observation.progress`. It returns the recorded
request deadline, expected Native operation and no-new-operation constraint,
validated result/proof presence, and attempted/claimed/joined/cleaned marker
presence. Optional result data includes its actual exit code, recorded operation
and pending flag, and recorded upgrade/verification facts. Native operation
references pass Native's parser before presentation. The view omits raw child
responses, failure text, tokens and environment.

Interpret result phase and verification fields only when `has_upgrade_progress`
is true. `phase_supported: false` omits an unrecognized phase value; it does not
invent a replacement. Recorded verification flags describe the old reply,
not fresh Native readiness. The facts are independently read and dated, not an
atomic child-process snapshot. Missing result, elapsed deadline or marker presence
does not prove a missing job, closure or retry eligibility. This read makes no
launchd/alive-lease probe, performs no cleanup and changes no state.
The view covers the active request's files, not unreferenced staging records.
Further owner evidence may be needed for staging or live-lease branches.

Use exactly one observation mode. `--observe-progress` and `--observe-invocation`
are mutually exclusive and require preview without acceptance or a private child
locator. The immutable mode continues to ignore mutable child progress. Corrupt,
unreadable or contradictory progress reports a fault with facts suppressed.

### Constrained retained-current recovery

After inspecting and retaining the progress response, an explicitly authorized
operator on macOS can request this narrower recovery when installed help supports it:

```sh
delegate gateway upgrade --accept-execution-policy-removal --resume-retained-current --json
```

Keep the original root and profile. The GUI record owner selects the retained
executable and PATH under the profile lock; the caller supplies neither a target
nor a Native operation. Default CLI selection stays unchanged. Initial entry
requires an unconstrained validated exit-1 `supervisor_transition` result with no
operation or pending state, empty supervisor fields, both verification flags false,
matching scope/source, and attempted/claimed/joined/cleaned evidence without a
contradictory no-start proof. Other unconstrained record classes refuse. Capture
the passive response first: normal replacement publication retires the old seed.

The new request carries `no_new_native_operation: true`. It skips Native Ensure,
including ReadyCurrent, and freshly verifies the original target's root,
contracts and current admission before SDK source CAS or service installation
and start. This is a new constrained request, not replay of the earlier Ensure
or proof that it had no effects. An independently completed Native operation
cannot supply the missing GUI operation reference.

The same explicit mode can observe or reconcile an already constrained retained
request through the existing owner rules, preserving its no-new restriction and
source guards after interruption or failure. It never grants ordinary maintenance
authority. A concrete refusal ends that attempt; inspect the same profile before
choosing another action. No automatic retry follows from this option.

| Failure | Meaning |
| --- | --- |
| `gateway_upgrade_resume_unsupported` | Retained GUI recovery is supported only on macOS; no journal was evaluated. |
| `gateway_upgrade_resume_absent` | No retained active invocation exists. |
| `gateway_upgrade_resume_incomplete` | Valid retained evidence lacks the required result or markers. |
| `gateway_upgrade_resume_not_eligible` | The valid retained state is outside the supported recovery classes. |
| `gateway_upgrade_target_unavailable` | The selected executable could not be located or validated, including absent, inaccessible or nonexecutable files. |
| `gateway_upgrade_target_changed` | The selected executable resolves to a different canonical path; no replacement is selected. |

These pre-publication refusals exit 1 with `inspect_same_profile`. Corruption,
source conflicts and independent I/O/context/cleanup faults keep their existing
errors. The option requires acceptance and excludes preview, either observation
mode and the private child locator. Service startup still does not establish
connector connectivity, provider authentication or Cloud acceptance.

Target lookup failures do not mean the private record is corrupt. Actual invalid
records keep `gateway_upgrade_record_invalid`; independent faults keep their
existing classification. Restore or inspect the original selected installation
through its supported owner, without editing the record or choosing a fallback.

Current Native reports `gateway_native_readiness_required` when a successful
inspection finds a pending transition or required handoff that the no-new
restriction cannot perform. It exits 1 with `inspect_same_profile`; inspect the
original Native state rather than bypassing that restriction. Observation faults
keep their existing classification. An older retained child can still emit the
legacy `gateway_source_conflict` without a comparison detail. A current parent
cannot reconstruct its erased reason: do not infer source drift, a pending
operation or permission to replay maintenance from that reply.

Read `upgrade.phase`, `failure`, `next_action` and the Native supervisor
observation together. Missing prerequisites and pending handoffs block progress;
service startup does not prove cloud connectivity or provider readiness. Retry
the same supported command only as its reported next action allows. Do not edit
saved source paths, credentials or journals to bypass a refusal. See
[Gateway upgrade troubleshooting](troubleshooting.md#gateway-upgrade-and-scope-errors).

Once an invocation reports a Native operation, reconciliation retains that exact
operation; it never substitutes a later one or relaunches an uncertain invocation.
A clean `gateway_upgrade_pending` with phase `supervisor_maintenance_pending`
has no attributed Native operation. After the reported blocker clears, repeat
the accepted command explicitly with the same installation, root and profile.
That new invocation can complete a compatible prepared handoff it observes;
the earlier response remains unbound. There is no automatic retry.
`gateway_upgrade_uncertain`
requires inspection of the same profile. `gateway_upgrade_not_started` means
the maintenance job exited before claiming the upgrade; after its recorded
cleanup, the reported next action permits a new invocation of the same command.
It preserves the saved source, PATH and any exact Native operation. A known
installation-verification failure before Native maintenance also permits an
explicit retry after correcting the installation. Ambiguous historical receipts
remain uncertain; they are never reclassified as proof that nothing changed.
`gateway_upgrade_review_required` preserves Native's `stop_and_report`, even
when Native returned a pending exit code. Keep the reported operation and
inspect its Native blocker; do not retry maintenance. An invalid private
maintenance record reports `gateway_upgrade_record_invalid` and
`stop_and_report`; do not delete records as repair. Same-path executable replacement still uses Native's
[installation upgrade procedure](cli-reference.md#installation-upgrades).
Gateway does not infer replacement from path equality or force a daemon reload.

A managed upgrade can verify an unchanged macOS root after reboot using
[prior evidence](connector-contract.md#macos-restart-checks). If a mismatch
remains, [check the operation status](troubleshooting.md#gateway-root-context-no-longer-matches)
before considering [explicit root context repair](cli-reference.md#root-context-repair).
That preserves the saved profile identity and task history; it does not retarget
the root or installed executable.

An absent root is initialized with the required connector features through a
create-only operation. An existing root is never silently upgraded. If connection
reports `root_cutover_required`, first stop older Delegate writers/frontends and
drain their tasks. Then explicitly enable the feature on that same selected root:

```sh
delegate context enable-connector --root /absolute/delegate/state --device-path-enabled --offline-cutover-confirmed --json
```

This is a one-way cutover: older strict Delegate versions refuse the upgraded
root. The confirmation flag records your assertion that old writers stopped; it
cannot prove their termination. Do not use this flag merely to dismiss an error.
See the [connector cutover contract](connector-contract.md#context-and-explicit-cutover).
Retry the original connection after completing the cutover.

## Choose account access or workspace restriction

Inspect or explicitly change this profile's filesystem/cwd routing:

```sh
delegate gateway access show --json
delegate gateway access set unrestricted --json
delegate gateway access set workspaces --json
```

Unrestricted permits account-readable paths and cwd selection without workspace
registration. Native applies ordinary OS symlink rules, including absolute
symlink targets, and preserves non-UTF-8 paths through byte-safe selectors.
Requested hidden/binary/sensitive files have no content exclusions. OS denials
remain explicit. This grants no rights beyond the current account and does not
change Native's independent provider execution contract.

Older profile schemas preserve their previous workspace/temp restriction,
including profiles with zero workspace approvals. Migrate without widening, or
explicitly adopt unrestricted:

```sh
delegate gateway access migrate --json
delegate gateway access migrate --adopt-unrestricted --accept-execution-policy-removal --json
```

The historical acceptance flag is needed when obsolete execution policy is being
removed. Profile migration uses the existing profile lease/durable owner and
preserves identity, credentials, approvals, pins and history. It is separate
from installation upgrade and from Native root activation. Existing roots still
need the explicit cutover above before new device-context tasks; changing access
never silently attests that old writers stopped.

A mode change is checked before fresh launch and each unreleased response page.
It cannot recall bytes already delivered. Historical tasks keep their frozen
permissions/context and remain observable, collectable and cancellable under
current task authority, even after their cwd disappears.

## Optional workspace shortcuts and restrictions

In workspace-restricted mode, approve an existing ancestor once, such as the
parent holding several projects. In unrestricted mode these approvals remain
optional shortcuts:

```sh
delegate gateway workspace allow /absolute/work
delegate gateway workspace list --json
```

Approval stores its canonical path and grants routing beneath that ancestor. It
creates no projects or repositories and saves no provider or execution policy.
New child projects need no separate approval. New cloud requests select a
returned `scope_id` and relative project path; they do not require manual aliases
or permanent project pins. `--alias` remains optional local display/legacy
selection metadata.

Native automatically discovers the whole shared `/tmp` scope on Linux. On
macOS it discovers the user's temporary directory using the fixed trusted
`getconf DARWIN_USER_TEMP_DIR` lookup, plus shared `/tmp` (normally canonical
`/private/tmp`), with canonical duplicates removed. These are whole scopes, not
only Delegate-created temporary files. A discovery failure is reported; no
arbitrary environment path is substituted and no manual temp alias is needed.

Within one selected scope, clients can list directories, read requested regular
file bytes and inspect Git structural evidence. Hidden files, hard links,
non-UTF-8 names and binary requested files are supported. No filename/content
filter or secret scanner changes the requested data. Devices, FIFOs and sockets
can be listed/inspected but are never opened as file content. Symlinks must stay
inside that same selected scope, even if another scope is also approved. Git
inspection reports candidates/partial evidence; it does not validate a repository
with Git commands or establish repository trust.

New commands reacquire the current directory at the approved canonical path;
same-path replacement or recloning is allowed. An already running command keeps
its original cwd. Missing paths, traversal and escaping symlinks refuse new
launches. Native root identity stays exact. Older physical approvals keep their
original checks; replace one explicitly once to adopt path semantics. Existing
roots require the [offline cutover](#native-root-and-profile) before path-bound
operations. Approval and provider read-only mode are not an OS sandbox.

Only display metadata can be revised; use the actual returned workspace ID and
revision, rather than assuming these example numbers:

```sh
delegate gateway workspace update WORKSPACE_ID --expected-revision 1 --alias work
delegate gateway workspace remove WORKSPACE_ID --expected-revision 2
```

Updates cannot retarget the approved directory. Removal disables fresh routing
and retains history/frozen pins for observation, retrieval and cancellation. It
does not cancel existing tasks or delete their results. Native alone validates
provider/model/effort/permission/budget choices for every task; discovery is
advisory and never vetoes an explicit model ID merely because it is unlisted.

## Observe credentials and local prerequisites

```sh
delegate gateway status --json
delegate gateway doctor --json
```

Status reports dated local credentials and whether their identity is in use. It
does not infer online connectivity or execution readiness from a certificate.
Doctor checks the saved Native root identity and required feature locally. It
does not probe a provider, repair a login, or claim provider authentication.
A successful response with `identity_in_use: true` and `credential_state:
"unknown"` deliberately withholds credential metadata. Device ID and generation
can be absent; `0001-01-01T00:00:00Z` is an unset observation, not an expired
certificate. The response does not identify the lease holder or prove connectivity.
Root checks can still succeed independently. Preserve these unobserved facts
rather than filling them from an earlier response or retrying an accepted upgrade
to obtain them.
Use the MCP client's device and capability tools to observe the actual Gateway
connection, then explicitly select the intended device and project.

Gateway commands support `--json` for a versioned response with explicit
`failure` and `next_action` on error. Exit `0` means that command succeeded,
`1` reports an operational failure, `2` reports invalid arguments, and `3`
reports a qualified busy profile, pending installation handoff or unconfirmed connector stop. Joined
storage, identity, manager or cleanup faults remain operational failures, even
when the stop also remains unconfirmed. Inspect the response;
command success alone is not a provider readiness or task closure claim.

## Select the device and provider in your cloud client

After connecting, a prompt can name the device and an absolute directory:

> On mac-home, read /absolute/work/team/service, then ask Claude to summarize it
> read-only with a 60-second budget.

The explicit read-only choice in this example overrides the new unrestricted
Gateway execution default.

The client calls `list_devices`, finds one unambiguous name and uses its returned
`device_id`. Unrestricted device selectors carry an absolute byte-safe path;
workspace/temp selectors retain scope ID plus relative path. `get_capabilities`
reports Native provider contracts and dated readiness;
explicit `list_models` pages advisory model/effort facts and may perform Native
inspection. It is not run implicitly by capability discovery. Native resolves
requested options under the saved request version; Gateway does not implement a
second permission policy. Local tasks and the closed Native read inventory are
available through separately authorized read tools. Read pages to EOF and heed
indexing/observation completeness; a first page is not the whole result.

Names are display metadata. Duplicate names or an offline device require an
explicit device choice; do not guess or switch destinations. Connection and
approval do not establish provider login or task readiness. The paired candidate
uses Gateway `prepare_continuation` followed by `dispatch_task` over Native's
[guarded continuation](connector-contract.md#guarded-native-continuation).
Retain the exact predecessor and successor identities through uncertain
delivery; do not substitute a fresh dispatch.

A cloud connection usable for at least seven days depends on the identity
provider issuing refresh grants and the actual cloud client using them. Device
certificate lifetime and WSS/socket timeouts do not extend a cloud OAuth login.
Follow the Gateway [cloud login guide](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/cloud-login.md);
no tenant changes or seven-day acceptance are implied by these instructions.

### Read control-capacity failures

With the paired Gateway candidate, preserve the complete inner error:
`component`, `stage`, `reason_code`, `retryable` and `next_action`, together with
the retained request/operation IDs. Known reasons distinguish routing, transport
and connector occupancy from a fixed response-size or temporary-storage failure.
Follow the supplied action; waiting for a slot does not repair an oversized
response. A failed status read does not fail the provider task.

`last_observation` is dated context. Its age and stale flag do not become current
facts when the read fails. The paired Gateway reports `capacity_unattributed`
when an older peer omits the precise condition; a component may be absent.
Older Gateways can retain `capacity_unavailable`. Preserve that missing
attribution. Do not infer memory pressure,
a particular pool or a retry delay from `resource_limit`, closing applications,
or a later successful read. An outer client label such as `INVALID_ARGUMENT`
does not identify the inner failure's owner.

Use the [Gateway limits and error contract](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/contracts.md#limits-and-errors)
for the reason and action meanings. Retry only the authorized same-identity
operation; never replace an uncertain dispatch with a new task.

## Per-user service and disconnect

Normal connection manages a Linux user systemd service or a macOS LaunchAgent.
It requires the selected user's available service manager. On macOS, Native
targets that same user's existing `gui/UID` domain explicitly. Service management
can run through same-user SSH; the calling shell need not be in Aqua. A missing
GUI domain fails with `gateway_gui_session_required` and
`check_user_gui_session`. Native does not create the login session, select a
background service instead, configure tmux or use sudo. Registration alone does
not prove running, authenticated or execution-ready status.
The service runs within that user manager's lifetime; this does not configure
Linux lingering, a system-wide daemon or a pre-login macOS service.

Use explicit service commands when retrying a failed installation or managing
an existing saved connection:

```sh
delegate gateway service install
delegate gateway service start
delegate gateway service status --json
delegate gateway service stop
delegate gateway service uninstall
```

Service operations use a 30-second bound. Installation is idempotent for the
same profile, source, arguments and safety settings. Source, argument,
extra-setting and unsafe-file changes are refused. A manager registration/start
observation does not prove authenticated
WSS connectivity or provider readiness. No second connector replaces an active
profile owner. Service settings retain only the installation PATH from the
environment; provider credentials remain managed by the provider and operating
system.

The owned service file is the authority for its valid PATH. A canonical PATH-only
edit is accepted; the other settings still require an exact match. A later
terminal's different
PATH does not rewrite that installation or prevent its cleanup. Service-file
publication requires the filesystem's atomic no-replace rename support; an
unsupported filesystem fails explicitly, with no hard-link fallback. Foreign
files and existing units with
extra hard links remain refused. Only a private, profile-specific unpublished
staging file is reconciled by an explicit installation retry.
Installation and removal acknowledge success only after the relevant directory
entries are durably synced. If a filesystem barrier fails, retry the same
operation; a retry also confirms durability when the definition is already
present or already absent. Credentials, profile data and task history remain
preserved.
On Linux, install, stop and uninstall can refresh one matching inactive systemd
cache entry before checking again. The cache never authorizes targeted service controls or
replaces the owned definition. A fresh `not-found` definition can retain failed
exit history; reconciliation does not reset that history. Status only observes.
If Status or Start reports `gateway_service_cache_stale`, run
`delegate gateway service stop` with the same profile selection, then retry.
Start still refuses an absent definition; it does not repair the cache itself.
If a valid definition appears during reconciliation, retry the same profile;
foreign or unsafe definitions remain refused.

`delegate gateway disconnect` stops and uninstalls only this profile's managed
connector service. It preserves credentials, approved workspaces, task history
and results. A pending stop is not reported as confirmed termination. Stopping a
connector does not cancel or prove closure of Delegate-owned provider tasks.
Foreground `serve` can exit nonzero when stopped during a failed dial or
reconnect backoff, because the earlier connection fault remains an error.
An exit code alone is not provider-task closure.
Uninstall retains the service definition when inactivity cannot be confirmed.
For a foreground connector, stop its own foreground process first; disconnect
does not signal an unrelated process merely because it holds the profile lease.

To revoke the remote device credential too, request it explicitly after local
connector inactivity can be confirmed:

```sh
delegate gateway disconnect --revoke
delegate gateway disconnect --revoke --headless
```

Revocation requires a fresh manage-only login and Gateway owner authorization.
The headless form prints the same approval URL and code without opening a
browser. Plain disconnect does not perform this login or revoke credentials.
Revocation preserves the local profile, pins and task evidence; it does not
cancel provider tasks. A failed or uncertain revocation is reported as an error,
so do not infer that the credential was revoked from a local service stop.

The Native disconnect path currently requires an available OS service manager,
including for a profile previously used only in the foreground. If that manager
is unavailable, the foreground process's owner must stop and join it. The
Gateway operator can separately revoke the credential without a browser on the
Gateway host:

```sh
gateway devices revoke --socket /absolute/private/run/admin.sock --device DEVICE_ID
```

See the [Gateway deployment guide](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/deployment.md)
for operator access. Remote credential revocation proves neither local connector
termination nor provider-task closure. It does not delete the device's local
profile or task history.

## Verification limits

The Gateway's [November 14 public Native onboarding checkpoint](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/verification.md#november-14-public-native-onboarding-checkpoint)
records dated live observations and their limits. Match its exact tested
revisions and environments to the release being installed; preparing a release
does not publish it or extend that evidence to other installations. Unit,
fixture and race checks alone do not establish real browser authorization,
provider authentication, service persistence or cloud-client compatibility.

The current [Gateway verification record](https://github.com/hishamkaram/delegation-layer-gateway/blob/main/docs/verification.md)
separates paired-process, native macOS, installed-provider and actual Cloud
evidence by revision. Home's two-turn Native and ChatGPT continuation passed at
the recorded candidate revisions. The automatic Mac maintenance correction,
Office rollout, other-provider coverage and seven elapsed days of Cloud refresh
remain unverified. Earlier results do not establish those later acceptance gates
or candidate release readiness.
