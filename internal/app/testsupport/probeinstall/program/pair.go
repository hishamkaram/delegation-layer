package program

import (
	"testing"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
)

// Fixture scripts are source authored in their selected installation, never
// copied or fingerprinted from an installed executable.
func Pair(t *testing.T, rootID, clientPath, daemonPath string) {
	t.Helper()
	execfixture.WriteExecutable(t, clientPath, `#!/bin/sh
set -eu
[ "${1-}" = -c ]
base=${2%/*}
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  status)
    [ -f "$base/ready" ] || exit 1
	[ ! -f "$base/reject-status" ] || exit 97
	printf '%s\n' status >> "$base/status"
    parallel=1
    [ -f "$base/parallel-unlimited" ] && parallel=0
    printf '{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":%s},"delegation-inspection-`+rootID+`":{"status":"Running","parallel_tasks":1}}}\n' "$parallel"
    ;;
	group)
	  [ -f "$base/ready" ] || exit 1
	  printf '%s\n' group >> "$base/group"
	  parallel=1
	  [ -f "$base/parallel-unlimited" ] && parallel=0
	  printf '{"default":{"status":"Running","parallel_tasks":%s},"delegation-inspection-`+rootID+`":{"status":"Running","parallel_tasks":1}}\n' "$parallel"
	  ;;
	parallel)
	  printf '%s\n' parallel >> "$base/parallel"
	  : > "$base/parallel-unlimited"
	  ;;
	add)
	  [ "${4-}" = --help ] || exit 64
	  printf '%s\n' add-help >> "$base/staged-capability"
	  printf '%s\n' '--stashed --print-task-id'
	  ;;
	enqueue)
	  [ "${4-}" = --help ] || exit 64
	  printf '%s\n' enqueue-help >> "$base/staged-capability"
	  printf '%s\n' 'Usage: pueue enqueue <TASK_IDS>...'
	  ;;
  *) exit 64 ;;
esac
`)
	Daemon(t, daemonPath)
}

// Render original fixture source into its selected installation. The shared
// producer never obtains program bytes from an installed executable.
func Daemon(t *testing.T, path string) {
	t.Helper()
	execfixture.WriteExecutable(t, path, `#!/bin/sh
set -eu
[ "${1-}" = -c ]
base=${2%/*}
printf '%s\n' started >> "$base/daemon-started"
mkdir -p "$base/run"
printf '%s\n' "$$" > "$base/run/pueue.pid"
: > "$base/ready"
`)
}
