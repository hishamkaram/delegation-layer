package reconcile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/repairfixture"

	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	gatewayoutput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/output"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcilefailure"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// probeFakeSupervisorScript answers the version probe and an empty status
// snapshot and logs every command that starts, so a test can prove an
// interrupted probe never ran. PROBE_GATE_COMMAND holds that one command
// running until the PROBE_GATE file exists; PROBE_STATUS_FAIL makes status
// exit nonzero once released.
const probeFakeSupervisorScript = `#!/bin/sh
set -eu
printf '%s\n' "${3-}" >> "$FAKE_LOG"
gate() {
  if [ "${PROBE_GATE_COMMAND-}" = "$1" ]; then
    while [ ! -f "$PROBE_GATE" ]; do sleep 0.01; done
  fi
}
case "${3-}" in
  --version) gate --version; printf '%s\n' 'pueue 4.0.4' ;;
  status)
    gate status
    if [ -n "${PROBE_STATUS_FAIL-}" ]; then exit 1; fi
    printf '%s\n' '{"tasks":{},"groups":{}}'
    ;;
  *) exit 1 ;;
esac
`

type probeFakeSupervisor struct {
	saved   supervisorref.SupervisorRef
	options pueue.Options
	logPath string
	// retain keeps the fixture files when a test could not prove that a
	// command it started has exited.
	retain *atomic.Bool
}

