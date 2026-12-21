package supervisorfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

const Client = `#!/bin/sh
set -eu
config=
while [ "$#" -gt 0 ]; do
	if [ "${PRIVATE_CONTROL_MARKER:-}" != "" ]; then printf '%s\n' "$1" >> "$PRIVATE_CONTROL_MARKER"; fi
  case "$1" in
    -c) config=$2; shift 2 ;;
	    --version)
	      if [ "${PRIVATE_VERSION_MARKER:-}" != "" ]; then printf '%s\n' started >> "$PRIVATE_VERSION_MARKER"; fi
	      if [ "${PRIVATE_VERSION_DELAY:-}" != "" ]; then sleep "$PRIVATE_VERSION_DELAY"; elif [ "${PRIVATE_DELAY_VERSION:-}" = "1" ]; then sleep 0.08; fi
	      if [ "${PRIVATE_VERSION_HOLD:-}" != "" ]; then while [ ! -f "$PRIVATE_VERSION_HOLD" ]; do sleep 0.01; done; fi
	      case "$config" in
	        */.migration-pueue-*) if [ "${PRIVATE_VERSION_RELEASE:-}" != "" ]; then while [ ! -f "$PRIVATE_VERSION_RELEASE" ]; do sleep 0.01; done; fi ;;
	      esac
	      if [ "${PRIVATE_VERSION_MARKER:-}" != "" ]; then printf '%s\n' completed >> "$PRIVATE_VERSION_MARKER"; fi
	      if [ "${PRIVATE_VERSION_FILE:-}" != "" ]; then cat "$PRIVATE_VERSION_FILE"; exit 0; fi
      printf '%s\n' 'pueue 99.7.3'; exit 0 ;;
    parallel)
      [ "$2" = "0" ] || exit 64
      touch "$(dirname "$config")/parallel-unlimited"
      exit 0 ;;
	    group)
	      marker="$(dirname "$config")/ready"
	      [ -f "$marker" ] || exit 1
	      parallel=1
	      [ -f "$(dirname "$config")/parallel-unlimited" ] && parallel=0
	      printf '{"default":{"status":"Running","parallel_tasks":%s}}\n' "$parallel"
	      exit 0 ;;
    shutdown)
      rm -f "$(dirname "$config")/ready"
      rm -f "$(dirname "$config")/run/pueue.pid"
      if [ "${PRIVATE_SHUTDOWN_MARKER:-}" != "" ]; then : > "$PRIVATE_SHUTDOWN_MARKER"; fi
      exit 0 ;;
	clean)
	      [ "$2" = "--successful-only" ] || exit 64
	      if [ "${PRIVATE_CLEAN_MARKER:-}" != "" ]; then : > "$PRIVATE_CLEAN_MARKER"; fi
	      if [ "${PRIVATE_CLEAN_ARGS_MARKER:-}" != "" ]; then printf '%s\n' "$@" | tail -n +2 > "$PRIVATE_CLEAN_ARGS_MARKER"; fi
      rm -f "$(dirname "$config")/test-status.json"
      exit 0 ;;
    status)
      if [ "${PRIVATE_STATUS_DELAY:-}" != "" ]; then sleep "$PRIVATE_STATUS_DELAY"; fi
      if [ "${PRIVATE_STATUS_STARTED:-}" != "" ]; then
        : > "$PRIVATE_STATUS_STARTED"
        while [ ! -f "$PRIVATE_STATUS_RELEASE" ]; do sleep 0.01; done
      fi
      marker="$(dirname "$config")/ready"
      [ -f "$marker" ] || exit 1
      status_file="$(dirname "$config")/test-status.json"
      if [ -f "$status_file" ]; then
        cat "$status_file"
        exit 0
      fi
      if [ "${PRIVATE_INVALID_STATUS:-}" = "1" ]; then
        printf '%s\n' '{"tasks":{}}'
        exit 0
      fi
      printf '%s\n' '{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}'
      exit 0
      ;;
    kill|remove)
      if [ "$1" = "remove" ] && [ "${PRIVATE_REMOVE_STARTED:-}" != "" ]; then
        : > "$PRIVATE_REMOVE_STARTED"
        while [ ! -f "$PRIVATE_REMOVE_RELEASE" ]; do sleep 0.01; done
      fi
      if [ -f "$(dirname "$config")/test-record-kill" ]; then shift; printf '%s\n' "$@" >> "$(dirname "$config")/test-kill-task-id"; fi
      exit 0 ;;
    *) exit 64 ;;
  esac
done
exit 64
`

const Daemon = `#!/bin/sh
set -eu
config=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -c) config=$2; shift 2 ;;
    *) shift ;;
  esac
done
identity="$(dirname "$config")/daemon.identity.json"
if [ -f "$identity" ]; then printf '%s\n' present; else printf '%s\n' absent; fi > "$(dirname "$config")/daemon-identity-at-start"
printf '%s\n' started >> "$(dirname "$config")/daemon-started"
mkdir -p "$(dirname "$config")/run"
printf '%s\n' "$$" > "$(dirname "$config")/run/pueue.pid"
touch "$(dirname "$config")/ready"
`

type Paths struct {
	StateRoot  string
	ClientPath string
	DaemonPath string
}

func New(t *testing.T) Paths {
	t.Helper()
	return NewAt(t, testsupport.CanonicalTemp(t))
}

// NewAt uses a caller-owned base. Join its clients and daemon waits before removal.
func NewAt(t *testing.T, base string) Paths {
	t.Helper()
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	return Install(t, base, stateRoot)
}

// Install writes the fixture pair beside an already prepared supervisor root.
func Install(t *testing.T, base, stateRoot string) Paths {
	t.Helper()
	clientPath, daemonPath := writePair(t, base)
	return Paths{StateRoot: stateRoot, ClientPath: clientPath, DaemonPath: daemonPath}
}

func InstallPair(t *testing.T, directory string) (string, string) {
	t.Helper()
	rootfixture.Directory(t, directory)
	return writePair(t, directory)
}

func writePair(t *testing.T, directory string) (string, string) {
	t.Helper()
	clientPath := filepath.Join(directory, "pueue")
	daemonPath := filepath.Join(directory, "pueued")
	WriteExecutable(t, clientPath, Client)
	WriteExecutable(t, daemonPath, Daemon)
	return clientPath, daemonPath
}

func WriteExecutable(t *testing.T, path, source string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(source), 0o700); err != nil {
		t.Fatal(err)
	}
}

func CanonicalExecutable(t *testing.T, path string) string {
	t.Helper()
	resolved, err := installedpath.Canonical(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}
