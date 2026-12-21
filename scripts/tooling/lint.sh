#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
BIN_DIR="${REPO_ROOT}/bin"
CONFIG_FILE="${REPO_ROOT}/.golangci.yml"
GOLANGCI_BIN="${BIN_DIR}/golangci-lint"

if [[ ! -x "${GOLANGCI_BIN}" ]]; then
    echo "ERROR: golangci-lint not found at ${GOLANGCI_BIN}. Run 'make tools' first." >&2
    exit 1
fi

if [[ ! -f "${CONFIG_FILE}" ]]; then
    echo "ERROR: Config file not found at ${CONFIG_FILE}." >&2
    exit 1
fi

export GOTOOLCHAIN=local

TMP_HARNESS="$(mktemp -d)"
# Clean up only the harness's own temp directory; no signals or broad patterns
trap 'rm -rf "${TMP_HARNESS}"' EXIT

echo "=== Running Gate Rejection & Acceptance Fixtures ==="

run_fixture_test() {
    local name="$1"
    local linter="$2"
    local expected_err="$3"
    local neg_source="$4"
    local pos_source="$5"

    local fixture_dir="${TMP_HARNESS}/${name}"
    mkdir -p "${fixture_dir}"

    # 1. Test Negative Fixture
    cat << EOF > "${fixture_dir}/go.mod"
module fixturetest

go 1.27.0

require golang.org/x/sys v0.48.0
EOF
    cat << 'EOF' > "${fixture_dir}/go.sum"
golang.org/x/sys v0.48.0 h1:bbX/i/6MgT9BVLM9RT1thmxL04yeTAhbEz4SyadbXoo=
golang.org/x/sys v0.48.0/go.mod h1:hNLxWAXmnKAxqDtdwIYC4bM9oQPEecfsnNMuSxOs3og=
EOF
    echo "${neg_source}" > "${fixture_dir}/fixture.go"

    # Fixtures are source input; prove compilation with go build, never run them
    if ! (cd "${fixture_dir}" && go build ./... >/dev/null 2>&1); then
        echo "FAIL [${name}]: Negative fixture failed to compile with 'go build'!" >&2
        exit 1
    fi

    local lint_out
    local lint_code=0
    lint_out="$(cd "${fixture_dir}" && "${GOLANGCI_BIN}" run --config "${CONFIG_FILE}" --enable-only "${linter}" ./... 2>&1)" || lint_code=$?

    if [[ "${lint_code}" -ne 1 ]]; then
        echo "FAIL [${name}]: Expected linter exit 1, but got exit code ${lint_code}!" >&2
        echo "Linter output was:" >&2
        echo "${lint_out}" >&2
        exit 1
    fi

    if [[ -n "${expected_err}" ]] && ! echo "${lint_out}" | grep -q "${expected_err}"; then
        echo "FAIL [${name}]: Missing expected diagnostic '${expected_err}'." >&2
        echo "Linter output was:" >&2
        echo "${lint_out}" >&2
        exit 1
    fi
    echo "PASS [${name}]: Negative fixture correctly failed with expected diagnostic."

    # 2. Test Corrected Counterpart
    echo "${pos_source}" > "${fixture_dir}/fixture.go"
    if ! (cd "${fixture_dir}" && go build ./... >/dev/null 2>&1); then
        echo "FAIL [${name}]: Corrected fixture failed to compile with 'go build'!" >&2
        exit 1
    fi

    local pos_out
    local pos_code=0
    pos_out="$(cd "${fixture_dir}" && "${GOLANGCI_BIN}" run --config "${CONFIG_FILE}" --enable-only "${linter}" ./... 2>&1)" || pos_code=$?

    if [[ "${pos_code}" -ne 0 ]]; then
        echo "FAIL [${name}]: Corrected fixture failed linting (exit ${pos_code})!" >&2
        echo "Linter output was:" >&2
        echo "${pos_out}" >&2
        exit 1
    fi
    echo "PASS [${name}]: Corrected fixture passed linter."
}

# 1. Process.Signal
run_fixture_test \
    "process-signal" \
    "forbidigo" \
    "p.Signal.*Direct process signals are prohibited" \
    'package fixture
import "os"
func Bad() {
	p := &os.Process{}
	_ = p.Signal(nil)
}' \
    'package fixture
func Good() {}'

