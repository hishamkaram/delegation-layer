# Remote delegation

Remote tasks use an embedded Go SSH connection to another prepared installation.
The destination owns admission, native supervision, execution budget, cancellation
and sealed outcomes. The origin retains immutable intent and dated observations;
its connectivity or downloaded files cannot change the destination's outcome.

Every new remote task requires an explicit positive budget duration or
`unlimited`. Unlimited requires destination capability `execution-budget-v1`
before an admitting send; finite tasks remain compatible with older peers.
Already-sent intents keep their existing-only reconciliation path and bytes.

## Prepare a destination

Install Delegate and its runner/supervisor on the destination. Install and
configure the intended provider under the remote user. Delegate does not install
providers, copy accounts or change host services. Make the installed `delegate`
visible to noninteractive SSH execution, or supply `--remote-executable` with an
absolute path containing only letters, digits, slash, period, underscore, plus
and hyphen.

Start `delegate supervisor ensure-owner --json` from a persistent user context
on that machine. Remote admission requires an authenticated resident; on Linux
it refuses a resident in a `session-*.scope` or a `user@UID.service` whose
account lacks existing systemd linger state. It only observes placement and
linger state; it does not configure either. Native acceptance establishes
logout survival on the tested host, not every session manager. Reboot can
interrupt work; reconnect never restarts a provider.
If the host cannot resolve a user-manager UID to its account name, the linger
check refuses that placement. This includes directory-service accounts absent
from the account lookup available to a static build.

Configure a literal alias in the originating user's SSH configuration. Listing
is passive. Use a probe for setup or troubleshooting. It contacts only the
selected device:

```sh
delegate devices list --json
delegate devices probe --device worker --provider claude:print \
  --remote-cwd /srv/project --json
```

Provider preparation is distinct from actual authenticated provider execution.
Preflight reports the resolved provider executable when static preparation
identifies it. The destination's SSH environment selects that installation.
Use only hosts and provider contexts validated for the intended workload.

`devices probe` reports separate configuration, connectivity, trust,
authentication, endpoint, root, resident and provider-preparation stages.
Stages remain unknown or skipped when earlier evidence cannot establish them.
Without both `--provider` and `--remote-cwd`, provider preparation is skipped.
Provider authentication always remains unknown: static preparation does not
execute an authenticated provider task. Diagnostics contain codes, source
locations and counts; they do not contain forwarded environment values.

## SSH support

| Setting | Behavior |
| --- | --- |
| User then system configuration | First obtained scalar/list value wins |
| `Host`, `Include` | Literal aliases; `*`, `?`, negation; sorted conditional includes |
| Include relative paths | User `~/.ssh`, system `/etc/ssh`; depth 16, 128 files, 4 MiB |
| Hostname, user, port, identities, agent, known-host files/alias | Supported bounded subset; `IdentityFile` is additive |
| Authentication | Supported file keys or Unix agent; encrypted file keys need an agent |
| `PubkeyAuthentication`, `PreferredAuthentications` | Honor key-authentication selection; refuse before key/agent access if it excludes public-key authentication |
| `GSSAPIAuthentication` | Accept configuration; key/agent authentication remains available, with an explicit diagnostic when selected GSSAPI cannot be used |
| `SendEnv` | Ordered additive patterns and `-pattern` removals select from one captured invocation environment; send before remote exec |
| Unknown key | Explicit fingerprint enrollment required |
| Changed/revoked key | Refused |
| `Match`, jump/proxy routing, executable helpers, canonicalization | Explicit unsupported-setting errors |
| `Ciphers`, `KexAlgorithms`, `MACs` | Ordered algorithm policy for connections and host-key enrollment |
| Other unsupported algorithm/authentication/trust settings | Explicit refusal |
| Windows | Unverified |

Device commands and dispatch read user SSH configuration followed by system
configuration by default. Omit `--ssh-config` for normal use. Use
`--ssh-config /absolute/supported.conf` to select a specific file, for example
after a probe identifies an incompatible default setting. This replaces both
default sources. Missing explicit files fail. The path is saved with task intent
and later controls reload it. Relative includes retain the user configuration
root.

