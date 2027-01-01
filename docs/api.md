# Integration API

The supported integration surface is `delegate` and its versioned JSON output.
Go packages under `internal/` are private implementation details.

## Request flow

Use the [command reference](../skills/agent-integration/references/command-reference.md)
and [captured manual example](../skills/agent-integration/examples/read-only-task.md).
Apply [task creation](../skills/agent-integration/references/result-handling.md#task-creation)
before observing or retrying any request.

## Task control response

The packaged [task response contract](../skills/agent-integration/references/result-handling.md#task-control-response)
owns the envelope, authority fields, and descriptor rules.
[JSON examples](../skills/agent-integration/examples/json-results.md) show abbreviated shapes.

## Live task stream

[`delegate attach`](../skills/agent-integration/references/attach.md) is the stream
for apps that show a running task: one JSON record per line, resumable from the
last record handled. It has its own record schema and exit codes, separate from the
task envelope. It reads any local task of this root, including one that the
Gateway created. With `--input` the same connection sends replies and guidance, one
JSON object per line. Stream text is what the provider printed; `result` records and
the `end` verdict carry the validated answer.

An app that starts tasks but cannot show their questions should start them as ordinary
tasks: see [when nobody will answer](../skills/agent-integration/references/interaction.md#when-nobody-will-answer).

## Verified local answer export

[`result save`](../skills/agent-integration/references/command-reference.md#result-save)
exports a committed ordinary task's complete verified answer to a new caller-owned
file. Its additive `saved` field reports path, length and digest without answer
bytes. If cleanup fails after publication, the operational error and `saved`
coexist; the exported file already exists and must not be retried or deleted.
Task evidence, lifecycle and connector guard requirements remain unchanged.

## Guarded connectors

The additive [local connector contract](connector-contract.md) owns root/project
guards, immutable gateway receipts, passive resolution, verified result ranges
and explicit origin recovery. Accepted outcomes do not independently prove
execution lifetime closure or release quota.

## Remote responses

Remote task controls can return an origin envelope with the destination reply
under `remote`; `remote.response` carries the original task envelope when
available. Connectivity, dated
`last_observation` and download reports are separate observations. Do not apply
local task-field decisions to the outer origin envelope or infer task failure
from connection loss. Before a task envelope exists, a validated destination
reply can instead carry `remote.failure` and `remote.task_record`. Check
connectivity and concrete errors first; a zero-value `remote` object after a
connection failure is not destination evidence.
The [remote workflow](remote-delegation.md#observe-reconnect-and-collect)
owns remote handles, uncertainty, supported controls and transfer behavior.

Remote log commands add `logs.streams` metadata or an explicitly requested
`logs.range` with `logs.data_base64`; these are observations, not task outcomes.
`remote usage` and `remote retire` return per-side `usage` or `retirement` maps.
With `--scope both`, one side can report progress while the other fails; preserve
both reports and the error. Device probes add derived `stages` with state, code
and next action, without promoting static preparation to authentication proof.

## Checkpoint response

See the [checkpoint response contract](../skills/agent-integration/references/workspaces.md#checkpoint-response)
and [decisions](../skills/agent-integration/references/result-handling.md#checkpoint-results).

## State model

See [state dimensions](../skills/agent-integration/references/result-handling.md#task-control-response).
Queue addresses are not task identities.

## Offline answer recovery

See [offline recovery](../skills/agent-integration/references/result-handling.md#offline-recovery).

## Discovery API

See [providers and capabilities](../skills/agent-integration/references/command-reference.md#providers-and-capabilities).

## Model discovery contract

See [model response fields and exits](../skills/agent-integration/references/command-reference.md#choosing-models-and-effort).

## Capability contract

See [capability projections](../skills/agent-integration/references/command-reference.md#providers-and-capabilities).

## Idempotency and continuation

See [single-use task identity](../skills/agent-integration/references/command-reference.md#dispatch)
and [continuation](../skills/agent-integration/references/continuation.md).

## Collection contract

See [observation and result decisions](../skills/agent-integration/references/result-handling.md#observe-and-collect).

## Operator integration limits

Ordinary local task/control JSON responses are bounded to 1 MiB.
[Saved-schedule detail](../skills/agent-integration/references/command-reference.md#schedules)
responses containing the saved request and
[Team management responses](../skills/agent-integration/references/command-reference.md#teams)
have a 2 MiB bound. Task/schedule envelopes can shorten oversized diagnostic
text to fit their bound while retaining authority fields and descriptors.
Native event streams and answer files have their own evidence bounds; they
are not embedded as unrestricted text in the control envelope.

A client must preserve the exit status separately from the JSON and tolerate
optional fields. Syntax errors may print usage on stderr without a JSON response.
For advanced external supervisor or worker integrations, use
[supervisor binding](cli-reference.md#supervisor-binding).
The [architecture](architecture.md) describes implementation ownership;
it is not a public Go API.

## Passive readiness report

The [doctor contract](../skills/agent-integration/references/command-reference.md#doctor)
owns schema version 1, field meanings and exits. Its observations are separate
from task responses: no task identity, authentication proof or launch authority
is created.

## Passive wait and scheduler reliability

`wait` returns `wait.mode`, `satisfied` and bounded `tasks` in requested order.
Each entry retains admission/liveness/publication independently, plus `ready`,
a readiness reason and optional status/failure. Readiness does not establish
provider success or continuation eligibility. Exit codes are 0 for the condition,
1 for a typed missing-task/observation fault, 2 for invalid input and 3 for expiry.

`schedule health` returns the durable `schedule_health` projection, including
coverage gaps and holds, independently of cached history and host readiness.
History/execution retain public-safe admission diagnostics in
`occurrence.failure`; absence of task files cannot erase the occurrence.
`schedule policy` owns mutable quota policy outside immutable definitions.

Quota rejections may carry optional `outcome.quota.not_before` reset advice,
validated separately from the unchanged quota diagnostic. It is provider advice,
not permission to retry or a promise of account readiness. Existing sealed
outcomes are not rewritten. Opt-in policy alone determines bounded holds.

`last_provider_output_at` and `provider_output_activity` are approximate capture
metadata after validated provider start, not liveness or heartbeat authority.
`idle_timed_out` identifies opt-in output-silence expiry. Preserve actual outcome,
stop, failure and continuation facts independently.
