package gatewaycommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// probeFakeSupervisorScript answers only the version probe and logs every
// command that starts, so a test can prove an interrupted probe never ran.
const probeFakeSupervisorScript = `#!/bin/sh
set -eu
printf '%s\n' "${3-}" >> "$FAKE_LOG"
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  *) exit 1 ;;
esac
`

type probeFakeSupervisor struct {
	saved   task.SupervisorRef
	options pueue.Options
	logPath string
}

// newProbeFakeSupervisor records a saved binding through the public Bind, as
// a prior successful observation would, then closes that setup client.
func newProbeFakeSupervisor(t *testing.T) probeFakeSupervisor {
	t.Helper()
	rawBase, err := os.MkdirTemp("", "dlg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.RemoveAll(rawBase); removeErr != nil {
			t.Error(removeErr)
		}
	})
	base, err := filepath.EvalSymlinks(rawBase)
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(base, "pueue-fake")
	if err = os.WriteFile(executable, []byte(probeFakeSupervisorScript), 0o700); err != nil {
		t.Fatal(err)
	}
	shared := map[string]any{}
	for key, name := range map[string]string{"pueue_directory": "data", "runtime_directory": "run", "unix_socket_path": "socket", "alias_file": "aliases", "pid_path": "pid", "shared_secret_path": "secret", "daemon_cert": "cert", "daemon_key": "key"} {
		shared[key] = filepath.Join(base, name)
	}
	config, err := json.Marshal(map[string]any{"shared": shared})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(base, "pueue.json")
	if err = os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(base, "commands.log")
	options := pueue.Options{Environment: append(os.Environ(), "FAKE_LOG="+logPath), ObservationTimeout: 10 * time.Second, WaitForPendingClose: true}
	setup, err := pueue.Bind(boundedTestContext(t), executable, configPath, options)
	if err != nil {
		// WaitForPendingClose settles any probe the failed setup still owns
		// before the fixture directory is removed.
		t.Fatal(errors.Join(err, setup.CloseAfterPending(err)))
	}
	saved := setup.Binding()
	if err := setup.Close(); err != nil {
		t.Fatal(err)
	}
	return probeFakeSupervisor{saved: saved, options: options, logPath: logPath}
}

func (f probeFakeSupervisor) versionProbes(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(f.logPath)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "--version\n")
}

// Regression (#220): a caller cancellation or deadline that ended the
// repair-context runtime observation before its saved-binding version probe
// started was joined with a binding fault and the root-context evidence
// sentinel. The public command must report the interruption.
func TestGatewayRootContextObserveRuntimeProbeInterruption(t *testing.T) {
	root, _, deps := reconciliationFixture(t)
	store := reconciliationStore(t, root, deps)
	fake := newProbeFakeSupervisor(t)
	gate := rootContextRuntimeGate{store: store, options: fake.options}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, expire := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer expire()
	for name, termination := range map[string]struct {
		ctx   context.Context
		cause error
	}{"canceled": {canceled, context.Canceled}, "expired": {expired, context.DeadlineExceeded}} {
		ended := termination.ctx
		t.Run(name, func(t *testing.T) {
			before := fake.versionProbes(t)
			err := gate.observeRuntime(ended, fake.saved)
			if !errors.Is(err, termination.cause) || !task.ContextInterruptionOnly(err) || errors.Is(err, pueue.ErrBinding) || errors.Is(err, ErrRootContextEvidence) {
				t.Fatalf("observeRuntime = %v, want only the caller's interruption", err)
			}
			if probes := fake.versionProbes(t) - before; probes != 0 {
				t.Fatalf("interrupted observation started %d version probes", probes)
			}
			// confirmContext classifies the gate result after a clean store close.
			classified := rootContextNativeError(ended, err)
			var stdout, stderr bytes.Buffer
			code := present(Response{Action: "repair-context"}, classified, true, &stdout, &stderr)
			var projected struct {
				Failure    string `json:"failure"`
				NextAction string `json:"next_action"`
			}
			if decodeErr := json.Unmarshal(stdout.Bytes(), &projected); decodeErr != nil {
				t.Fatalf("decode %q: %v", stdout.String(), decodeErr)
			}
			if code != 1 || projected.Failure != "gateway_operation_interrupted" || projected.NextAction != "inspect_same_profile" {
				t.Fatalf("projected %s/%s/exit%d, want gateway_operation_interrupted/inspect_same_profile/exit1", projected.Failure, projected.NextAction, code)
			}
		})
	}
}

// The status window: once the control owner returns the caller's pure
// interruption, the runtime observation reports it as interrupted, and a
// joined concrete fault still reports unreadable evidence (#220).
func TestGatewayRootContextSnapshotInterruptionProjection(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, test := range []struct {
		name          string
		cause         error
		failure, next string
	}{
		{"pure cancellation", context.Canceled, "gateway_operation_interrupted", "inspect_same_profile"},
		{"pure deadline", context.DeadlineExceeded, "gateway_operation_interrupted", "inspect_same_profile"},
		{"joined unknown observation", errors.Join(pueue.ErrUnknown, context.Canceled), "root_context_evidence_unreadable", "stop_and_report"},
		{"joined close fault", errors.Join(context.Canceled, os.ErrPermission), "root_context_evidence_unreadable", "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			classified := rootContextNativeError(ended, rootContextRuntimeObservationError(ended, test.cause))
			failure, next, code := publicError(classified)
			if code != 1 || failure != test.failure || next != test.next {
				t.Fatalf("%v projected %s/%s/exit%d, want %s/%s/exit1", test.cause, failure, next, code, test.failure, test.next)
			}
		})
	}
}

// Related gap (#220): a pure deadline from an internal bound while this
// observation's own context is live is evidence about the observed resource,
// as the supervisor owner attributes it, not this command's interruption.
func TestGatewayRootContextInternalDeadlineIsEvidenceFailure(t *testing.T) {
	live := t.Context()
	for _, cause := range []error{
		context.DeadlineExceeded,
		context.Canceled,
		&supervisor.RuntimeMaintenanceError{Kind: "task", ID: "candidate", Cause: context.DeadlineExceeded},
	} {
		for name, classified := range map[string]error{
			"runtime observation": rootContextNativeError(live, rootContextRuntimeObservationError(live, cause)),
			"native classifier":   rootContextNativeError(live, cause),
		} {
			if !errors.Is(classified, cause) {
				t.Fatalf("%s lost its cause %v", name, cause)
			}
			failure, next, code := publicError(classified)
			if code != 1 || failure != "root_context_evidence_unreadable" || next != "stop_and_report" {
				t.Fatalf("%s %v projected %s/%s/exit%d, want root_context_evidence_unreadable/stop_and_report/exit1", name, cause, failure, next, code)
			}
		}
	}
}
