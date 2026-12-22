#!/usr/bin/env bash
# Black-box regression for check composition, tool installation, and build stages.
# It runs the current Makefile with GNU Make in a disposable layout where
# recording stubs replace compilers, validators, and gate scripts, so no real
# build, provider, network, or recursive tooling regression runs.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

TMP_HARNESS="$(mktemp -d)"
trap 'rm -rf "${TMP_HARNESS}"' EXIT

LAYOUT="${TMP_HARNESS}/repo"
STUB_PATH="${TMP_HARNESS}/stub-path"
RECORD="${TMP_HARNESS}/record.log"
GUARDS="${TMP_HARNESS}/guards.log"
PACKAGES="${TMP_HARNESS}/packages.log"
mkdir -p "${LAYOUT}/scripts/tooling" "${LAYOUT}/scripts/plugin_tests" "${LAYOUT}/scripts/installer_tests" "${LAYOUT}/bin" "${LAYOUT}/diagrams" "${STUB_PATH}"
cp "${REPO_ROOT}/Makefile" "${LAYOUT}/Makefile"

# write_stub PATH BODY writes an executable Bash stub that appends to RECORD.
write_stub() {
    printf '#!/usr/bin/env bash\nset -euo pipefail\n%s\n' "$2" > "$1"
    chmod +x "$1"
}