The first applicable `Ciphers`, `KexAlgorithms`, or `MACs` value wins. Use a
comma-separated list of exact names to replace the defaults for that family.
Use `^` to prepend and `+` to append names. Use `-` to remove names or match
them with `*` and `?`. Modifiers apply to the embedded SSH library's defaults
and preserve the relative order of retained entries. This supports the three
prepend directives in Apple's standard macOS crypto include.

Replacement, prepend, and append reject names the backend does not support or
classifies as insecure. This also applies to a list that contains some supported
names. Omitted settings and retained default entries follow the library's
existing policy. Malformed lists, empty results, and policies the backend
cannot apply exactly fail before connecting. For example, removing
`curve25519-sha256@libssh.org` alone while retaining `curve25519-sha256` fails
because the library adds the alias back. Probe reports
`ssh_algorithm_policy_unrepresentable` for that setting. The setting
`-curve25519-sha256` removes only that name and keeps the `@libssh.org` alias.
Use `-curve25519*` to remove both names. A probe reports the configuration
source, line and directive.
For example, an unsupported positive name reports
`unsupported_ssh_algorithm_policy`, while a valid policy with no algorithm in
common with the server reports `ssh_algorithm_negotiation_failed`.

Other OpenSSH directives remain subject to the supported subset. Apple's
FIPS-only SSH profile uses additional host-key and public-key restrictions
outside this subset. Delegate uses its embedded SSH client and explicit host
key verification. External SSH, SCP and SFTP fallback, agent forwarding, and
credential synchronization are outside the supported workflow. Stock Ubuntu `SendEnv LANG LC_*` and
`GSSAPIAuthentication yes` settings work with key or agent authentication.
Full Kerberos authentication remains unsupported. An authentication policy
excluding public keys fails explicitly. The remote SSH server may decline
selected environment requests. Delegate reports a count and continues.
Selection is limited to 128 variables, 32 KiB per entry and 256 KiB total
before dialing.

Remote endpoint compatibility is based on the Delegate remote protocol version
and the capabilities required by the operation. Compatible installations can
use different Delegate release versions.

After verifying a host fingerprint independently:

```sh
delegate devices trust --device worker --fingerprint SHA256:EXPECTED --json
```

Enrollment writes Delegate's own trust file under its execution root, leaves
user SSH files untouched, and serializes conflicting enrollments.

## Dispatch and files

A remote task is ordinary unless dispatch names `--interactive`; the
destination's provider default is not used. The mode is saved with the intent.
Repeating the dispatch without a mode finds the saved task, and naming the
opposite mode is a request conflict.

Fresh remote dispatches check destination CPU and memory pressure by default.
The independent `--cpu-guard=false` and `--memory-guard=false` overrides require
the destination's advertised support before upload or admission. They are not
saved with intent and do not change existing-only reconciliation or a durably
rejected reference. Applying different guards after rejection requires a new
task ID; never replay uncertain work to change its guard selection.

Use exactly one workspace mode:

```sh
delegate dispatch --device worker --provider claude:print \
  --brief /absolute/brief.txt --remote-cwd /srv/project --budget 30m --json

delegate dispatch --device worker --provider claude:print \
  --brief /absolute/brief.txt --input-manifest /absolute/inputs.json \
  --output-manifest /absolute/outputs.json --budget 30m --json
```

`inputs.json` explicitly selects regular files:

```json
{"source":"/absolute/local/project","paths":["src/main.go","notes.txt"]}
```

Selected dirty and untracked files are included. Parent directories are created
implicitly; selecting a directory does not request recursive synchronization.
The exact snapshot bytes are retained before admission. Limits are 10,000 files,
1 GiB total and 256 MiB per file. Symlinks, hardlinks, special files, unsafe paths,
case collisions and reserved control/Git paths are refused. Only the executable
bit is preserved; modes are normalized to 0644/0755. Do not select credentials,
provider settings or installed executables.
If preparation stops after recording its manifest but before freezing all
bytes, later source edits can make that incomplete preparation conflict. Use
a new task ID; an existing manifest never silently selects newer bytes.

`outputs.json` is a JSON list of relative files, for example:

```json
["reports/result.txt","src/main.go"]
```

Declared files are captured after canonical closure, including cancellation or
expiry, under a separate finite auxiliary budget. Their receipt records capture
time and task/input provenance. A prepared remote workspace is externally
mutable, so capture does not claim exclusive provider authorship. Missing files
and capture errors do not change the provider outcome.