# 2. cmd.Process.Kill
run_fixture_test \
    "cmd-process-kill" \
    "forbidigo" \
    "cmd.Process.Kill.*Direct process signals are prohibited" \
    'package fixture
import "os/exec"
func Bad() {
	cmd := &exec.Cmd{}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}' \
    'package fixture
func Good() {}'

# 3. syscall.Kill
run_fixture_test \
    "syscall-kill" \
    "forbidigo" \
    "syscall.Kill.*Direct syscall signals and setsid are prohibited" \
    'package fixture
import "syscall"
func Bad() {
	_ = syscall.Kill(1, 9)
}' \
    'package fixture
func Good() {}'

# 4. syscall.Setsid
run_fixture_test \
    "syscall-setsid" \
    "forbidigo" \
    "syscall.Setsid.*Direct syscall signals and setsid are prohibited" \
    'package fixture
import "syscall"
func Bad() {
	_, _ = syscall.Setsid()
}' \
    'package fixture
func Good() {}'

# 5. unix.Kill
run_fixture_test \
    "unix-kill" \
    "forbidigo" \
    "unix.Kill.*Direct process signals are prohibited" \
    'package fixture
import "golang.org/x/sys/unix"
func Bad() {
	_ = unix.Kill(1, 0)
}' \
    'package fixture
func Good() {}'

# 6. exec.CommandContext
run_fixture_test \
    "exec-command-context" \
    "forbidigo" \
    "exec.CommandContext.*defaults to Process.Kill" \
    'package fixture
import (
	"context"
	"os/exec"
)
func Bad() {
	ctx := context.Background()
	_ = exec.CommandContext(ctx, "echo", "hi")
}' \
    'package fixture
import "os/exec"
func Good() {
	_ = exec.Command("echo", "hi")
}'

# 7. nonzero Cmd.WaitDelay assignment
run_fixture_test \
    "cmd-waitdelay" \
    "forbidigo" \
    "cmd.WaitDelay.*Nonzero Cmd.WaitDelay can implicitly kill" \
    'package fixture
import (
	"os/exec"
	"time"
)
func Bad() {
	cmd := &exec.Cmd{}
	cmd.WaitDelay = time.Second
}' \
    'package fixture
import "os/exec"
func Good() {
	_ = &exec.Cmd{}
}'

# 8. ignored bare filesystem error
run_fixture_test \
    "bare-fs-error" \
    "errcheck" \
    "Error return value of \`os.Remove\` is not checked" \
    'package fixture
import "os"
func Bad() {
	os.Remove("temp.txt")
}' \
    'package fixture
import "os"
func Good() error {
	if err := os.Remove("temp.txt"); err != nil {
		return err
	}
	return nil
}'

# 9. _ = f.Sync()
run_fixture_test \
    "ignored-sync-blank" \
    "errcheck" \
    "Error return value of \`f.Sync\` is not checked" \
    'package fixture
import "os"
func Bad() {
	f, err := os.Open("temp.txt")
	if err != nil {
		return
	}
	_ = f.Sync()
}' \
    'package fixture
import "os"
func Good() error {
	f, err := os.Open("temp.txt")
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return nil
}'

# 10. numeric tri-state switch missing Unknown while carrying default
run_fixture_test \
    "exhaustive-unknown" \
    "exhaustive" \
    "missing cases in switch of type.*State:.*Unknown" \
    'package fixture
type State int
const (
	Unknown State = iota
	Active
	Inactive
)
func Bad(s State) string {
	switch s {
	case Active:
		return "active"
	case Inactive:
		return "inactive"
	default:
		return "other"
	}
}' \
    'package fixture
type State int
const (
	Unknown State = iota
	Active
	Inactive
)
func Good(s State) string {
	switch s {
	case Unknown:
		return "unknown"
	case Active:
		return "active"
	case Inactive:
		return "inactive"
	default:
		return "other"
	}
}'

# 11. HTTP response bodies must be closed after successful requests.
run_fixture_test \
    "http-body-close" \
    "bodyclose" \
    "response body must be closed" \
    'package fixture
import "net/http"
func Bad() (string, error) {
    response, err := http.Get("https://example.invalid")
    if err != nil {
        return "", err
    }
    return response.Status, nil
}' \
    'package fixture
import "net/http"
func Good() (string, error) {
    response, err := http.Get("https://example.invalid")
    if err != nil {
        return "", err
    }
    defer response.Body.Close()
    return response.Status, nil
}'

