# Contributing

## Development setup

These repository guides describe main; published installs may lag. For a source
build, install the Go release in [`.go-version`](../.go-version) yourself and put
it on `PATH`, with `GOTOOLCHAIN` unset or `local`. Use Python 3.12, Node.js
22.13+ on the 22.x line or Node.js 24+, and repository-local pinned tools. Node is
for installer, plugin and lint compatibility checks; Python is for repository
tooling and black-box tests, not the Go CLI runtime.
`make skill-package-check` runs the PATH commands that setup prints in the real
zsh, bash and fish, with a temporary home. It names each shell that is not
installed as skipped. `DELEGATE_REQUIRE_SHELLS=1` turns a missing shell into a
failure; the CI skill-package jobs install the shells and set it.
Linux desktop-portal protocol tests require an installed `dbus-daemon`. They run
an owned private bus and simulated portal through Native's command owner;
they do not connect to the user's desktop bus or prove real browser activation.
Run `make tools` to install the project's tools under ignored `bin/`; it does
not install Go. For platform checks, `make tools-go tools-node` installs the core
Go tools and locked JavaScript lint dependencies. Then run `make build`, which
requires both that compiler and the pinned tools checked by `make tool-versions`.
Keep the native `bin/delegate` and `bin/delegate-run` from the same build colocated.
If `GOROOT` is set explicitly, it must match the selected compiler; a matching
`go version` alone does not prove the assembler and other tools use that release.

The golangci-lint, GoReleaser, ShellCheck and test-Pueue archive installers report
eligible transient download failures and try the same exact release asset once
through GitHub's public asset API. This fallback requires Python 3 and sends no
credentials unless explicitly configured as below. The pinned release, asset
name and whole-archive checksum stay the same. API rate limits, invalid metadata,
incomplete downloads or checksum mismatches fail installation; the fallback does
not guarantee availability. The shell archive helper validates its positive byte
limit before network access and rejects an oversized file even when curl reports
success. This bounds accepted files; older curl releases may continue an
unknown-length transfer past that limit before the helper rejects the file.
Pueue uses the fallback only when opening the primary request fails; errors
while copying its body remain failures.

The version-pinned `go install` builds and hash-pinned Python packages run
through [`retry.sh`](../scripts/tooling/retry.sh), which repeats a failed install
twice and prints each failure. Tests and checks never use it.

For optional API authentication, supply `DELEGATE_TOOL_DOWNLOAD_TOKEN` in the
installation command's environment. Unset or empty means anonymous; this
transport does not discover `GH_TOKEN`, `GITHUB_TOKEN` or GitHub CLI credentials.
CI installer steps supply the existing read-only `${{ github.token }}` through
this dedicated variable. Provider installation, candidate builds and proof steps
do not receive it. Authorization is sent only to the direct API requests and
is never forwarded on redirects. API HTTP failures report the request phase,
authentication mode and available numeric rate-limit fields. A 403 alone does not
establish rate limiting.

