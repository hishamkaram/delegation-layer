#!/usr/bin/env bash
# Repeat one pinned download command after a failure: retry.sh COMMAND [ARGUMENT...]
# Only for installs that verify an exact version or checksum and are safe to run
# again. Never use it for a test or a check: a second run would hide the failure.
set -euo pipefail

readonly ATTEMPTS=3

if [[ "$#" -eq 0 ]]; then
    echo "Usage: retry.sh COMMAND [ARGUMENT...]" >&2
    exit 2
fi

for ((attempt = 1; ; attempt++)); do
    status=0
    "$@" || status=$?
    # 126 and above mean the command could not run or was stopped by a signal.
    if [[ "${status}" -eq 0 || "${status}" -ge 126 ]]; then
        exit "${status}"
    fi
    if [[ "${attempt}" -ge "${ATTEMPTS}" ]]; then
        echo "ERROR: $1 failed ${ATTEMPTS} times (last exit ${status}); not trying again." >&2
        exit "${status}"
    fi
    echo "$1 failed (exit ${status}, attempt ${attempt} of ${ATTEMPTS}); trying again." >&2
    sleep "$((attempt * 5))"
done