## Observe, reconnect and collect

Keep the returned `remote:ID` handle intact:

```sh
delegate status remote:ID --json
delegate events remote:ID --json
delegate collect remote:ID --watch 30s --out /absolute/downloads --json
delegate cancel remote:ID --json
delegate remote reconcile remote:ID --json
delegate remote list --json
delegate logs remote:ID --json
```

Clarification replies and steering use the existing commands with that handle
and their original message IDs. Support remains provider-capability dependent.
A destination that runs an earlier release accepts a reply without its
[author label](../skills/agent-integration/references/interaction.md#name-who-wrote-a-message)
and the response says so. It refuses a reply without answers, such as `--decline`,
before anything is saved or sent. Each reply or steer first asks the destination what it
supports, which adds one exchange.
Remote continuation and offline recheck are not exposed. Teams,
schedules and local-workspace options do not implicitly target remote machines.

Transient connection failures receive at most five total attempts, with 1, 2, 4
and 8 seconds of backoff inside the command deadline. Every connection verifies
trust and recorded destination identity. Authentication, trust, protocol and
request conflicts stop without retry.

An SSH command exit distinguishes a missing remote Delegate (127), a
non-executable entry point (126), and other endpoint failures without exposing
remote stderr. A malformed acknowledgment after a possibly sent admission is
still unknown, even when its protocol error is not retryable. A valid framed
response remains evidence even if the entry point exits unsuccessfully later.

Uncertain acceptance returns exit 3. When the destination explicitly reports
`not_created`, such as an early missing-resident refusal, the origin records a
definite rejection. Correcting that refusal requires a new reference. Repeating
a rejected reference never admits it again and reports the destination's reason.

Other destination refusals, such as resource pressure or an `--interactive` the
provider does not support, can instead preserve `task_record: unknown` because
remote requests carry an explicit task ID. The nested envelope reports the
reason, for example `resource_pressure` or `unsupported_option`, and
`stop_and_report`; exit 3 does not make it a pending-only response. Report the
failure and stop this attempt. Do not loop reconciliation or create another
reference automatically. Reconciliation remains existing-only and cannot turn
that refusal into a new admission. The origin keeps the answer it received, so a
repeat shows it under `last_observation`. If the connection was lost before a
refusal arrived, its reason is not known. The copy never proves that no task
exists.

After admission might have been sent, reconnection only reconciles the original
immutable request. The origin records acceptance for an existing task only
after the destination proves a durable match. Incomplete or unreadable history
and a failed directory sync leave acceptance unknown. Once the evidence is
available, reconcile the same reference. Missing proof never permits fresh
admission, another task ID or failover. Transfers resume bytes and controls
retain IDs. No retry renews the provider's execution budget.

When checking an existing task before a control or download, a missing request
returns `acceptance_unknown`. Reconcile the same identity. An unreadable or
interrupted request returns `evidence_unavailable`. Inspect the destination
evidence and retry the same handle once the read problem is resolved. A verified
`identity_mismatch` calls for checking the destination, root and task handle.

The response keeps the authoritative remote envelope separate from connectivity,
last-observation time and file-download reports. An unavailable connection does
not mean failed execution or completed cancellation. An acknowledged cancellation
is distinct from confirmed native closure.

The last observation never goes back to an earlier state of the task, and no
answer without a final result replaces one that has it. When another command
records an answer while a request is still open, for example during `--watch`,
the two cannot be ordered. Delegate then asks for the current status and records
that answer. Each command still shows the answer to its own request, but can take
up to ten seconds longer, and its `observed_at` is the time after that. If the
current status cannot be read or recorded, `observation_cache_write_failed`
appears in the response diagnostics and the last observation can be out of date.

The recorded time is when the answer arrived, not when it was saved. One case
differs: a final result that replaces an overlapping answer with a later time
takes that later time, so that recorded times do not go back.

Downloads go beneath the explicit destination in a private task-specific
subdirectory. Existing unowned or replaced task directories are refused.
If an owned task directory was removed, choose a new `--out` directory.
Partial files remain distinguishable from verified files; publication never
overwrites unrelated files. Applying or merging changes is a separate decision.

Ordinary commands omit `--root`; it selects originating state only when supplied.
`--remote-root` explicitly selects destination state. Subsequent operations retain
that exact resolved destination, root and task. Host/user/root changes never
silently retarget work. A changed native root pin permits only verified passive
reads and downloads, with a diagnostic; mutations are refused.
Root identity is checked before and after operations. Output and snapshot
directories are task-specific siblings of the root and use rooted component
access. These checks do not protect against malicious same-user replacement
and restoration within one operation; the user already owns the stored state.

## Bounded log snapshots

`logs remote:ID --json` returns metadata for stdout and stderr without raw bytes
or destination absolute paths. Explicitly select a stream to read a snapshot:

```sh
delegate logs remote:ID --stream stdout --offset 0 --limit 65536 --json
delegate logs remote:ID --stream stdout --cursor SAVED_CURSOR --limit 65536 --json
```

The limit defaults to 65,536 bytes and cannot exceed it. `logs.data_base64`
preserves arbitrary bytes; `logs.range` reports the offset, returned length,
observed file size, seal state, range checksum and next opaque cursor. Empty
EOF ranges are valid. A live EOF is only an observation; a later snapshot may
contain appended bytes. There is no follow mode.

A cursor binds the destination root, task, stream and native file object.
Foreign cursors, replacement and truncation fail explicitly. An explicit offset
must agree with a supplied cursor. Sealed whole-stream checksums are expected
manifest metadata; range checksums attest only the returned bytes. Seal and
complete flags do not certify a full reread of the file. Full task/result
evidence keeps its existing validation. Log snapshots neither cache raw bytes
in origin history nor acquire admission, capture or execution authority.
Older destinations lacking the log capability are refused before a log request.

## Storage and explicit retirement

The origin reference owns its retained snapshot; the destination task owns its
staged workspace and captured outputs. These are retained history, with no
automatic garbage collection. A snapshot can retain both staging bytes
and a materialized workspace, so budget disk space for both copies per host.

New byte families use the recorded layout
`.<root-name>.remote-data/<root-id>/<task-id>/{snapshot,inputs,outputs}` beside
the corresponding state root. Origin and destination select their layouts
independently; destination layout is negotiated before its cwd and intent are
fixed. Existing legacy snapshot/input/output directories remain in place and
are read through their recorded layout. No migration is inferred from path
existence.

```sh
delegate remote usage remote:ID --scope both --json
delegate remote retire remote:ID --scope both --dry-run --json
delegate remote retire remote:ID --scope both --apply --json
```

`--scope` accepts `origin`, `destination` or `both` (the default). Usage is
passive and reports observation time, layout, family paths, bytes, entries and
availability. Its walk stops after 10,000 entries per family and marks truncated
observations. Preview is the default for `retire`; `--dry-run` makes it explicit.
Preview writes no records and never probes execution locks. Preview is advisory;
`--apply` rechecks all requirements while holding the role's exclusive byte
lease. A busy lease or transient-only fault returns exit 3; a concrete fault
remains exit 1, including when joined with a transient error.

`--apply --scope both` applies each side independently: origin bytes may be
retired even when the destination refuses or cannot be reached.

Destination retirement requires canonical terminal closure, released execution
and completed declared-output capture. Origin retirement requires a sent or
definitely rejected reference. Newly admitted Delegate tasks whose cwd is inside
a managed family register an immutable dependency before task creation;
retirement also waits for those consumers' canonical closure and capture.
Uncreated, missing or unreadable consumer evidence blocks deletion. Legacy
destination input workspaces report `legacy_inputs_consumers_unknown`; there
is no force option. These checks cover admitted Delegate consumers, not arbitrary
shell processes or tasks admitted by older installations.

Apply records a durable tombstone before deleting only the selected byte
families, then records completion. Retries preserve the tombstone and repeat
incomplete deletion safely. Failure leaves the tombstone in place; correct the
reported filesystem problem and repeat the same operation. No new upload or
managed consumer can adopt retired bytes. Origin references, destination task
records, capture receipts, raw logs, result payloads, downloaded files and a
user-prepared cwd remain intact. Status, collect, reconciliation and bounded
logs remain available; removed captured outputs report `retired` without a new
download. No cleanup command is implied by task expiry. Older destinations
lacking retirement support are refused; origin-only scope remains independent.

Selector validation rejects case collisions but does not normalize Unicode.
Different Unicode spellings that collide on the destination filesystem fail
during materialization without overwriting the existing file.