// newProbeFakeSupervisor records a saved binding through the public Bind, as
// a prior successful observation would, then closes that setup client.
func newProbeFakeSupervisor(t *testing.T) probeFakeSupervisor {
	t.Helper()
	rawBase, err := os.MkdirTemp("", "dlg-")
	if err != nil {
		t.Fatal(err)
	}
	retain := &atomic.Bool{}
	t.Cleanup(func() {
		if retain.Load() {
			t.Logf("retaining fake supervisor files while a command may still run: %s", rawBase)
			return
		}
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
	setup, err := pueue.Bind(testcontext.Bounded(t), executable, configPath, options)
	if err != nil {
		// WaitForPendingClose settles any probe the failed setup still owns
		// before the fixture directory is removed.
		t.Fatal(errors.Join(err, setup.CloseAfterPending(err)))
	}
	saved := setup.Binding()
	if err := setup.Close(); err != nil {
		t.Fatal(err)
	}
	return probeFakeSupervisor{saved: saved, options: options, logPath: logPath, retain: retain}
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
	root, _, deps := repairfixture.New(t)
	store := repairfixture.Store(t, root, deps)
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
			if !errors.Is(err, termination.cause) || !prooferr.ContextInterruptionOnly(err) || errors.Is(err, queueprotocol.ErrBinding) || errors.Is(err, reconcilefailure.ErrRootContextEvidence) {
				t.Fatalf("observeRuntime = %v, want only the caller's interruption", err)
			}
			if probes := fake.versionProbes(t) - before; probes != 0 {
				t.Fatalf("interrupted observation started %d version probes", probes)
			}
			// confirmContext classifies the gate result after a clean store close.
			classified := reconcilefailure.Native(ended, err)
			var stdout, stderr bytes.Buffer
			code := gatewayoutput.Present(gatewayreply.Response{Action: "repair-context"}, classified, true, &stdout, &stderr)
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
		{"joined unknown observation", errors.Join(queueprotocol.ErrUnknown, context.Canceled), "root_context_evidence_unreadable", "stop_and_report"},
		{"joined close fault", errors.Join(context.Canceled, os.ErrPermission), "root_context_evidence_unreadable", "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			classified := reconcilefailure.Native(ended, reconcilefailure.Observation(ended, test.cause))
			failure, next, code := gatewayfailure.Project(classified)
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
		&supervisormaintenance.RuntimeMaintenanceError{Kind: "task", ID: "candidate", Cause: context.DeadlineExceeded},
	} {
		for name, classified := range map[string]error{
			"runtime observation": reconcilefailure.Native(live, reconcilefailure.Observation(live, cause)),
			"native classifier":   reconcilefailure.Native(live, cause),
		} {
			if !errors.Is(classified, cause) {
				t.Fatalf("%s lost its cause %v", name, cause)
			}
			failure, next, code := gatewayfailure.Project(classified)
			if code != 1 || failure != "root_context_evidence_unreadable" || next != "stop_and_report" {
				t.Fatalf("%s %v projected %s/%s/exit%d, want root_context_evidence_unreadable/stop_and_report/exit1", name, cause, failure, next, code)
			}
		}
	}
}

// runningGatewayProbe holds one supervisor command running so the test can
// end the caller's context, or let the observation bound expire, while it
// runs. The gate's beforePendingClose seam releases the command only after
// the observation returned and before the client waits for it.
type runningGatewayProbe struct {
	fake    probeFakeSupervisor
	gate    rootContextRuntimeGate
	release func()
	started chan struct{}
}

func newRunningGatewayProbe(t *testing.T, fake probeFakeSupervisor, store *taskdir.Store, command string, observation time.Duration, extra ...string) *runningGatewayProbe {
	t.Helper()
	releasePath := filepath.Join(filepath.Dir(fake.logPath), "release-"+command)
	probe := &runningGatewayProbe{fake: fake, started: make(chan struct{})}
	probe.release = func() {
		if err := os.WriteFile(releasePath, nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	signal := sync.OnceFunc(func() { close(probe.started) })
	options := fake.options
	options.ObservationTimeout = observation
	options.Environment = append(slices.Clone(fake.options.Environment), append([]string{"PROBE_GATE_COMMAND=" + command, "PROBE_GATE=" + releasePath}, extra...)...)
	options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, command) {
			signal()
		}
	}
	probe.gate = rootContextRuntimeGate{store: store, options: options, beforePendingClose: probe.release}
	return probe
}

// observe runs observeRuntime and cancels its context once the gated command
// has started, unless the caller stays live for an observation-bound case.
// observeRuntime returns only after its client waited for every command it
// started, so receiving its result proves closure. Cleanup, registered after
// the fixture's and so run before it, releases the command and retains the
// fixture files when that closure cannot be proven.
func (p *runningGatewayProbe) observe(t *testing.T, ctx context.Context, cancel context.CancelFunc, saved supervisorref.SupervisorRef) error {
	t.Helper()
	done := make(chan error, 1)
	closed := false
	t.Cleanup(func() {
		if cancel != nil {
			cancel()
		}
		p.release()
		if closed {
			return
		}
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			p.fake.retain.Store(true)
			t.Error("repair-context observation did not close its supervisor commands")
		}
	})
	go func() { done <- p.gate.observeRuntime(ctx, saved) }()
	select {
	case <-p.started:
	case err := <-done:
		closed = true
		// An observation-bound case can finish on its own once the command
		// started, so both channels may be ready; select picks either.
		select {
		case <-p.started:
			return err
		default:
		}
		t.Fatalf("observation ended before the gated command started: %v", err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("gated supervisor command did not start")
	}
	if cancel != nil {
		cancel()
	}
	select {
	case err := <-done:
		closed = true
		return err
	case <-time.After(hanglimit.Duration):
		t.Fatal("repair-context observation did not return after its command started")
		return nil
	}
}

func projectRepairContext(t *testing.T, ctx context.Context, err error) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := gatewayoutput.Present(gatewayreply.Response{Action: "repair-context"}, reconcilefailure.Native(ctx, err), true, &stdout, &stderr)
	var projected struct {
		Failure    string `json:"failure"`
		NextAction string `json:"next_action"`
	}
	if decodeErr := json.Unmarshal(stdout.Bytes(), &projected); decodeErr != nil {
		t.Fatalf("decode %q: %v", stdout.String(), decodeErr)
	}
	return projected.Failure, projected.NextAction, code
}

// Regression (#224): a caller cancellation that ends repair-context while the
// saved-binding version probe or the runtime status command is already
// running reports the interruption once that command settles cleanly. An
// observation bound that expired, or a command that settled with a failure,
// still reports unreadable evidence.
func TestGatewayRootContextRunningProbeInterruption(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	store := repairfixture.Store(t, root, deps)
	// The bound must outlast the ungated version probe before a gated status
	// command, so status uses a bound long enough for that probe to finish.
	bounds := map[string]time.Duration{"--version": time.Millisecond, "status": 3 * time.Second}
	for _, command := range []string{"--version", "status"} {
		t.Run(command+" caller canceled", func(t *testing.T) {
			fake := newProbeFakeSupervisor(t)
			probe := newRunningGatewayProbe(t, fake, store, command, time.Hour)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := probe.observe(t, ctx, cancel, fake.saved)
			failure, next, code := projectRepairContext(t, ctx, err)
			if code != 1 || failure != "gateway_operation_interrupted" || next != "inspect_same_profile" {
				t.Fatalf("projected %s/%s/exit%d from %v, want gateway_operation_interrupted/inspect_same_profile/exit1", failure, next, code, err)
			}
		})
		t.Run(command+" observation bound expired", func(t *testing.T) {
			fake := newProbeFakeSupervisor(t)
			probe := newRunningGatewayProbe(t, fake, store, command, bounds[command])
			err := probe.observe(t, t.Context(), nil, fake.saved)
			if failure, next, code := projectRepairContext(t, t.Context(), err); code != 1 || failure != "root_context_evidence_unreadable" || next != "stop_and_report" {
				t.Fatalf("projected %s/%s/exit%d from %v, want root_context_evidence_unreadable/stop_and_report/exit1", failure, next, code, err)
			}
		})
		// The #225 race: the bound detached first, then the caller ended
		// before close. The recorded reason keeps this an observation fault.
		t.Run(command+" bound expired then caller canceled", func(t *testing.T) {
			fake := newProbeFakeSupervisor(t)
			probe := newRunningGatewayProbe(t, fake, store, command, bounds[command])
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			release := probe.gate.beforePendingClose
			probe.gate.beforePendingClose = func() {
				cancel()
				release()
			}
			err := probe.observe(t, ctx, nil, fake.saved)
			if ctx.Err() == nil {
				t.Fatal("caller context was not canceled before close")
			}
			if failure, next, code := projectRepairContext(t, ctx, err); code != 1 || failure != "root_context_evidence_unreadable" || next != "stop_and_report" {
				t.Fatalf("projected %s/%s/exit%d from %v, want root_context_evidence_unreadable/stop_and_report/exit1", failure, next, code, err)
			}
		})
	}
	t.Run("status caller canceled then command failed", func(t *testing.T) {
		fake := newProbeFakeSupervisor(t)
		probe := newRunningGatewayProbe(t, fake, store, "status", time.Hour, "PROBE_STATUS_FAIL=1")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		err := probe.observe(t, ctx, cancel, fake.saved)
		if failure, next, code := projectRepairContext(t, ctx, err); code != 1 || failure != "root_context_evidence_unreadable" || next != "stop_and_report" {
			t.Fatalf("projected %s/%s/exit%d from %v, want root_context_evidence_unreadable/stop_and_report/exit1", failure, next, code, err)
		}
	})
}