Supply a compatible `pueue`/`pueued` pair beside those binaries, in `../libexec/`
relative to their directory, or through `PATH`. `PATH` lookup selects `pueue`;
`pueued` must sit beside the resolved client, rather than elsewhere on `PATH`.
`make build` does not supply that pair. Runtime compatibility follows required
command/schema behavior; `4.0.4` is the
[test download](../scripts/pueue_assets/install.sh) and
[fixture baseline](../internal/pueue/testdata/README.md), not a runtime version
pin or provider allowlist. The download helper installs only Pueue from fixed,
verified `v0.3.1` distribution archives. It verifies the compressed archive and
extracts the selected pair without hashing executable members or reusing cached
programs. Updating that dependency requires an explicit verified archive/source
update; it never follows the candidate being built or a moving latest release.
See the [installed-executable rule](../agents/_data/product-boundary.md#installed-executables).

Keep the behavior, affected area, non-goals and done condition in the existing
plan. [AGENTS](../AGENTS.md) owns collaboration/scope defaults; load only the
specialized rule or skill relevant to the work.

### Fixture installations

Fixture drivers build their commands directly from `--source-root` into owned
installations. Private CLI, scheduler and managed-workspace drivers build
Delegate and delegate-run; private CLI also accepts `--upgraded-source-root`
for a distinct source checkout. Supervisor, hermetic, inspection and contributor
drivers build their specific fixture commands at the required sibling or quoted
paths. Their `--tools` directory inputs are retired and fail explicitly. These
builds use the selected checkout, including uncommitted changes. Use the
repository compiler pin from development setup; the build commands set
`GOTOOLCHAIN=local`.

Selected installed programs run in place. These drivers never clone executable
images or hash them for receipts. Data/configuration, source-input and sealed
evidence digests remain integrity checks. Managed-workspace fixtures install
their own verified archive Pueue pair; private CLI upgrade scenarios do likewise.
Other supervisor fixtures retain explicit installed Pueue paths for their
required invocation observations. Missing or incompatible installations fail
explicitly. Unknown build/child closure retains the owned paths for diagnosis.

Child installation failures identify `build-delegate`, `build-delegate-run` or
`install-supervisor`, with an exit code or bounded-command reason. Private CLI
receipts preserve these typed details under `failure.installation`; compiler and
download output, arbitrary exception messages and inherited settings remain private.

`make acceptance-supervisor` and `make acceptance-inspection` let their drivers
own the fixture builds. The standalone `make supervisor-fixtures` and
`make inspection-fixtures` remain available for direct fixture work; they are
not prerequisites for those drivers. Source builds and finite fixture tests do
not establish native lifecycle or real-provider acceptance.

## Development checks

Run focused tests while editing. Recognized documentation, skill-content, and
diagram changes use `make check-docs`. Pull requests and pushes to main use the
light content checks only when every changed entry matches the content paths
and ordinary non-executable file modes in the authoritative
[CI selector](../scripts/change_scope/cli.py). Unknown paths, including historical
fixtures under `internal/`, unexpected modes, runtime, install/build logic, CI
policy, and uncertain or mixed changes use the full project gate on stable source:

```sh
make check
```

It covers Go race tests, Python discovery, static checks, package
checks, formatting and vulnerability scanning. Do not run those suites again
as separate targets after the aggregate unchanged. `make test-native-harness`
is useful during acceptance-driver edits; its Python tests are already in
`make test-python` and the final aggregate. Required CI runs the complete gate on
Linux and splits the platform gate across two `macos-latest` runners. The two
macOS required check names retain `macos-15` for existing branch protection; runner selection follows
GitHub's latest stable image. The platform gate keeps Go vet, lint,
builds, race tests, and Python/Node runtime tests on both hosts, including
platform-specific source and behavior. It omits only the shared static checks
already run on Linux. Do not dispatch a second full workflow merely to certify
the first.

On each host, checks and native acceptance run as independent jobs from the
same checkout revision. Each installs its own prerequisites and builds its own
fixtures. Acceptance scenarios stay serial within their job, including
consecutive upgrade and scheduler recovery.

On macOS, local `make check-platform` still runs the full `make test-race`.
It tests the other packages first, then `internal/app` and its subpackages.
CI schedules the same work in parallel on separate runners.

- `make check-platform-macos-base` runs the other Go packages and all
  remaining platform checks, including Python, smoke and native TUI checks.
- `make test-race-macos-app` runs only the app race group, one package at a
  time (`-p 1`) to isolate process-heavy tests.

Both use the same Makefile partition of `go list -race ./...`. The race
detector and `-count=1` apply throughout. The watchdog per test binary is
45 minutes for the macOS app group and 30 minutes elsewhere. Each macOS
platform and acceptance job keeps a 90-minute limit.

Full runs require checks and acceptance on both hosts. The macOS gate also
requires the app job and matching digests of the full package-to-group list
from both runners. Missing outputs fail the gate. Content-only runs require
Linux documentation checks and skip Linux acceptance and all three macOS jobs
behind the gate. Invalid selection, failure, cancellation or an unexpected
skip cannot satisfy the gate. The small gate jobs run on Linux.
Parallel owners give earlier feedback but add setup and runner costs; elapsed
time depends on runner allocation and the selected work.

A newer push to the same PR cancels its obsolete CI run. Main and manual runs
have distinct concurrency groups and do not cancel each other. Expensive work
remains cancellable; bounded evidence handling can still run. Cancellation is
not a successful check or proof that all fixture resources closed.

Run the checks in this order, so that a long suite runs once per settled change:

1. While editing and while fixing review findings, run the focused checks of the
   changed packages and their affected consumers.
2. Start the required full gates after the integrated review settles the source.
   Reuse trustworthy results for unchanged inputs, including CI. Do not repeat
   on another local host what CI already runs there; use one to reproduce a
   host-specific failure or to check behavior CI does not cover.
3. After a correction, rerun only the checks it invalidates. Broaden for
   uncertainty you can name.

Record the scope, results and remaining gates in the review or PR notes. Fix
actual failures: a rerun that passes does not explain the first failure. A setup
failure is blocked, not a passing test. Final independent review covers the
integrated change; do not repeat it separately for every worker. Unrelated
findings are reported separately, not automatically added to the ticket.

The private-CLI acceptance driver routes the first SIGINT, SIGTERM or SIGHUP
through its existing failure/finalization owner. A first signal during cleanup
is deferred until that once-only cleanup and refused-leader disposal finish;
later signals do not interrupt it. The receipt decision samples a pending
interruption before writing. A signal after that decision cannot rewrite the
receipt; the interruption still determines the exit unless an earlier scenario
failure takes precedence. Original handlers are restored on exit. Secondary
finalization errors stay attached to the initiating failure. SIGKILL and forced
runner termination cannot establish cleanup; retain and report incomplete proof.

The capacity fixture owns admission grants and the attempted-task ledger. A fatal
dispatch failure closes grants before waiting for calls already in flight; those
calls still record their created task IDs for cleanup. Initial confirmed resource
refusals keep their single bounded retry. The first confirmed CPU refusal records
one bounded process-role snapshot in the existing receipt. It is diagnostic,
not causal attribution or closure evidence. An unjoined diagnostic child prevents
a successful fixture result. CPU and memory guards remain enabled by default.

### Focused app and fixture checks

Select the behavior being edited before running the full gate. For example:

```sh
go test -race -count=1 -timeout=30m ./internal/app -run '^TestAppControlFixturePreservesRaceDiagnostics$'
go test -race -count=1 -timeout=30m ./internal/supervisor/testsupport -run '^TestWriteExecutable'
go test -race -count=1 -timeout=30m ./internal/app -run '^TestContinuationSuccessorsReceiveCurrentOutputPredicate$/^claude_read-only_native-permissions-v3$/^continue_--task$'
```

The first command checks pure captured-environment decisions. The second checks
executable-fixture ownership, including a native Linux write/fork regression.
The third exercises one real-store continuation case;
it does not cover the other providers, permission modes or continuation entrypoint.
Confirm the selected cases actually ran. Pure decision tests should use isolated
inputs; persistence and process-lifecycle checks retain their real consumers.

Add `-json` to collect timings while preserving the command's exit status. Separate
build/setup time from test execution, and account for overlapping parallel tests.
Compare performance with matching toolchain, cache, race options and concurrency.
Changes to shared fixtures require their consumers as well as the fixture tests;
these focused commands do not replace the required final gates above.

To check that interactive Codex setup leaves the user's `config.toml` unchanged,
run the installed Codex against temporary homes. The test sends Delegate's own
setup requests and stops before the first turn, so it needs no login:

```sh
DELEGATE_TEST_NATIVE_CODEX=1 \
go test -race -count=1 ./internal/provider/codex/interaction -run '^TestNativeThreadSetupLeavesCodexConfigurationUnchanged$'
```

The native orphan-restart regression uses an owned candidate installation and
the selected Pueue pair. It exits a fixture resident after the real daemon birth,
then checks same-token recovery, the retained retirement witness, actual Wait
custody, replay and a subsequent restart. To additionally verify admission and a
result through the user's installed Codex account, explicitly opt in:

```sh
DELEGATE_TEST_LIVE_CODEX=1 \
DELEGATE_TEST_PUEUE=/absolute/installed/pueue \
DELEGATE_TEST_PUEUED=/absolute/installed/pueued \
go test -race -count=1 -timeout=30m ./internal/app/testsupport/nativecli -run '^TestSupervisorRuntimeRestartOrphanPublicCLINative$'
```

Run outside a supervised task on native Linux or macOS with the pinned compiler
and Codex on the original `PATH`. This mode uses the original native provider
configuration and account, without copying credentials. It submits one read-only
Codex task with an explicit two-minute budget after recovery and before receipt
supersession. It requires the fixed result and canonical worker/scope closure;
missing prerequisites fail the explicit opt-in. The default test does not launch
a provider. Live mode allocates a short owned directory under native `HOME` so
the state stays outside provider runtime write areas such as `/tmp`. Uncertain
task creation or closure retains the owned fixture paths.
The test bounds setup and work together and reserves time for cleanup before
the outer watchdog. The Codex task's scope includes its required help capability
probe and one provider turn; both launches must have canonical closure.

### Terminal workbench acceptance

TUI changes need a real terminal check on native Linux and macOS; cross-builds
and model tests do not establish PTY or signal behavior. After installing the
existing test supervisor pair, run:

```sh
make acceptance-tui
```

This target builds the production CLI, `bin/tui-native` lifetime/PTY helper and
the test-only `bin/tui-task/{delegate,delegate-run,provider}` installation in
place. The task fixture keeps the real application, TUI and task lifecycle;
only its provider boundary is replaced. It launches no paid provider turn.
Pueue defaults to `bin/test-supervisor/{pueue,pueued}`; set
`DELEGATE_TEST_PUEUE` and `DELEGATE_TEST_PUEUED` to select an existing installed
pair. Programs are not copied or fingerprinted.

For direct driver use, supply absolute installed paths and a **new** output
path (replace `/absolute/repository` with your checkout):

```sh
python3 -m scripts.acceptance.tui.cli \
  --binary /absolute/repository/bin/delegate \
  --control-helper /absolute/repository/bin/tui-native \
  --task-binary /absolute/repository/bin/tui-task/delegate \
  --pueue /absolute/repository/bin/test-supervisor/pueue \
  --pueued /absolute/repository/bin/test-supervisor/pueued \
  --output /absolute/repository/bin/tui-acceptance-evidence
```

The receipt records actual cases, platform and cleanup. Terminal cases exercise
keyboard/paste/resize, orderly and signal/hangup exits, non-TTY refusal, native
child closure and restoration where the terminal remains observable. Supplied
task-fixture paths additionally exercise the real lifecycle through a controlled
provider. Missing task fixtures leave those cases explicitly unverified; a
terminal-only run does not prove task operations. Fixture directories are
removed only after supported closure is proven; failure retains evidence and
unresolved resources. Treat those as blockers, not successful cleanup.

`make check-platform` includes this native acceptance with the existing smoke
checks on both platform gates. Report each host's actual result, including
unverified cases; this guide does not assert that a pending CI run passed.
Keep direct action/stream-writer coverage aligned when adding controls. Ordinary
provider/lifecycle acceptance remains separate and must not be replaced with
this controlled provider fixture.

The frontend packages own form values/presentation; `app.Workbench` and existing
domain owners retain validation and writes. CLI help and form defaults derive
from the typed command engine in `internal/app/commandparser/commands.go`.
Changes to user-visible
controls also reconcile the [TUI guide](terminal-workbench.md), command/result
references and affected architecture guidance before final review.

### Static analysis

`make tools` installs Ruff, ty, ShellCheck, jactionlint, zizmor, and the separately
locked JavaScript lint dependencies into `bin/`. `make lint-static` runs all six
mandatory checks; `make verify-static-gates` proves rejection and acceptance
with temporary fixtures. Both are included in `make check`, and any finding
fails the gate.

CI runs these shared source and workflow checks once on Linux, the only job that
installs the full `make tools`. The macOS checks job installs
`make tools-go tools-node`; every other job installs `make tools-go`. Go vet, lint, builds,
race tests, and Python/Node runtime tests still run on both native hosts. The
default `make check` runs the shared checks followed by the platform gate.
The source inventory command, `go run ./cmd/source-inventory --kind python`
(or `javascript`, `shell`, `go`), emits absolute NUL-separated paths,
including maintained untracked additions and excluding ignored scratch.

Workflow syntax checks use the pinned jactionlint correctness profile, which
preserves actionlint checks and supports current GitHub syntax. All workflows,
including release, are checked without ignores or baselines. Zizmor checks
workflow security offline with its default `regular` profile, strict input
parsing, and ignores/configuration loading disabled. ty targets Python 3.12 and all platforms; this is
source analysis, not proof of execution on each host.

For a focused type/security check, run `make diagnostics`; install just those
tools with `make diagnostic-tools`. They keep their historical
`bin/diagnostics/` installation directory but are also required by the main
gate. Review findings against the code and fix real defects with regression
coverage. Do not hide findings in a baseline or weaken checks to obtain a pass.
Ruff automatic fixes are disabled; review facade consumers before changing an
apparently unused import.

Goleak supplements the existing race detector in adopted test packages. Its
shared helper checks after test cleanup and preserves failing exit statuses.
Tests which deliberately transfer work to another process keep their explicit
helper exit path; normal tests must settle owned work before the suite ends.
Neither check establishes native child-process closure by itself.

### Architecture and maintained source

Use the [architecture guidance](../agents/_data/maintainability-contract.md#architecture-guidance)
when changing ownership or dependencies. Tests and fixtures are maintained code.
Every change follows the [module organization rule](../agents/_data/maintainability-contract.md#module-organization).
Complete the PR ownership section with source evidence, including the independent
assessment. If no responsibility changes, explain why.

Run `make check-organization` after adding or moving files. Both platform
and documentation gates check tracked and untracked paths, including tests,
fixtures and scripts. Put related files in the actual owner instead of giving
them a common prefix. Preserve native test discovery and platform suffixes.
Keep unrelated decisions separate even if the names happen to match.

When the check flags an unusually large source, follow the
[growth review rule](../agents/_data/maintainability-contract.md#module-organization).
Compare earlier and current owners, including files combined in the change.
Split independent decisions and move their consumers and tests. For cohesive
sources still flagged, use the path and source digest printed by the check and
record the reason in [cohesion.json](../agents/_data/cohesion.json).
Explain the decision in the PR for independent review. Check growth below
the automated triggers too.

The Linux and macOS platform gates run the typed guard in the ordinary race
suite. The gate requires actual passes from the guard, its paired fixtures and
its registry checks. A skipped or missing guard fails the gate. Use
`go test -count=1 ./internal/architecture` for focused feedback. The guard
checks resolved control journal writers and import direction. Presentation
can use a log descriptor without acquiring a store. A new writer must belong
to the journal's owner. Moving the writer requires updating the permission
and its fixtures. Test sources share the capability checks, while external
tests can exercise the real entry points.

The architecture test binary temporarily restarts itself with
`GOMAXPROCS=1` when needed. This makes the pinned `go/packages` loader
serialize type checks before they can race on a shared generic type in
Go 1.27.5. Other test binaries keep their normal settings. Race detection
stays enabled in the platform gate. When updating Go or `x/tools`, check
`TestSharedIteratorResult` and the full guard under `-race` before removing
this workaround.

An import check cannot identify duplicated business decisions. Direct typed
references cannot establish the behavior of a dynamic callback. Inspect those
paths, the actual test selections and any source outside the host build during
independent review. Preserve the existing script ownership and static gates.

`make fmt` and `make fmt-check` use the Git source inventory, including untracked
and build-excluded Go source and excluding ignored scratch. The formatter uses
`--kind go --allow-empty` so a checkout with no Go files is a no-op.

Acceptance drivers, lifecycle helpers and fixtures live in one
`scripts/acceptance/` feature tree. Production imports use the defining
`scripts.acceptance.<feature>` module. Tests live in their feature's `tests/`
directory; shared test-only helpers live in `acceptance/testing/` and are never
production dependencies. For example:

```text
scripts/acceptance/
  native/cli.py
  provider_drivers/{agy,claude,codex}/cli.py
  provider_drivers/ccr/fixture.py
  private_cli/{capacity,handoff,nested,contention,scheduler}/
  evidence/                  # bounded files, records and source evidence
  processes/                 # owned command execution and completion
  <feature>/tests/
  testing/                   # test-only shared setup
```

Driver entrypoints support their documented direct path and module form, for
example `python3 -m scripts.acceptance.native.cli --help`. Both use canonical
modules. Direct CLI bootstrap removes its feature directory from the import
search path so its files cannot shadow a standard-library module. Patch the namespace
the consumer actually imports. `make test-native-harness` discovers acceptance
tests; `make test-python` includes them once with all maintained Python tests.
That target runs each test module in its own process, up to four at a time, so a
test must not depend on another module or on a fixed shared path. Its last lines
name every failed module and the command that repeats it. A module still running
after five minutes shows its latest output and the last test it started, so a
stuck test is named even if the job is killed. Modules end by themselves when the
runner stops or dies; one inside native code that keeps Python's interpreter lock
ends when that code returns. To run one module at a time, use
`python3 scripts/parallel_tests/cli.py --workers 1`.

The shared process registry owns Start, uncertain starts and exact Wait for each
child. Interactive pipe consumers can pass
`borrowed_input=BorrowedInput(input_fd=...)` instead of finite stdin. The caller
keeps that read descriptor valid through Start, then closes its copy immediately
on return or error. The caller owns the nonblocking, deadline-bounded writer and
closes it to deliver EOF. The port does not close or change the borrowed
descriptor; its receipts record pipe identity without claiming input bytes or
EOF. Existing bounded stdout capture can be combined with this input port.

`scripts/release_verification/` separately owns release build, installation and
gate policy, with tests in `scripts/release_tests/`. It may consume shared bounded
source evidence from acceptance; acceptance does not import release verification.
Every GitHub read of the release verifier is repeated only after a recognized
transient HTTP server error or an interrupted connection.
[One classifier](../scripts/release_verification/transport/failure.py) decides
that from complete `gh` diagnostics. A read has at most three CLI attempts inside
its one execution budget, including backoff: 30 seconds for the release tag and
the latest release, 60 for immutable source reads, 120 for API requests and
release assets, and 600 for artifact downloads. A download starts again from an
empty file. Receipts record each attempt with a safe category, never the
private stderr. Permanent, rate-limit, unknown and process-lifecycle failures
stop; source completeness, size and Git-blob checks still apply. Writes to GitHub,
installer mutations and provider tasks are never replayed by this policy.

The repository-wide acceptance guard and its tests live under
`scripts/maintainability/ownership/`. Run `make verify-acceptance-ownership`
to check the inventory and exercise the guard.
Unrelated release, toolchain, static-analysis and skill checks also keep their
existing owners. Follow [module organization](../agents/_data/maintainability-contract.md#module-organization)
when moving a complete capability and its tests; flat files alone do not justify
a new package.

## Provider changes

Use the [adapter contract](../agents/_data/adapter-contract.md) and
[add-an-adapter skill](../skills/add-an-adapter/SKILL.md). Provider preparation
and evidence interpretation belong to the adapter; launch, capture, lifecycle
and publication belong to the core. Native help/model inspection uses the
shared execution owner, not hidden commands in pure preparation callbacks.

The [product boundary](../agents/_data/product-boundary.md) owns provider/user
and Delegate responsibilities. The packaged
[model contract](../skills/agent-integration/references/command-reference.md#choosing-models-and-effort)
owns discovery semantics; saved predicates interpret historical task evidence.

A provider can register `Display`, which picks the converter for a saved request.
The converter gets one captured line and must need no other: a watch can resume
inside any line. Keep it in `internal/provider/X/display`, test it with sanitized
output of the real CLI, and change its `Revision` whenever the same line would give
different records, because saved cursors depend on it.

Use meaningful envelope/error/identity/replay regressions. For actual provider
behavior use the relevant existing live scenario with a disposable workspace
and existing credentials, not a full paid matrix for an unchanged runtime.
Do not modify global provider settings or credentials for a pass.

## Independent startup component proof

The `acceptance-independent-startup` target retains native lifetime, host, peer
identity, shutdown-lease, infrastructure and recovery controls. Copied-image
custody, root editor/census and executable-byte-pin upgrade probes are retired.
Do not invoke the historical staging probes as replacement proof.

The standalone target installs the pinned supervisor pair, then invokes
`acceptance-independent-startup-prepared`. CI prepares that pair in its
authenticated installer step and invokes the prepared target in the token-free
proof step. The prepared target retains the tool-version guard and every native
check, without repeating the download.

Those checks cover native lifetime, peer identity, shutdown-lease and resident
infrastructure/recovery cases on Linux and macOS with the cooperative backend.
This is component evidence, not full
product acceptance or PR readiness. The separate nested-survival gate exercises
its three topologies on each selected backend. Required host/backend claims need
their actual results; cross-builds do not fill a missing native cell. Windows
remains a future, unverified host.

Assert the production-selected backend and never force fallback. An abrupt owned
fixture exit models owner loss, not external signal handling. Different-UID
native rejection remains unverified without a second user.

## Native and CLI scenarios

The [native-check guidance](../agents/_data/maintainability-contract.md#native-platform-checks)
defines what actual supported-host execution establishes. A fixture is not a
real account; a cross-build or a different kernel is not native runtime proof.

| Target | Purpose |
| --- | --- |
| `make acceptance-supervisor` | Finite hermetic cases and an owned native Pueue lifecycle using source-built fixture commands. |
| `make acceptance-inspection` | Source-built inspection fixtures against a selected installed Pueue pair. |
| `make acceptance-private-cli` | Current CLI/private-supervisor bootstrap, dispatch/status/collect and 200-running-task capacity with finite provider fixtures. |
| `make acceptance-private-cli-default-stop` | User, wall-budget and opt-in output-silence stops through the real guardian. |
| `make acceptance-scheduler` | Native ticks and stop isolation with finite fixtures. The driver defaults to `--hosting managed-host` for foreground `scheduler serve`, without an OS service manager. Optional `--hosting service` retains the legacy `scheduler run` service path. |
| `make acceptance-scheduler-upgrade` | Verified v0.4.2/schema-v1 and v0.5.1/schema-v2 release archives upgraded to the current source candidate. Checks explicit migration, saved state and task evidence, future ticks, pause/resume, host restart and duplicate prevention with finite provider fixtures. |
| `make acceptance-supervisor-handoff` | Inspection handoff while existing external work continues. |
| `make acceptance-supervisor-upgrade-recovery` | Private-supervisor upgrade recovery, including removal of the old install while a task and daemon remain live. |
| `make acceptance-upgrade-chain` | Verified release v0.7.0 → two distinct candidate installations on one temp root. Preserves historical journals, upgrade operations and paused schedules; macOS also exercises human-confirmed cooperative inspection maintenance. Checks a future task and exact resource teardown. |
| `make acceptance-workspaces` | Managed workspace lifecycle, lineage and checkpoint fixtures. |
| `make acceptance-native-lifetime` | Selected native lifetime backend behavior. |
| `make acceptance-nested-survival` | Running and queued worker survival across leader budget expiry, with shared-warm, separate-warm and separate-cold private supervisors. |

Choose affected scenarios; CI's actual configured checks are visible in its
workflow. The private capacity scenario proves concurrent live owner leases and
scopes, not merely queue depth. Its four dispatch callers are a load-generator
setting, not a product limit or a 200-call burst guarantee.

For a focused Team admission check, use the existing private CLI driver:

```sh
python3 -m scripts.acceptance.private_cli.cli \
  --source-root "$PWD" --pueue "$PWD/bin/test-supervisor/pueue" \
  --pueued "$PWD/bin/test-supervisor/pueued" \
  --output "$PWD/bin/team-admission-receipt.json" \
  --scenario teams --parallel-tasks 1 --dispatch-workers 1 --runtime-only
```

Choose a new output path for each invocation. This scenario owns an isolated
catalog, registers a project Team, and checks real Member admission, saved
defaults, workspace create/edit/command artifacts and native closure. Its Pi
provider is a finite fixture; it does not prove a native model discovers Teams.
The separate skill-routing cases capture that lead behavior, with only the
fixture backend's catalog isolated from the lead's normal authentication.

For native lead discovery, select the two `teams-composite-*` cases in
`scripts.acceptance.skill_routing.cli`. They ask for ordinary coding/testing/review
or research/planning work, without prescribing delegation. Inspect actual
candidate loading and passive catalog calls before judging the allocation;
retaining work locally is valid. The five role-specific cases separately cover
requests to assign work. A routing attempt does not prove provider execution.

`--prepared-context --routing-context` selects candidate skills only for that
test invocation, keeps native authentication and writes no global configuration.
Claude loads the candidate plugin; Codex requires a profile without conflicting
installed integration plugins, then compares its native visible skill list before
and after selecting the candidate. Unrelated skill changes or a conflicting plugin
block with `prepared_skill_config_replaced`; prepare a dedicated native context
instead of bypassing that check. These controls test the candidate
guidance, not ordinary installation or hook trust. Native helpers and leads use
an owned scratch directory, removed through the existing finalizer.
Prepared Codex checks also disable login shells and shell snapshots and use an
empty owned zsh startup directory to preserve the fixture CLI on `PATH`.
This controls shell startup only for the fixture; it does not prove default-shell
compatibility or change user shell files.
The composite cases require both scoped discovery calls through the owned CLI
shim; calls to another installation cannot satisfy the check.

The nested-survival fixture runs each topology in a fresh owned root and stops
on the first non-passing case. It uses three-minute leaders and ten-minute
workers; queued admission does not start the worker's execution deadline.
`DELEGATE_NESTED_EXPECTED_BACKEND=process-group` is the default expectation.
Use `DELEGATE_NESTED_EXPECTED_BACKEND=cgroup-v2` on a native exact-capable Linux
host. This asserts the observed backend; it never forces a fallback or changes
host setup. Run the driver outside every managed Delegate task. CI checks
native Linux and macOS cooperative cases separately; neither proves exact
cgroup behavior. Missing native coverage remains unverified.

The fixture records cold-start provenance, daemon continuity before recovery,
a fresh reply from the same running worker after leader termination, queued
launch and independent deadline, ordinary descendant containment, and native
closure before shutdown. Failed setup, survival or cleanup remains non-passing;
retained roots and captures are diagnostic evidence. The separate-cold case
requires automatic startup from the leader's context; prestarting that case's
supervisor would bypass the behavior under test.

Verify the user-started scheduler host natively on Linux and macOS.
`scripts/acceptance/private_cli/scheduler/cli.py` accepts
`--hosting managed-host|service` and defaults to `managed-host`, which needs no
systemd user manager or launchd. Choose `--hosting service` explicitly for the
optional legacy service cases. Keep results from those modes separate; the flag's
presence and finite-fixture coverage do not establish real-provider or recovery
verification.

Use `--scenario fresh-default --hosting managed-host` for the fixture-only
native default-root check. It starts plain `scheduler serve` on absent storage
in an owned, isolated native configuration context, checks readiness with zero
definitions, then uses ordinary no-root commands from different working
directories and observes one finite fixture occurrence. It makes no AI calls
and requires `managed-host`. In that hosting mode, `--scenario all` runs
`successive`, `overlap-stop` and `fresh-default`; service mode's `all` runs only
the first two.

With the source checkout and fixture supervisors available, run from the
repository root using an absent output directory (change the example output
name for later runs):

```sh
python3 scripts/acceptance/private_cli/scheduler/cli.py \
  --scenario fresh-default --hosting managed-host \
  --source-root "$PWD" \
  --pueue "$PWD/bin/test-supervisor/pueue" \
  --pueued "$PWD/bin/test-supervisor/pueued" \
  --output "$PWD/.local/archive/scheduler-fresh-default-results"
```

Use `python3 scripts/acceptance/private_cli/scheduler/cli.py --help` for the current driver's
scenario, source-root and supervisor-path options.

`make acceptance-upgrade-chain` uses its own temporary root and the same installed
Pueue inputs. It seeds seven sanitized compatibility journals and removes old
installation paths. The macOS case records a real worker's identity and Wait,
then grants only synthetic human maintenance permission. Its future task uses
taskdir's canonical per-task closure; root disposal still requires all actual
resources to close and the fixture owner to retire its synthetic records after
both upgrades. Failed or uncertain runs retain their evidence.

`make acceptance-scheduler-upgrade` downloads pinned official v0.4.2 and
v0.5.1 archives and builds the current checkout as the upgrade candidate.
It runs both release-to-candidate paths with real minute ticks and the finite
provider fixture; it makes no AI requests. It checks passive doctor observations
before and after migration, plus saved hook, quota policy and result state.
The v0.4.2 case migrates schema 1
to 2; the v0.5.1 case preserves the existing schema 2. Each case requires its
completed scenario and cleanup receipt before the command succeeds. Linux and
macOS CI retain these receipts under `scheduler-upgrade-*` artifacts.
The historical archives supply `delegate` and `delegate-run`; both generations
use the pinned test Pueue pair. Old tasks close before the swap, leaving an
unobserved scheduler reservation for the candidate to reconcile. Coverage
excludes live-task handoff and supervisor version changes.

For scheduler hosting changes, run the actual candidate CLI/runner on Linux and
macOS with a user-started `scheduler serve` in an independent terminal or tmux
pane. Verify
child failure followed by owned Wait, backoff, restart and a later scheduled
provider result; stop and terminal signals must fence/join host and child without
respawn while independent tasks retain their lifetimes. During joined stop,
check authenticated status/stop remain responsive while the owned child or a
predecessor holds execution ownership. Completed stop needs the owner-written
closure witness and exact host absence; killing the host before the witness
must not manufacture completion. Preserve authenticated acceptance when later
readback fails. Also check no-host
create/resume preserves its saved ID and start guidance, status stays passive,
explicit task-scope markers and native Linux Delegate cgroup positives refuse
serve, and host loss requires explicit user restart. The guard does not detect
all ancestors or reconstruct guardian ownership; negative marker observations
cannot establish independent placement. Verify the before-Ready callback checks
all current saved definitions and an incompatible definition produces degraded
state with automatic child restart stopped for that fault. After saving,
transport-only unreachability must remain pending exit `3` without a top-level
error; an owner-derived permanent `scheduler.fault: true` must yield exit `1`
and retain `schedule.saved: true`. Check a raw `scheduler run` after an older
managed host stopped: status must report its current `foreground` generation,
and public stop must leave it running with `stop_accepted: false` and
`next_action: stop_foreground_runtime`. End that owned invocation in its original
pane with Ctrl-C. These scenarios require actual integrated native results.
Prototype results, simulated clocks and cross-builds do not pass these checks.
Native suspend/resume remains unverified until actually exercised. The hosting
and [upgrade procedure](cli-reference.md#scheduler-upgrades) own operator guidance;
agents must not launch the persistent host inside a bounded task.

Use the [shared workspace boundary](../agents/_data/maintainability-contract.md#managed-workspace-changes)
and [workspace guide](../skills/agent-integration/references/workspaces.md).
The application owns lifecycle; the Lead owns landing changes. Checkpoint
pending/busy classifications use workspaces.PendingError over the whole error,
not a marker match that hides a joined fault.

For Teams changes, [the guide](teams.md) owns user behavior and
[the architecture](architecture.md#optional-team-selection) names catalog,
project-identity and immutable-task owners. Exercise the real SQLite catalog,
CLI stdin/JSON boundaries and saved direct/scheduled task consumers. Keep
no-Team controls, worktree/clone scope controls, revision/tombstone checks and
same-ID/continuation cases alongside new-ID latest-default cases. Validate the
[scheduler stop–update–restart path](cli-reference.md#scheduler-upgrades);
mixed-version readers are not a compatibility target. Fixture checks do not
establish native model availability or live agent routing.

Live profile targets include `make acceptance-agy`, `make acceptance-codex`,
`make acceptance-codex-review`, `make acceptance-claude`, `make acceptance-pi`
and `make acceptance-opencode`. `make acceptance-native` is the explicit full
aggregate, not a prerequisite for every change. CCR_LIVE_MODEL and
OPENCODE_LIVE_MODEL must name configured tool-capable routes for their aggregate
cases. AGY_LIVE_MODEL is optional; absent means the provider's native default.
Explicit model IDs pass unchanged. A resolved executable does not prove auth.

Managed native runs need both cleanup observers. Per-provider Make targets and
the aggregate build them; before calling `run.sh` or the Python driver directly,
run `make nested-survival-fixture task-inventory-fixture`. A missing or
nonexecutable observer blocks before disposable state or a private supervisor
is created. Availability does not prove protocol compatibility or task closure;
cleanup rechecks the observers and their actual results.

Live drivers report pass, failure or blocked prerequisites separately. An
aggregate with unavailable profiles is not proof they authenticated. Preserve
task outcomes, real cleanup and diagnostics; no development-proof branch,
registration or proof upload is needed. Keep raw private output off public CI.

Select provider compatibility probes through the existing driver. Each run
needs a new absolute output directory and the candidate CLI/runner pair:

```sh
python3 scripts/acceptance/native/cli.py --provider codex:exec \
  --scenario permissions --permission workspace-write \
  --delegate "$PWD/bin/delegate" --runner "$PWD/bin/delegate-run" \
  --output "$HOME/delegate-permission-write-proof"
```

| Selection | Observable evidence and limits |
| --- | --- |
| Every interactive scenario for Claude print | The command passes no `--interactive` flag, and the saved request must still be interactive: this proves the provider's default. `mode-switch` passes the flag explicitly. |
| `permissions`, with either permission mode | Claude print or Codex exec fresh/exact-resume chain. Claude read-only verifies native Plan mode, canonical cwd, an actual marker `Read` completion and an unchanged workspace; its receipt explicitly records `denial_verified: false` and `enforcement: unverified`. Other permission probes require an actual native command attempt plus a denial and file absence, or exact written bytes and working directory. A skipped probe or prose refusal is not permission-enforcement proof. |
| `interactive`, with either permission mode for Codex | The same permission chain through app-server. Claude's existing read-only clarification case remains separate. |
| `mode-switch`, with every permission mode for Codex exec, or read-only and workspace-write for Claude print, CCR print, OpenCode, Pi and Antigravity | One conversation runs ordinary, interactive, inherited and ordinary turns through `continue`. Every turn keeps the exact native session and parent link, names its mode in the response and the saved request, and leaves the workspace unchanged. Later turns must return a random word that only the first brief contained. |
| `guidance --permission read-only` for Codex exec | One interactive task is guided while its command runs and one while its final text streams. The message must be accepted inside that moment, returned once by Codex under its Delegate ID, and only then acknowledged. Every final answer Codex completed must be in the result: one byte-exact, several in order. Guidance that arrives too late, or text before it that Codex did not mark as an answer or progress, makes a blocked run, not a pass. Whether the model obeyed the guidance is not tested. |
| `guidance --permission workspace-write` for Claude print or CCR print, or `--permission read-only` for Claude print | One task asks a question; a second answer must be refused and name the first. The task receives guidance beside an open question, during a running command and during its final text. A live `attach` decides when each message is sent. The provider's own output must report each message as read, Delegate must acknowledge it, and the result must hold the original answer and the guidance answer. Whether the model did what a message asked is recorded as `followed`, not required. |
| `guidance --permission workspace-write` for Pi | One interactive task is guided while a tool runs and one while Pi writes its answer. Pi must accept the message inside that moment, and the delivery must end `acknowledged`. The final answer must be a random word that only the guidance named; guidance during the answer must add it as a second answer. Guidance that arrives too late makes a blocked run, not a pass. `make acceptance-pi-guidance` runs it. |
| `guidance --permission workspace-write` for Antigravity | One interactive task is guided while a command runs and one while its final text streams. Antigravity must take the message inside that moment and answer it last, and the delivery must end `acknowledged`. The last answer must hold only a random word that the guidance named; guidance during the text must keep that text as an earlier answer. Guidance that arrives too late makes a blocked run, not a pass. |
| `answered-question`, `declined-question` or `unanswered-question`, each with `--permission workspace-write`, for Antigravity, or `unanswered-question` with either permission mode for Claude print | One interactive task each, checked against Antigravity's own stream or Claude's question request: the value of the chosen option reaches the model; after a refusal the task goes on and completes; a question nobody answers ends at a one-minute budget and is listed as unanswered. A model that never asks is a blocked run, not a pass. |
| `guidance-agent --permission workspace-write` for Claude print or CCR print | The same checks for guidance sent while a background agent works. The result must hold the original, guidance and background answers in that order. |
| `planning --permission read-only` | Claude/Codex exact-session follow-up retains an independently recorded checkpoint without restating it. Required values are exact; bounded extra JSON fields remain opaque and must also survive the follow-up. JSON booleans are distinct from numbers; numbers compare by exact value and object key order is irrelevant. This is a continuity check, not a model-quality or large-context benchmark. |
| `cancel-output --permission workspace-write` or `cancel-question --permission read-only`, plus `--cancel-budget finite\|unlimited` | An explicit live user stop, immutable task budget, rejected/no-success publication and canonical local scope closure. The question case requires an actual pending clarification. Captured-prefix retention is separate from unfinished tool-output retention, which remains unverified. |
| `unshown-question --permission read-only` for OpenCode | One task must call the native question tool, still return the exact marker answer, and carry one `question_unshown` diagnostic that locates a failed question call. The check finds that call by its title and status, not by OpenCode's message, so it fails if the message changes. It also fails if a rule denies the question or the call has invalid input. A model that never asks, or asks more than once, is a blocked run, not a pass. |
| `guided-tool`, `guided-answer`, `answered-question`, `declined-question` or `unanswered-question`, each with `--permission workspace-write`, for OpenCode | One interactive task each, checked against OpenCode's own stream. In order: guidance during a command changes the answer; guidance while OpenCode writes keeps every answer whole and in order; an answer reaches the model; a refusal ends the task with a diagnostic at the question; a question nobody answers ends at a one-minute budget and is listed as unanswered. Every message must end as `sent`. A model that never asks, a turn that ends or finishes its command before it takes the guidance, or a `guided-answer` run whose guidance interrupts no text, or that gives one answer, is a blocked run, not a pass. |
| `mcp` for Claude/Codex, or `mcp-interactive` for Codex | Root-native named tool calls/completions plus an invocation-owned local server's independent handshake, per-turn probes and side effects. A shell replica cannot supply native MCP proof. Select `--mcp-era legacy\|modern` and `--mcp-behavior normal\|initialize-failure\|disconnect-once`. Cross-chat connection sharing and remote-job cancellation are not proved. |
| `hooks-interactive --permission workspace-write` for Codex | Explicit `--hook-kind command\|mcp --hook-phase pre\|post --hook-result pass\|fail`. A failed-hook run also needs `--hook-control` pointing to a matching published, closed pass. Pre-block and post-block have different expected side effects. |

The legacy fixture rejects modern discovery without closing the connection,
then requires legacy initialization before tool work. The disconnect fixture
cuts its first valid tool request before its effect. For a fresh writable MCP
case, the brief requests the write first and waits for its result before probes.
Recovery requires two successful native probes on instances started after the
one-time fault claim, matched by fixture observations. A failed native write
must have no fixture effect or retry; the receipt records `failed-before-effect`,
not mutation success. A completed write still requires its exact independent
effect. Continuation preserves that outcome and must not repeat the write.

These are contributor selections, not new public task options or provider
version gates. Their fixture checks do not prove compatibility with an installed
provider. Use normal native authentication. The driver's direct configuration
writes stay in its owned project; it does not manufacture trusted hook hashes
or bypass enterprise policy. Native providers and operators own any trust
records they create, and the driver does not audit or remove those records.
Missing activation is blocked. Codex exec JSONL omits hook
lifecycle, so `--scenario hooks` blocks before dispatch; use app-server for
structured hook evidence. Codex exec also blocks `initialize-failure` before
dispatch because its JSONL projection omits per-server startup status. Claude
and app-server initialization-failure checks need matching native failure
evidence; fixture journal entries alone are insufficient. Keep unavailable enterprise/OAuth, policy-refresh,
cross-chat sharing and native concurrent-worktree checks explicitly unverified.

A stopped task can collect with exit `1`, structured `task_interrupted` /
`stop_and_report`, no outcome and no resumable continuation. The cancellation
case validates that response separately from its matching durable stop and
canonical scope closure; an unrelated operational error cannot satisfy it.

Codex exec MCP, app-server MCP and app-server hook cases need a native approval
point for their newly generated project and handlers. Add
`--native-preparation-wait 300` (integer seconds, 1–900). After workspace
initialization, read `native-preparation.json` in the output directory. In the
same native profile, open the installed Codex TUI at the listed canonical
workspace and complete its normal project/startup hook review. Send no model
turn. Close the TUI and its fixture connections, then write the exact listed
nonce to `ready_path`, with at most one final newline, before the wait expires.
The driver never writes that readiness file. Without a wait, these cases block
before private-supervisor startup or paid admission.

Readiness permits the test to proceed; it proves neither native approval nor
compatibility. Closed preparation-only server observations are excluded from
fresh and resumed proof. Preparation tool activity, changed workspace/config
inputs or uncertain preparation closure blocks the run and retains its sources.
Preparation verifies fixture I/O closure through mandatory stamped journal locks,
held across all fixture writes; active writers block even with an EOF event.
Closed journals need no final EOF. Missing lease stamps, unsafe files or changed
evidence block preparation; old unstamped journals remain readable as diagnostics.
This lease proves neither provider process closure nor shared-daemon shutdown.
Hook failure cases still need their matching closed pass and their own preparation point.

The managed `lineage` workspace case observes a clean checkpoint, then creates
an unpushed commit and later edits before exact continuation and release.
It checks fresh content capture and retained bytes. It does not establish
atomic protection from uncontrolled writes racing destructive cleanup or a
complete backup of commit history.

The CCR foreground fixture uses real Delegate/CCR/Claude binaries against a
local HTTP fixture, without account credentials or paid requests. CI installs
the reviewed Claude Code version from `tools/ccr-provider/package-lock.json` in
a temporary directory and verifies its version before running the fixture.
This CI pin does not control users’ provider installations.

Run it locally with your installed provider:

```sh
PATH="$PWD/bin:$PWD/bin/test-supervisor:$PATH" python3 scripts/acceptance/provider_drivers/ccr/fixture.py
```

It covers overlapping sessions, writes, stops, continuation, aliases and replay.
This proves the fixture integration, not an upstream account's availability.

### Recorded resource-policy exceptions

CPU and memory admission checks remain enabled by default. These existing
macOS CI selections isolate positive lifecycle proof from uncontrolled runner
CPU load; none establishes default CPU admission or the historical cause of a
CPU refusal. Linux and the platform gates retain default-on coverage. Memory
stays enabled, and injected negative/refusal assertions remain unchanged.

| Selection and owner | Recorded evidence and scope | Removal condition |
| --- | --- | --- |
| CCR foreground job: `--cpu-guard=false` | A bounded `admission-policy.json` is written before setup and retained by CI, including failed runs; success, refusal and failure receipts derive the same `admission_guards` and positive-only scope; includes the refusal control's warm-up in both modes | Controlled runner CPU isolation |
| Nested-survival job: `DELEGATE_NESTED_CPU_GUARD=false` | Before admission, `admission_guards` records the positive-only policy, unproven host-load source and descendant closure; covers all three topologies and warm-up, while the synthetic refused leader keeps default CPU arguments | Controlled host CPU and proven fixture-descendant closure |
| Distribution-install job: `--bootstrap-cpu-guard=false` | All three macOS channels record `admission_guards` before bootstrap, including the unproven load source and installer-descendant closure | Controlled host CPU and proven installer-descendant closure |

The nested Make target passes its selected boolean explicitly to both nested
workers. Local nested and bootstrap runs keep CPU-on by default. Failed or
uncertain attempts retain their evidence; none of these selections authorizes
a retry or closure claim. See the recorded scope before interpreting a pass.

After a completed host-CPU refusal, the nested receipt includes one bounded,
failure-only `ps` projection:
allowlisted role hints, counts and up to eight native historical CPU percentages.
These hints cannot identify owned processes or establish causality, and the
post-refusal snapshot does not match the admission sampling intervals. Capture
faults remain secondary to the original refusal and sequential cleanup. A
`closure_unproven: true` flag records unverified closure of the diagnostic `ps`
process; the failed run retains its owned root and evidence, and must not be
reported as fully cleaned up.

The separate refused-admission control first completes a real warm task, then
captures one finite synthetic resource refusal through the shared task ledger:

```sh
make nested-survival-fixture task-inventory-fixture
PATH="$PWD/bin:$PWD/bin/test-supervisor:$PATH" python3 scripts/acceptance/provider_drivers/ccr/fixture.py --refusal-cleanup
```

Its separate gate preserves the original `unknown`/`stop_and_report` response.
Cleanup seals new admissions, joins owned controls, validates canonical task and
inspection closure, and uses the original directory identities plus native
store inventory and absence observations. Unproven closure retains resources
and fails the gate. This control tests cleanup after a refusal; its synthetic
CPU samples do not measure host pressure or establish the historical CPU cause.

## Agent integration and skill selection

Follow the canonical [module organization guidance](../agents/_data/maintainability-contract.md#module-organization)
when changing filename families or facade consumers. Candidate-installation
tests live under `scripts/release_tests/candidate_install`; `make test-evidence-tools`
selects them without expanding the native-harness suite. Full Python discovery
still covers both test families.

The [agent-integration skill](../skills/agent-integration/SKILL.md) owns external
delegation guidance. The [delegate-upgrade skill](../skills/delegate-upgrade/SKILL.md)
owns the agent upgrade procedure. Claude/Codex plugins and guided installation
package both skills and a bootstrap hook; they do not install provider CLIs or rewrite authentication. Keep the
canonical and plugin skill trees synchronized. Use `make plugin-package-check`
when either distribution changes.

Upgrade skill cases use the existing driver's `--suite upgrade` selection.
Every action-capable selection or behavior run must first prove native sandbox
containment, including network/outside IPC and outside-write refusal. PATH shims
alone are not containment. The upgrade suite supports contained Codex sessions;
a missing native proof blocks the run before the actor starts. Scripted fixture
receipts establish decisions, while the same-root A→B→C acceptance establishes
native installation behavior. Do not use ordinary unrestricted routing mode for
upgrade prompts or treat fixture routing as a real installation pass.
Use a fresh output directory for the contained upgrade suite:

```sh
python3 scripts/acceptance/skill_routing/cli.py --harness codex \
  --suite upgrade --split development --output "$HOME/delegate-upgrade-routing-output"
```

The unrestricted example below applies only to ordinary delegation cases.

For affected routing changes, build/use the actual CLI and run focused cases
through scripts/acceptance/skill_routing/cli.py. It uses fresh sessions and natural
requests without naming Delegate or preloading the skill. Normal competing
integrations stay enabled, so a bypass can execute paid work. Only run against
a trusted authorized test profile. Fixture routing and real Delegate execution
are different modes and claims.

Use an explicit new private output path and preserve the selected options:

```sh
python3 scripts/acceptance/skill_routing/cli.py --harness claude \
  --split development --output "$HOME/delegation-routing-output"
```

The driver also supports Codex/Hermes initiators, explicit model/case selection
and an explicit CLI path. Hermes needs the identical candidate installed in its
global skill directory; missing setup is blocked. Claude/Codex candidate skills
use disposable workspaces; user settings stay unchanged. A competing higher
precedence personal skill can block discovery and must not be silently removed.

For a genuine Claude invocation-start plugin fetch, add `--plugin-first-fetch`,
`--plugin-startup-profile /absolute/operator-prepared-profile` and
`--plugin-startup-state loaded|not-loaded|either`. Use an existing dedicated,
authenticated profile, never the default `~/.claude`, with no externally installed,
synced, session or skills-directory plugins. Native `@builtin` plugins are allowed
and their IDs are recorded: Claude reserves that namespace for
[built-in plugins](https://code.claude.com/docs/en/plugins/marketplace-reference#reserved-names).
The public native inventory must establish this baseline before the URL server
or model starts; external, malformed or ambiguous entries block without changing
the profile. Replay revalidates the same raw inventory and its derived built-in IDs.
Built-ins remain part of the tested context and can influence routing; they cannot
supply the candidate archive's origin, exact skill bytes or startup hook evidence.
Ordinary routing runs keep their existing competing integrations. The driver serves owned
plugin source over loopback and selects native `--plugin-url`; the existing
local `--plugin-dir` path is not a first-fetch test. A completed body delivery
does not prove loading. A fresh data-only archive marker binds the native
loaded path to this fetch; manifest, skill, hooks and plugin identity stay
unchanged. A loaded result requires that origin, the exact skill bytes and a
successful SessionStart hook. An actual full skill read is required where the
routing case requests it; negative cases can establish plugin readiness without
claiming a skill read or application. A not-loaded observation
remains blocked/not ready, with its cause unverified; no automatic second start
is attempted. This checks invocation-start URL fetching, not marketplace
cold-start behavior or a later native start.

During supervised execution, first-fetch samples actual native marker/skill files
under the attempt's fresh temporary directory. Two stable observations retain
their bytes; after execution, the driver checks them against the final native
identity, transcript, fetch and hook evidence before publishing a snapshot.
Observation alone is not success. Summaries revalidate the retained data without
requiring the native cache. A missed or unstable observation window remains
explicitly blocked; invalid provenance is reported separately.

Review complete transcripts for actual skill loading, Delegate invocation,
preserved destination/options and direct provider/plugin/API bypasses. Native
same-harness alternatives are permitted where the case allows; separate CLI
sessions use Delegate. Negative local cases must avoid unwanted delegation.
Text promising Delegate is insufficient. Review results are recorded by the
existing routing driver, not a contributor ledger: its judgment.json binds
status, receipt_sha256 and transcript evidence. Summarize with the same options:

```sh
python3 scripts/acceptance/skill_routing/cli.py --harness claude \
  --split development --output "$HOME/delegation-routing-output" --summarize
```

Exit 2 is unreviewed/blocked/incomplete, not success. Preserve failed attempts;
do not rerun until failures disappear or claim a selected case proves all
models/plugins. Holdout prompts cease to be unseen once used for tuning.
No full routing matrix is required when the integration surface is unchanged.
The driver's owned private supervisor/roots must close before cleanup; their
queue state never replaces task guardian evidence or authorizes shared-parent
deletion. SSH/tmux launch PATH and auth can differ from an interactive shell.

## Release publication

Full main CI runs build/package once and test installation of those files. After
a content-only main push, run main CI manually with `build_candidate=true` for
full build/install checks before publishing that exact commit. A light content
run supplies no distribution artifact or native-runtime proof.
The main-only Release workflow publishes its selected immutable distribution
artifact by artifact_id; it does not rebuild, repack or regenerate the npm
package or formula. Keep the source package version aligned with the release.
Allowing the package job on main is not direct development or automatic publish.

PR distribution jobs build and install the PR head commit, rather than GitHub's
temporary merge commit. They run for same-repository PRs; fork PRs retain the
ordinary gates. Main builds always run the distribution install checks before
their artifacts can be published.

Distribution-install resource selections and their evidence/removal conditions
are listed under [recorded resource-policy exceptions](#recorded-resource-policy-exceptions).
The installed-bootstrap proof covers that stated policy; the publisher does not
retry failed or uncertain attempts.

Publication validates the trusted workflow/run/source, successful build/install
chain, artifact digest/expiry/archive contents and version before mutation.
Reruns use full job history so unchanged successful jobs can be reused, while
a superseded or unproven artifact refuses. Existing matching delivery steps
are skipped on explicit retry; conflicting bytes refuse. Existing resume mode
keeps its restricted destination behavior. No first-attempt rule, freeze,
readiness status, evidence branch or local dispatch receipt is required.

After npm acknowledges a successful publish, the publisher admits read-only
confirmation rounds for up to ten minutes, with a ten-second pause between
rounds. Each admitted round keeps the normal 60-second timeout for each of its
three possible reads and may finish after that window. The last round can add up to three
minutes of read execution, plus process cleanup and scheduling overhead; this
is not a strict total wall-time limit. If the next polling slot would reach the
window end, confirmation stops without another pause or round. Exact package
identity and `latest` must both be confirmed before Homebrew delivery proceeds.
Read errors and identity conflicts stop immediately. Unconfirmed visibility
keeps the successful publish evidence and reports pending; use the supported
explicit resume once visibility settles. Confirmation never republishes or
retags a package, and a failed or unknown publish is never retried automatically.

Normal development does not publish. Before merge, real build/install checks
and publisher tests with fake clients/real archives validate the path without
publishing. A real hosted publication is verified only when an authorized
release runs. Missing or expired artifacts need an explicit new build/test
cycle; the publisher never starts it silently.

Before removing a retired required status from branch protection, obtain that
settings authorization and preserve all other checks. Do not post a fake
Development readiness success or use an unapproved admin bypass.

## Repository skills

Each skills/name/SKILL.md uses this deliberately small frontmatter:

```text
---
name: lower-case-hyphenated-name
description: one non-empty single-line description
---
```

Only name/description are allowed, once each. Name matches the directory,
uses lowercase letters/digits/single hyphens and is at most 64 characters.
Unquoted values begin with an ASCII letter; quote YAML-like scalars or a colon
followed by whitespace. Explain the trigger, work and useful result without
a mandatory body-heading template.

Use relative inline repository links; angle brackets support paths with spaces.
Balanced parentheses are allowed; reference links and link titles are not.
External URLs are useful sources, not substitutes for relevant owning rules.
Authority links target the section the skill actually needs, not every contract.

The verifier recognizes one-target make commands in inline code or command
lines. Targets must exist; compound commands/options in those references are
unsupported. A future command is explicitly marked planned on the same line.
Do not leave unfinished scaffolding. `make verify-skills` checks metadata,
links, commands and optional evaluation structure; it does not run a model. It also
refuses a file of the published `agent-integration` skill above 64 KiB, because the
install check cannot read a larger one. Move situational text to another reference.

An optional skills/name/evals/cases.json declares schema_version 1, the skill
name and nonempty cases. Each case/control has an ID, visible prompt/inputs
and hidden expected actions/artifacts plus rationale. IDs are unique and never
leak into visible text. Inputs are synthetic. Both sides get the same bounded
assignment and differ only in the fact/constraint being tested. Grade behavior,
not keywords; a hypothetical exercise is not runtime evidence or merge approval.
`scripts/maintainability/skills/cases.py` owns the format and closed vocabulary.
Paid model evaluations require their own authorization; no new evaluation
framework or contributor receipt format is introduced.

## Documentation changes

Follow the [documentation completion rule](../AGENTS.md#documentation-completion)
after implementation and behavioral verification, before final integrated review
and opening or completing the PR. Use [docs-updater](../skills/docs-updater/SKILL.md)
for the source audit, packaged-reference synchronization and diagram procedure.
The PR checklist records affected documentation/diagram changes or specific
no-change reasons, actual checks and any visual-verification limits.

Keep product documentation in README/docs and local plans/private diagnostics
under ignored .local/archive. Describe implemented behavior and actual checks;
mark future or unavailable behavior honestly. Run `make check-docs` for the final
documentation pass. Changed diagrams need repository-backed Archify validation
and visual inspection of the page and full light/dark SVG/PNG exports, followed
by updated checksums. Link/checksum checks alone do not establish freshness or
visual quality. Do not regenerate unrelated diagrams or rerun runtime/provider
scenarios solely for prose.

### Remote SSH acceptance

`make acceptance-remote` builds a candidate CLI/runner from this checkout and
executes them in place through an isolated Docker SSH daemon. It exercises the
production Pi adapter with a finite protocol fixture, default SSH configuration
with a scoped Apple crypto include, input/output transfer, bounded live/sealed
logs, organized usage and explicit retirement, disconnection, cancellation and
expiry. It verifies owned task closure before
container cleanup. Docker and access to distro packages for the owned test image
are required. The driver reports remaining resources on cleanup failure.

The full-change `Remote SSH acceptance (ubuntu-24.04)` CI job installs the pinned
Go tools and supervisor, then runs `make acceptance-remote-prepared`. That
installer-free target retains the normal toolchain guard. Download tokens are
confined to installer steps; the proof runs without them. CI uploads only the
bounded receipt and control evidence, excluding fixture keys and raw log bytes.

This is container SSH/lifecycle evidence. It does not establish native macOS,
logind logout-policy behavior, or a real provider account. Those require prepared
native hosts and their own recorded acceptance results.