# 12. SQL row resources must be closed, independently of row error checks.
run_fixture_test \
    "sql-rows-close" \
    "sqlclosecheck" \
    "was not closed" \
    'package fixture
import "database/sql"
func Bad(db *sql.DB) error {
    rows, err := db.Query("SELECT 1")
    if err != nil {
        return err
    }
    for rows.Next() {}
    return rows.Err()
}' \
    'package fixture
import "database/sql"
func Good(db *sql.DB) error {
    rows, err := db.Query("SELECT 1")
    if err != nil {
        return err
    }
    defer rows.Close()
    for rows.Next() {}
    return rows.Err()
}'

# 13. Reaching the end of SQL iteration must not hide a row error.
run_fixture_test \
    "sql-rows-error" \
    "rowserrcheck" \
    "rows.Err must be checked" \
    'package fixture
import "database/sql"
func Bad(db *sql.DB) error {
    rows, err := db.Query("SELECT 1")
    if err != nil {
        return err
    }
    defer rows.Close()
    for rows.Next() {}
    return nil
}' \
    'package fixture
import "database/sql"
func Good(db *sql.DB) error {
    rows, err := db.Query("SELECT 1")
    if err != nil {
        return err
    }
    defer rows.Close()
    for rows.Next() {}
    return rows.Err()
}'

# 14. Imported sentinel errors are read-only identities.
run_fixture_test \
    "imported-error-reassignment" \
    "reassign" \
    "reassigning variable EOF in other package io" \
    'package fixture
import "io"
func Bad() {
    io.EOF = nil
}' \
    'package fixture
import "io"
func Good() error {
    return io.EOF
}'

# 15. The compiler ignores unknown directives; the linter must reject them.
run_fixture_test \
    "compiler-directive-typo" \
    "gocheckcompilerdirectives" \
    "compiler directive unrecognized: //go:generete" \
    'package fixture
//go:generete echo fixture
func Bad() {}' \
    'package fixture
//go:generate echo fixture
func Good() {}'

# 16. Structured logs require a value for each key.
run_fixture_test \
    "logger-key-value" \
    "loggercheck" \
    "odd number of arguments passed as key-value pairs for logging" \
    'package fixture
import "log/slog"
func Bad() {
    slog.Info("fixture", "key")
}' \
    'package fixture
import "log/slog"
func Good() {
    slog.Info("fixture", "key", "value")
}'

# 17. A duration is already a quantity of time, not a count of seconds.
run_fixture_test \
    "duration-multiplication" \
    "durationcheck" \
    "Multiplication of durations" \
    'package fixture
import "time"
func Bad(value time.Duration) time.Duration {
    return value * time.Second
}' \
    'package fixture
import "time"
func Good(value time.Duration) time.Duration {
    return value
}'

# 18. Known-good full fixture that must pass the whole config
echo "Testing known-good fixture against the complete configuration..."
FULL_FIXTURE_DIR="${TMP_HARNESS}/known-good"
mkdir -p "${FULL_FIXTURE_DIR}"
cat << EOF > "${FULL_FIXTURE_DIR}/go.mod"
module fixturetest

go 1.27.0
EOF

cat << "EOF" > "${FULL_FIXTURE_DIR}/fixture.go"
package fixture

import (
	"fmt"
	"io"
)

// State demonstrates an exhaustive enum pattern.
type State int

const (
	Unknown State = iota
	Ready
	Done
)

func CheckState(s State) string {
	switch s {
	case Unknown:
		return "unknown"
	case Ready:
		return "ready"
	case Done:
		return "done"
	default:
		return "other"
	}
}

func WriteSafe(w io.Writer, msg string) error {
	if _, err := fmt.Fprintln(w, msg); err != nil {
		return err
	}
	return nil
}
EOF

if ! (cd "${FULL_FIXTURE_DIR}" && go build ./... >/dev/null 2>&1); then
    echo "FAIL: Known-good fixture failed to compile!" >&2
    exit 1
fi

FULL_OUT="$(cd "${FULL_FIXTURE_DIR}" && "${GOLANGCI_BIN}" run --config "${CONFIG_FILE}" ./... 2>&1)" || {
    echo "FAIL: Known-good fixture failed full linter configuration!" >&2
    echo "${FULL_OUT}" >&2
    exit 1
}
echo "PASS: Known-good fixture passed full configuration."

echo "All gate rejection and acceptance fixtures passed."
