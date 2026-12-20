package supervisorfixture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionprobefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspacesupervisor "github.com/hishamkaram/delegation-layer/internal/workspaces/supervisor"
)

// SubmissionLease supplies an extra descriptor only for the prepared add.
// A refused claim leaves the control owner responsible for closing it.
type SubmissionLease struct {
	FailClose bool
	armed     atomic.Bool
	supplied  atomic.Int32
	started   atomic.Bool
}

func (l *SubmissionLease) Observe(event queueprotocol.CommandEvent) {
	if !slices.Contains(event.Argv, "add") {
		return
	}
	switch event.Stage {
	case "entry":
		l.armed.Store(true)
	case "started":
		l.started.Store(true)
	}
}

func (l *SubmissionLease) DuplicateControlLeaseFiles() ([]*os.File, error) {
	if !l.armed.Swap(false) {
		return nil, nil
	}
	file, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	if l.FailClose {
		// A closed duplicate makes the owner's own cleanup return os.ErrClosed.
		if err = file.Close(); err != nil {
			return nil, err
		}
	}
	l.supplied.Add(1)
	return []*os.File{file}, nil
}

func (l *SubmissionLease) RequireRefusedAdd(t *testing.T, err error) {
	t.Helper()
	if l.supplied.Load() != 1 || l.started.Load() {
		t.Fatalf("prepared add leases=%d started=%t, want one refused add", l.supplied.Load(), l.started.Load())
	}
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("lease release changed durable claim evidence: %v", err)
	}
	if l.FailClose && (!errors.Is(err, os.ErrClosed) || !prooferr.DecisionIs(err, task.ErrAlreadySubmitted) || errors.Is(err, queueprotocol.ErrUnknown)) {
		t.Errorf("lost claim suppressed independent lease cleanup: %v", err)
	}
	if !l.FailClose && (errors.Is(err, os.ErrClosed) || prooferr.DecisionIs(err, task.ErrAlreadySubmitted)) {
		t.Errorf("clean lost claim was not recovered: %v", err)
	}
}

func NewTerminalEventInspectionSupervisor(t *testing.T, store *taskdir.Store, evidence supervisorcleanup.InspectionEvidence) (*pueue.Client, *atomic.Int32) {
	client, statusCalls, _ := NewTerminalEventInspectionSupervisorWithEnvironment(t, store, evidence)
	return client, statusCalls
}

func NewTerminalEventInspectionSupervisorWithEnvironment(t *testing.T, store *taskdir.Store, evidence supervisorcleanup.InspectionEvidence, extraEnvironment ...string) (*pueue.Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	return NewTerminalEventInspectionSupervisorWithLauncher(t, store, evidence, nil, extraEnvironment...)
}

func NewTerminalEventInspectionSupervisorWithLauncher(t *testing.T, store *taskdir.Store, evidence supervisorcleanup.InspectionEvidence, launcher func(context.Context, string, string, []string) error, extraEnvironment ...string) (*pueue.Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	return NewTerminalEventInspectionSupervisorWithObserver(t, store, evidence, launcher, nil, extraEnvironment...)
}

func NewTerminalEventInspectionSupervisorWithObserver(t *testing.T, store *taskdir.Store, evidence supervisorcleanup.InspectionEvidence, launcher func(context.Context, string, string, []string) error, observer func(queueprotocol.CommandEvent), extraEnvironment ...string) (*pueue.Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	cleanup := supervisorcleanup.NewCleanup(evidence, workspacesupervisor.InspectPrivateOperation)
	bundle := supervisorfixturepaths.CanonicalTempDir(t)
	clientPath := filepath.Join(bundle, "pueue")
	daemonPath := filepath.Join(bundle, "pueued")
	admissioneventfixture.WriteTerminalEventInspectionSupervisorExecutables(t, clientPath, daemonPath)
	callbackPath := filepath.Join(bundle, "delegate-run")
	// Component consumers call the real Record APIs directly. The fake daemon
	// never executes this selected callback; native callback execution is unproved.
	supervisorfixtureexecutable.WriteExecutable(t, callbackPath, `#!/bin/sh
printf '%s\n' 'component fixture must not execute its terminal callback' >&2
exit 64
`)
	var statusCalls atomic.Int32
	var unfilteredStatusCalls atomic.Int32
	options := pueue.Options{
		ObservationTimeout:              inspectioncontract.AdmissionTimeout,
		PrivateTerminalEventRunner:      supervisorfixturepaths.CanonicalPath(t, callbackPath),
		SuccessfulCleanupAuthorizer:     cleanup.AuthorizeSuccessfulCleanup,
		PrivateTerminalEvidencePreparer: cleanup.PrepareTerminalEvidence,
		PrivateMaintenanceLauncher:      launcher,
		Environment:                     append(os.Environ(), extraEnvironment...),
		Observer: func(event queueprotocol.CommandEvent) {
			if event.Stage == "entry" && slices.Contains(event.Argv, "status") {
				statusCalls.Add(1)
				if !slices.ContainsFunc(event.Argv, admissioneventfixture.TerminalMaintenanceLabelFilter) {
					unfilteredStatusCalls.Add(1)
				}
			}
			if observer != nil {
				observer(event)
			}
		},
	}
	client, err := prepareTerminalEventInspectionSupervisor(t, store, clientPath, daemonPath, options)
	if err != nil {
		t.Fatal(err)
	}
	statusCalls.Store(0)
	unfilteredStatusCalls.Store(0)
	for _, name := range []string{"terminal-event-cleanup-blocked", "terminal-event-removals"} {
		if removeErr := os.Remove(filepath.Join(store.Root, ".supervisor", name)); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			t.Fatal(removeErr)
		}
	}
	return client, &statusCalls, &unfilteredStatusCalls
}

