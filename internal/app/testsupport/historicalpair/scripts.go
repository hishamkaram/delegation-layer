package historicalpair

import (
	"fmt"
)

func Client(generation, readyPath, pidPath, statusPath, commandLog string) string {
	return fmt.Sprintf(`#!/bin/sh
set -eu
command=
for argument in "$@"; do
  case "$argument" in
    --version) command=version ;;
    status|group|parallel|shutdown|kill|remove|add|enqueue) command="$argument" ;;
  esac
done
printf '%%s %%s\n' '%s' "$command" >> '%s'
case "$command" in
  version)
    printf 'pueue 4.0.4\n'
    ;;
  status)
    [ -f '%s' ] || exit 1
    if [ -f '%s' ]; then
      cat '%s'
    else
      printf '%%s\n' '{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}'
    fi
    ;;
  group)
    [ -f '%s' ] || exit 1
    printf '%%s\n' '{"default":{"status":"Running","parallel_tasks":0}}'
    ;;
  parallel)
    [ -f '%s' ] || exit 1
    ;;
  add)
    printf '%%s\n' '--stashed --print-task-id'
    ;;
  enqueue)
    printf '%%s\n' 'Usage: pueue enqueue <TASK_IDS>...'
    ;;
  shutdown)
    ready='%s'
    if [ -f "$ready" ]; then
      token="$(cat "$ready")"
      case "$token" in ''|*[!0-9]*) exit 1 ;; esac
      rm -f "$ready"
      : > '%s.release.'"$token"
    fi
    ;;
  kill|remove)
    [ -f '%s' ] || exit 1
    ;;
  *)
    exit 64
    ;;
esac
`, generation, commandLog, readyPath, statusPath, statusPath, readyPath, readyPath, readyPath, pidPath, readyPath)
}

// The ready file publishes the invocation token. Only the cooperative
// release marker is a stop request. The PID file models the native protocol
// and never grants permission to signal a process. The fixture still joins
// the real daemon Wait before removing its directory.
func Daemon(generation, readyPath, pidPath, daemonStartLog string) string {
	return fmt.Sprintf(`#!/bin/sh
set -eu
printf '%%s\n' '%s' >> '%s'
pidfile='%s'
ready='%s'
release="$pidfile.release.$$"
rm -f "$release"
printf '%%s\n' "$$" > "$pidfile"
printf '%%s\n' "$$" > "$ready.$$"
mv "$ready.$$" "$ready"
remaining=2400
while [ ! -f "$release" ] && [ "$remaining" -gt 0 ]; do
  sleep 0.05
  remaining=$((remaining - 1))
done
if [ "$(cat "$pidfile" 2>/dev/null || true)" = "$$" ]; then
  rm -f "$pidfile"
fi
if [ ! -f "$release" ]; then
  if [ "$(cat "$ready" 2>/dev/null || true)" = "$$" ]; then
    rm -f "$ready"
  fi
  echo 'historical daemon timed out waiting for release' >&2
  exit 1
fi
rm -f "$release"
`, generation, daemonStartLog, pidPath, readyPath)
}