# The compiler stub records each build's target platform and output path and
# creates the output; STUB_FAIL_BUILD makes the first build fail after recording.
write_stub "${STUB_PATH}/go" "
if [[ \"\$*\" == 'list -race ./internal/app' ]]; then
    echo \"go \$*\" >> '${RECORD}'
    echo github.com/hishamkaram/delegation-layer/internal/app
    exit 0
fi
if [[ \"\$*\" == 'list -race ./...' ]]; then
    echo \"go \$*\" >> '${RECORD}'
    if [[ \"\${STUB_OMIT_APP_PACKAGE:-}\" != 1 ]]; then
        echo github.com/hishamkaram/delegation-layer/internal/app
    fi
    if [[ -n \"\${STUB_EXTRA_PACKAGE:-}\" ]]; then
        echo \"github.com/hishamkaram/delegation-layer/internal/\${STUB_EXTRA_PACKAGE}\"
    fi
    printf '%s\\n' github.com/hishamkaram/delegation-layer/internal/app/command github.com/hishamkaram/delegation-layer/internal/supervisor
    exit 0
fi
if [[ \"\${STUB_FAIL_LINUX_RACE:-}\" == 1 && \"\$1\" == test && \"\${*: -1}\" == ./... ]]; then
    echo \"go \$*\" >> '${RECORD}'
    exit 1
fi
if [[ \"\${STUB_FAIL_APP_RACE:-}\" == 1 && \"\$1\" == test && \"\${*: -1}\" == github.com/hishamkaram/delegation-layer/internal/app/command ]]; then
    echo \"go \$*\" >> '${RECORD}'
    exit 1
fi
if [[ \"\${STUB_FAIL_OTHER_RACE:-}\" == 1 && \"\$1\" == test && \"\${*: -1}\" == github.com/hishamkaram/delegation-layer/internal/supervisor ]]; then
    echo \"go \$*\" >> '${RECORD}'
    exit 1
fi
if [[ \"\$1\" != build ]]; then echo \"go \$*\" >> '${RECORD}'; exit 0; fi
output=''
while [[ \$# -gt 0 ]]; do
    if [[ \"\$1\" == -o ]]; then output=\"\$2\"; fi
    shift
done
echo \"build \${GOOS:-host}/\${GOARCH:-host} \${output}\" >> '${RECORD}'
if [[ -n \"\${STUB_FAIL_BUILD:-}\" ]]; then exit 1; fi
: > \"\${output}\""
write_stub "${STUB_PATH}/mktemp" "
if [[ \"\${STUB_FAIL_RECEIPT_DIR:-}\" == 1 && \"\$1\" == -d ]]; then
    echo receipt-dir-failed >> '${RECORD}'
    exit 17
fi
exec \"$(command -v mktemp)\" \"\$@\""
write_stub "${STUB_PATH}/uname" "printf '%s\n' \"\${STUB_TEST_OS:-Linux}\""
write_stub "${STUB_PATH}/python3" "
if [[ \"\${2:-}\" == scripts.maintainability.gotests.results ]]; then
   cat >/dev/null
   echo \"\${3:-all}\" >> '${GUARDS}'
   if [[ \"\${STUB_GUARD_FAILURE:-}\" == 1 ]]; then exit 1; fi
   if [[ \"\${STUB_APP_GUARD_FAILURE:-}\" == 1 && \"\${3:-}\" == app ]]; then exit 1; fi
   exit 0
fi
if [[ \"\${1:-}\" == -m && \"\${2:-}\" == scripts.acceptance.tui.cli ]]; then
    while [[ \$# -gt 0 ]]; do
        if [[ \"\$1\" == --output ]]; then
            shift
            # The real native driver owns creation of a new output directory.
            [[ ! -e \"\$1\" ]]
            mkdir -p \"\$1\"
            break
        fi
        shift
    done
    echo acceptance-tui >> '${RECORD}'
    if [[ -n \"\${STUB_FAIL_TUI:-}\" ]]; then exit 1; fi
else
    echo \"python3 \$*\" >> '${RECORD}'
fi"
# Stub only diagram verification. Hash package names with the installed tool.
checksum_tool="$(command -v sha256sum || command -v shasum)"
write_stub "${STUB_PATH}/${checksum_tool##*/}" "
if [[ \"\$*\" == *'-c SHA256SUMS' ]]; then echo sha256sum >> '${RECORD}'; exit 0; fi
exec '${checksum_tool}' \"\$@\""
write_stub "${LAYOUT}/bin/golangci-lint" "echo \"golangci-lint \$1\" >> '${RECORD}'"
write_stub "${LAYOUT}/bin/goreleaser" "echo goreleaser >> '${RECORD}'"
write_stub "${LAYOUT}/bin/govulncheck" "echo govulncheck >> '${RECORD}'"
write_stub "${LAYOUT}/bin/gofumpt" "echo gofumpt >> '${RECORD}'"
write_stub "${LAYOUT}/scripts/tooling/versions.sh" ":"
write_stub "${LAYOUT}/scripts/tooling/install.sh" "echo install-tools >> '${RECORD}'"
write_stub "${LAYOUT}/scripts/plugin_tests/package.sh" "echo check-plugin-package >> '${RECORD}'"
write_stub "${LAYOUT}/scripts/installer_tests/package.sh" "echo check-skill-package >> '${RECORD}'"
write_stub "${LAYOUT}/scripts/tooling/lint.sh" "echo verify-gates >> '${RECORD}'"
write_stub "${LAYOUT}/scripts/tooling/regressions.sh" "echo verify-tooling-regressions >> '${RECORD}'"
# STUB_FAIL_SMOKE makes the first smoke run fail after recording.
write_stub "${LAYOUT}/scripts/smoke-cli.sh" "
echo smoke-cli >> '${RECORD}'
if [[ -n \"\${STUB_FAIL_SMOKE:-}\" ]]; then exit 1; fi"

BUILD_RECORDS=(
    "build host/host bin/delegate"
    "build host/host bin/delegate-run"
    "build host/host bin/protocolfixture"
    "build darwin/amd64 dist/delegate-darwin-amd64/delegate"
    "build darwin/amd64 dist/delegate-darwin-amd64/delegate-run"
    "build darwin/arm64 dist/delegate-darwin-arm64/delegate"
    "build darwin/arm64 dist/delegate-darwin-arm64/delegate-run"
    "build linux/amd64 dist/delegate-linux-amd64/delegate"
    "build linux/amd64 dist/delegate-linux-amd64/delegate-run"
    "build linux/arm64 dist/delegate-linux-arm64/delegate"
    "build linux/arm64 dist/delegate-linux-arm64/delegate-run"
)
TUI_RECORDS=(
    "build host/host bin/tui-task/delegate"
    "build host/host bin/tui-task/delegate-run"
    "build host/host bin/tui-task/provider"
    "go test -c -buildvcs=false -o bin/tui-native ./internal/lifetime"
    acceptance-tui
)
PLATFORM_BEFORE_RACE=(
    "go run ./cmd/check-organization"
    "python3 scripts/maintainability/skills/cli.py" sha256sum
    "python3 scripts/maintainability/ownership/cli.py" check-plugin-package
    check-skill-package "go run ./cmd/source-inventory --kind go --allow-empty" "golangci-lint config" goreleaser "go vet ./..."
    "golangci-lint run" verify-gates verify-tooling-regressions
)
PYTHON_TESTS="python3 -m unittest discover -s scripts -t scripts -p test_*.py -v"
PLATFORM_GATES_BEFORE_BUILD=(
    "${PLATFORM_BEFORE_RACE[@]}" "go test -race -json -count=1 -timeout=30m ./..." "${PYTHON_TESTS}"
)
SHARED_STATIC_GATES=(
    "python3 scripts/maintainability/static/tools.py verify" "python3 scripts/maintainability/static/analysis.py all"
    "python3 scripts/maintainability/static/proof.py"
)

PASSED_CASES=0

# run_make TARGET [VAR=VALUE...] runs one Make target in a fresh layout with the
# stubs first on PATH and inherited Make state removed.
run_make() {
    local target="$1"
    shift
    rm -rf "${LAYOUT}/dist" "${LAYOUT}/bin/delegate" "${LAYOUT}/bin/delegate-run" "${LAYOUT}/bin/protocolfixture"
    : > "${RECORD}"
    : > "${GUARDS}"
    : > "${PACKAGES}"
    set +e
    output="$(env -u MAKEFLAGS -u MFLAGS -u MAKELEVEL GITHUB_OUTPUT="${PACKAGES}" "$@" GOTOOLCHAIN=local PATH="${STUB_PATH}:${PATH}" \
        make --no-print-directory -C "${LAYOUT}" "${target}" 2>&1)"
    status=$?
    set -e
}

# expect_run NAME EXIT_KIND EXPECTED_RECORD... requires `zero` or `nonzero` exit
# and exactly EXPECTED_RECORD, in order, in the stub record.
expect_run() {
    local name="$1" exit_kind="$2"
    shift 2
    local expected actual
    expected="$(printf '%s\n' "$@")"
    actual="$(cat "${RECORD}")"
    if [[ ("${exit_kind}" == zero && "${status}" -eq 0) || ("${exit_kind}" == nonzero && "${status}" -ne 0) ]] \
        && [[ "${actual}" == "${expected}" ]]; then
        PASSED_CASES=$((PASSED_CASES + 1))
        echo "PASS [check-build ${PASSED_CASES}]: ${name}"
        return
    fi
    echo "FAIL: ${name}: exit ${status} (expected ${exit_kind}); record diff, expected < actual >:" >&2
    diff <(echo "${expected}") <(echo "${actual}") >&2 || true
    echo "${output}" >&2
    exit 1
}

run_make check
expect_run "check runs every gate with one production build before smoke and native TUI proof" zero \
    "${SHARED_STATIC_GATES[@]}" "${PLATFORM_GATES_BEFORE_BUILD[@]}" "${BUILD_RECORDS[@]}" smoke-cli smoke-cli "${TUI_RECORDS[@]}" govulncheck

run_make check-platform
expect_run "platform check retains Go lint, race and runtime tests without shared static checks" zero \
    "${PLATFORM_GATES_BEFORE_BUILD[@]}" "${BUILD_RECORDS[@]}" smoke-cli smoke-cli "${TUI_RECORDS[@]}" govulncheck

run_make tools-go
expect_run "platform tools install only the pinned core tools" zero install-tools

run_make tools
expect_run "complete tools install core and shared static tools once" zero \
    install-tools "python3 scripts/maintainability/static/tools.py install"

run_make build
expect_run "standalone build compiles all 11 outputs" zero "${BUILD_RECORDS[@]}"
for record in "${BUILD_RECORDS[@]}"; do
    if [[ ! -f "${LAYOUT}/${record##* }" ]]; then
        echo "FAIL: standalone build did not produce ${record##* }" >&2
        exit 1
    fi
done

run_make smoke-cli
expect_run "standalone smoke-cli builds its prerequisite once, then smokes" zero \
    "${BUILD_RECORDS[@]}" smoke-cli smoke-cli

run_make check STUB_FAIL_BUILD=1
expect_run "check stops at a build failure before smoke and vuln" nonzero \
    "${SHARED_STATIC_GATES[@]}" "${PLATFORM_GATES_BEFORE_BUILD[@]}" "${BUILD_RECORDS[0]}"

run_make check STUB_FAIL_SMOKE=1
expect_run "check stops at a smoke failure before vuln" nonzero \
    "${SHARED_STATIC_GATES[@]}" "${PLATFORM_GATES_BEFORE_BUILD[@]}" "${BUILD_RECORDS[@]}" smoke-cli

run_make check STUB_FAIL_TUI=1
expect_run "check propagates native TUI failure before vuln" nonzero \
    "${SHARED_STATIC_GATES[@]}" "${PLATFORM_GATES_BEFORE_BUILD[@]}" "${BUILD_RECORDS[@]}" smoke-cli smoke-cli "${TUI_RECORDS[@]}"

MACOS_RACE_RECORDS=(
    "go list -race ./internal/app"
    "go list -race ./..."
    "go test -race -json -count=1 -timeout=30m github.com/hishamkaram/delegation-layer/internal/supervisor"
    "go test -race -json -count=1 -p 1 -timeout=45m github.com/hishamkaram/delegation-layer/internal/app github.com/hishamkaram/delegation-layer/internal/app/command"
)

run_make acceptance-private-cli STUB_FAIL_RECEIPT_DIR=1
expect_run "receipt setup failure prevents acceptance launch" nonzero receipt-dir-failed

run_make test-race STUB_TEST_OS=Linux STUB_FAIL_LINUX_RACE=1
expect_run "Linux propagates Go failure even after complete guard output" nonzero "go test -race -json -count=1 -timeout=30m ./..."

run_make test-race STUB_TEST_OS=Darwin
expect_run "macOS tests every package once with a separate app watchdog" zero "${MACOS_RACE_RECORDS[@]}"

run_make test-race STUB_TEST_OS=Darwin STUB_FAIL_APP_RACE=1
expect_run "macOS propagates app race failure" nonzero "${MACOS_RACE_RECORDS[@]}"

run_make test-race STUB_TEST_OS=Darwin STUB_FAIL_OTHER_RACE=1
expect_run "macOS stops after another package's race test fails" nonzero "${MACOS_RACE_RECORDS[@]:0:3}"

run_make test-race STUB_TEST_OS=Darwin STUB_OMIT_APP_PACKAGE=1
expect_run "macOS rejects a package list without the app suite" nonzero "${MACOS_RACE_RECORDS[@]:0:2}"

run_make test-race STUB_TEST_OS=Darwin STUB_GUARD_FAILURE=1
expect_run "macOS stops before app if ownership proof is missing" nonzero "${MACOS_RACE_RECORDS[@]:0:3}"

run_make test-race STUB_TEST_OS=Darwin STUB_APP_GUARD_FAILURE=1
expect_run "macOS rejects incomplete app guard execution" nonzero "${MACOS_RACE_RECORDS[@]}"

run_make test-race STUB_TEST_OS=Linux STUB_GUARD_FAILURE=1
expect_run "Linux rejects missing ownership proof" nonzero "go test -race -json -count=1 -timeout=30m ./..."

MACOS_BASE=("${MACOS_RACE_RECORDS[@]:0:3}")
MACOS_APP=("${MACOS_RACE_RECORDS[@]:0:2}" "${MACOS_RACE_RECORDS[3]}")

run_make check-platform STUB_TEST_OS=Darwin
expect_run "local macOS platform check still runs the complete suite" zero \
    "${PLATFORM_BEFORE_RACE[@]}" "${MACOS_RACE_RECORDS[@]}" "${PYTHON_TESTS}" \
    "${BUILD_RECORDS[@]}" smoke-cli smoke-cli "${TUI_RECORDS[@]}" govulncheck
[[ ! -s "${PACKAGES}" ]]

run_make check-platform-macos-base STUB_TEST_OS=Darwin
expect_run "macOS base runs every platform gate except app race" zero \
    "${PLATFORM_BEFORE_RACE[@]}" "${MACOS_BASE[@]}" "${PYTHON_TESTS}" \
    "${BUILD_RECORDS[@]}" smoke-cli smoke-cli "${TUI_RECORDS[@]}" govulncheck
[[ "$(cat "${GUARDS}")" == base && "$(cat "${PACKAGES}")" =~ ^base=[0-9a-f]{64}$ ]]
base_packages="$(cat "${PACKAGES}")"

run_make test-race-macos-app STUB_TEST_OS=Darwin
expect_run "macOS app runs only the app tree, serialized" zero "${MACOS_APP[@]}"
[[ "$(cat "${GUARDS}")" == app && "$(cat "${PACKAGES}")" == "app=${base_packages#base=}" ]]

# A change to either half must be visible even to the runner testing the other half.
run_make test-race-macos-app STUB_TEST_OS=Darwin STUB_EXTRA_PACKAGE=another
expect_run "macOS app excludes an additional base package" zero "${MACOS_APP[@]}"
[[ "$(cat "${PACKAGES}")" != "app=${base_packages#base=}" ]]
run_make test-race-macos-base STUB_TEST_OS=Darwin STUB_EXTRA_PACKAGE=app/another
expect_run "macOS base excludes an additional app package" zero "${MACOS_BASE[@]}"
[[ "$(cat "${PACKAGES}")" != "${base_packages}" ]]

run_make test-race-macos-base STUB_TEST_OS=Darwin STUB_FAIL_OTHER_RACE=1
expect_run "macOS base propagates Go failure" nonzero "${MACOS_BASE[@]}"
run_make test-race-macos-app STUB_TEST_OS=Darwin STUB_FAIL_APP_RACE=1
expect_run "macOS app propagates Go failure" nonzero "${MACOS_APP[@]}"
run_make test-race-macos-base STUB_TEST_OS=Darwin STUB_GUARD_FAILURE=1
expect_run "macOS base propagates guard failure" nonzero "${MACOS_BASE[@]}"
run_make test-race-macos-app STUB_TEST_OS=Darwin STUB_APP_GUARD_FAILURE=1
expect_run "macOS app propagates guard failure" nonzero "${MACOS_APP[@]}"

for group in base app; do
    run_make "test-race-macos-${group}" STUB_TEST_OS=Darwin STUB_OMIT_APP_PACKAGE=1
    expect_run "macOS ${group} rejects an incomplete partition" nonzero "${MACOS_RACE_RECORDS[@]:0:2}"
    run_make "test-race-macos-${group}" STUB_TEST_OS=Linux
    expect_run "Linux cannot substitute for macOS ${group}" nonzero
done

echo "All ${PASSED_CASES} check build-stage regression checks passed."