// This setup token permits synchronous publication for one fixture root. It
// never grants daemon Start or Wait and is revoked before the warm client exists.
type terminalEventGenerationSetup struct {
	root   string
	mu     sync.Mutex
	active bool
}

func (g *terminalEventGenerationSetup) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	if ctx == nil {
		return context.Canceled
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if root != g.root || commit == nil {
		return taskfault.ErrIdentityMismatch
	}
	if !g.active {
		return pueue.ErrInfrastructureOwnerRequired
	}
	return commit()
}

func (g *terminalEventGenerationSetup) revoke() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
}

func prepareTerminalEventInspectionSupervisor(t *testing.T, store *taskdir.Store, clientPath, daemonPath string, options pueue.Options) (*pueue.Client, error) {
	t.Helper()
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), options)
	defer cancelControl()
	setup := &terminalEventGenerationSetup{root: store.Root, active: true}
	setupErr := func() (resultErr error) {
		var bootstrap, prepared *pueue.Client
		defer func() {
			resultErr = settleTerminalEventSetupClient(t, bootstrap, resultErr)
			resultErr = settleTerminalEventSetupClient(t, prepared, resultErr)
			setup.revoke()
		}()
		setupOptions := options
		setupOptions.PrivateGenerationGuard = setup
		setupOptions.WaitForPendingClose = true
		bootstrap, resultErr = pueue.BindPrivate(control, clientPath, daemonPath, store.Root, setupOptions)
		if resultErr != nil {
			return resultErr
		}
		if bootstrap == nil {
			return queueprotocol.ErrConfiguration
		}
		admissionprobefixture.ListenSupervisorProbeTestEndpoint(t, bootstrap.Binding().Endpoint)
		prepared, resultErr = supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(control, installation.ExecutableLookup{InitialExecutable: clientPath}, store, setupOptions)
		if resultErr == nil && prepared == nil {
			return queueprotocol.ErrConfiguration
		}
		return resultErr
	}()
	if setupErr != nil {
		return nil, setupErr
	}
	var client *pueue.Client
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	client, err := supervisorprivateadmission.ProbePrivateAdmissionSupervisor(control, store, "", "", options)
	if err != nil {
		return nil, settleTerminalEventSetupClient(t, client, err)
	}
	if client == nil {
		return nil, queueprotocol.ErrConfiguration
	}
	return client, nil
}

func settleTerminalEventSetupClient(t *testing.T, client *pueue.Client, err error) error {
	t.Helper()
	closeErr := client.Close()
	if closeErr != nil {
		t.Errorf("close terminal-event setup client: %v", closeErr)
	}
	err = errors.Join(err, closeErr)
	seen := make(map[*pueue.Pending]bool)
	prooferr.AnyErrorNode(err, func(cause error) bool {
		var inFlight *pueue.InFlightError
		if errors.As(cause, &inFlight) && inFlight != nil && inFlight.Pending != nil && !seen[inFlight.Pending] {
			seen[inFlight.Pending] = true
			<-inFlight.Pending.Done()
		}
		return false
	})
	return err
}

func NewTerminalInspectionCleanupSupervisor(t *testing.T, store *taskdir.Store, evidence supervisorcleanup.InspectionEvidence) (*pueue.Client, string, string) {
	t.Helper()
	cleanup := supervisorcleanup.NewCleanup(evidence, workspacesupervisor.InspectPrivateOperation)
	base := filepath.Join(store.Root, ".supervisor")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(base, "cleanup-pueue")
	statusPath := filepath.Join(base, "cleanup-status.json")
	removals := filepath.Join(base, "cleanup-removals")
	statusQueries := filepath.Join(base, "cleanup-status-queries")
	script := `#!/bin/sh
set -eu
command=''
last=''
for arg in "$@"; do
  last="$arg"
  case "$arg" in
    --version|status|remove|add) command="$arg" ;;
  esac
done
case "$command" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  status) printf '%s\n' "${5-}" >> "$FAKE_STATUS_QUERIES"; cat "$FAKE_STATUS" ;;
  remove) printf '%s\n' "$last" >> "$FAKE_REMOVALS" ;;
  add) printf '%s\n' '9' ;;
  *) exit 64 ;;
esac
`
	if err := os.WriteFile(clientPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := supervisorroot.ConfigPath(store.Root)
	config, err := json.Marshal(map[string]any{
		"shared": map[string]any{
			"pueue_directory":    filepath.Join(base, "data"),
			"runtime_directory":  filepath.Join(base, "run"),
			"unix_socket_path":   filepath.Join(base, "socket"),
			"alias_file":         filepath.Join(base, "aliases"),
			"pid_path":           filepath.Join(base, "pid"),
			"shared_secret_path": filepath.Join(base, "secret"),
			"daemon_cert":        filepath.Join(base, "cert"),
			"daemon_key":         filepath.Join(base, "key"),
		},
		"daemon": map[string]any{
			"shell_command": []string{"/bin/sh", "-c", "{{ pueue_command_string }}"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = pueue.WithBootstrapLock(t.Context(), store.Root, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	options := pueue.Options{
		Environment:                     append(os.Environ(), "FAKE_STATUS="+statusPath, "FAKE_REMOVALS="+removals, "FAKE_STATUS_QUERIES="+statusQueries),
		ObservationTimeout:              5 * time.Second,
		SuccessfulCleanupAuthorizer:     cleanup.AuthorizeSuccessfulCleanup,
		PrivateTerminalEvidencePreparer: cleanup.PrepareTerminalEvidence,
	}
	client, err := pueue.Bind(t.Context(), clientPath, configPath, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return client, removals, statusQueries
}
