package replay_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"testing"
	"time"

	guardianrun "github.com/hishamkaram/delegation-layer/internal/guardian"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/ownerfixture"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// A termination whose Wait the earlier owner never recorded is an open
// closure: the replay is refused, but only after owned recovery runs under
// this lease, never by claiming the lifetime closed.
func TestLifetimeGuardianRefusesTerminalReplayBeforeScopeOrWorkerStart(t *testing.T) {
	for _, ownerKind := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection} {
		t.Run(ownerKind, func(t *testing.T) {
			if reconciles := assertLifetimeGuardianRefusesTerminalReplay(t, ownerKind, nil, task.ErrTerminalTask); reconciles != 1 {
				t.Fatalf("owned recoveries = %d, want 1 for an open closure", reconciles)
			}
		})
	}
}

// A closure the canonical resolver accepts as closed is refused as terminal
// without another owned recovery.
func TestLifetimeGuardianRefusesClosedReplayWithoutRecovery(t *testing.T) {
	for _, ownerKind := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection} {
		t.Run(ownerKind, func(t *testing.T) {
			reconciles := assertLifetimeGuardianRefusesTerminalReplay(t, ownerKind, func(records *guardianrecordfixture.Journal) {
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.ExistingRegistration, script.ExistingTermination, script.ExistingCompletion = guardianrecordfixture.Closed(t, ownerKind)
				})
			}, task.ErrTerminalTask)
			if reconciles != 0 {
				t.Fatalf("owned recoveries = %d, want 0 for a closed closure", reconciles)
			}
		})
	}
}

// Every terminal replay refusal resolves the complete durable evidence, so a
// contradiction beside a termination or a recovered absence is reported as
// the evidence fault it is, never masked as a terminal task (#257).
func TestLifetimeGuardianTerminalReplayReportsContradictoryEvidence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ownerKind string
		seed      func(*guardianrecordfixture.Journal)
	}{
		{name: "termination-beside-foreign-boot-worker", ownerKind: lifetimerecord.LifetimeOwnerTask, seed: func(records *guardianrecordfixture.Journal) {
			records.Configure(func(script *guardianrecordfixture.Script) {
				script.ExistingWorker = &lifetimerecord.LifetimeWorkerRecord{RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID, BootID: "other-boot"}
			})
		}},
		{name: "absence-beside-unlaunched-fence", ownerKind: lifetimerecord.LifetimeOwnerWorkspace, seed: func(records *guardianrecordfixture.Journal) {
			records.Configure(func(script *guardianrecordfixture.Script) {
				script.ExistingTermination = nil
				script.ExistingCompletion = &lifetimerecord.LifetimeWorkerWaitRecord{Result: lifetimerecord.LifetimeWorkerWaitAbsent}
				script.UnlaunchedReadErr = fmt.Errorf("%w: unlaunched fence beside recovered absence", task.ErrEvidenceFault)
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertLifetimeGuardianRefusesTerminalReplay(t, tc.ownerKind, tc.seed, task.ErrEvidenceFault)
		})
	}
}

// A durably refused task launch never hides a lifetime an earlier owner left
// open: the replay is refused, but the open lifetime is reconciled first.
// Without any lifetime evidence the refusal alone is terminal.
func TestLifetimeGuardianRefusedLaunchReplayReconcilesOpenLifetime(t *testing.T) {
	refused := func(records *guardianrecordfixture.Journal) {
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.LaunchRefused = true
		})
	}
	if reconciles := assertLifetimeGuardianRefusesTerminalReplay(t, lifetimerecord.LifetimeOwnerTask, refused, task.ErrTerminalTask); reconciles != 1 {
		t.Fatalf("owned recoveries = %d, want 1 for a refused launch over an open lifetime", reconciles)
	}
	reconciles := assertLifetimeGuardianRefusesTerminalReplay(t, lifetimerecord.LifetimeOwnerTask, func(records *guardianrecordfixture.Journal) {
		refused(records)
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.ExistingRegistration, script.ExistingTermination = nil, nil
		})
	}, task.ErrTerminalTask)
	if reconciles != 0 {
		t.Fatalf("owned recoveries = %d, want 0 for a refused launch without lifetime evidence", reconciles)
	}
}

// A recorded worker decides the lifetime's single worker even before its Wait
// is recorded, so a replay reconciles the lifetime the earlier owner started
// and never starts a second worker.
func TestLifetimeGuardianReplayWithRecordedWorkerNeverStartsAnother(t *testing.T) {
	for _, ownerKind := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection} {
		t.Run(ownerKind, func(t *testing.T) {
			reconciles := assertLifetimeGuardianRefusesTerminalReplay(t, ownerKind, func(records *guardianrecordfixture.Journal) {
				records.Configure(func(script *guardianrecordfixture.Script) {
					script.ExistingTermination = nil
					script.ExistingWorker = &lifetimerecord.LifetimeWorkerRecord{RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID}
				})
			}, task.ErrTerminalTask)
			if reconciles != 1 {
				t.Fatalf("owned recoveries = %d, want 1 for a started worker without its Wait", reconciles)
			}
		})
	}
}

// Replay of every owner kind repeats the lifetime directory barrier under its
// lease before trusting any visible record: evidence an earlier owner linked
// but never made durable is not refused as terminal, nor reconciled.
func TestLifetimeGuardianReplayAcknowledgesEvidenceUnderLease(t *testing.T) {
	for _, ownerKind := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection} {
		t.Run(ownerKind, func(t *testing.T) {
			barrierErr := fmt.Errorf("%w: injected directory barrier failure", prooferr.ErrUncertainDurability)
			var records *guardianrecordfixture.Journal
			reconciles := assertLifetimeGuardianRefusesTerminalReplay(t, ownerKind, func(seeded *guardianrecordfixture.Journal) {
				seeded.Configure(func(script *guardianrecordfixture.Script) {
					script.AcknowledgeErr = barrierErr
				})
				records = seeded
			}, prooferr.ErrUncertainDurability)
			if reconciles != 0 || records.Acknowledgements() != 1 {
				t.Fatalf("replay over unacknowledged evidence: reconciles=%d acknowledgements=%d, want 0/1", reconciles, records.Acknowledgements())
			}
		})
	}
}

// assertLifetimeGuardianRefusesTerminalReplay returns how many owned
// recoveries the refused replay ran.
func assertLifetimeGuardianRefusesTerminalReplay(t *testing.T, ownerKind string, seed func(*guardianrecordfixture.Journal), wantErr error) int {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		if closeErr := serverConn.Close(); closeErr != nil {
			t.Errorf("close server connection: %v", closeErr)
		}
	})
	t.Cleanup(func() {
		if closeErr := clientConn.Close(); closeErr != nil {
			t.Errorf("close client connection: %v", closeErr)
		}
	})
	timeline := &guardiantimeline.Timeline{}
	owner := ownerfixture.New(timeline)
	registration, termination := guardianrecordfixture.Open(t, ownerKind)
	records := guardianrecordfixture.New(guardianrecordfixture.Script{
		Timeline:             timeline,
		ExistingRegistration: registration,
		ExistingTermination:  termination,
	})
	if seed != nil {
		seed(records)
	}
	scopeCalls := 0
	startCalls := 0
	reconciles := 0
	guardian, err := guardianrun.New(guardiansetup.Options{
		RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID,
		OwnerKind: ownerKind, Deadline: time.Now().Add(time.Hour), Records: records,
		AcquireOwner: func(context.Context) (guardiansetup.Owner, error) { return owner, nil },
		ReconcileOwned: func(context.Context) error {
			reconciles++
			return nil
		},
		Worker: exec.Command("unused-lifetime-worker"), Connection: serverConn,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeCalls++
			return nil, errors.New("scope must not be created")
		},
		StartWorker: func(*exec.Cmd) error {
			startCalls++
			return errors.New("worker must not start")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = guardian.Run(t.Context())
	if !errors.Is(err, wantErr) || (!errors.Is(wantErr, task.ErrTerminalTask) && errors.Is(err, task.ErrTerminalTask)) {
		t.Fatalf("Run error = %v, want %v", err, wantErr)
	}
	if scopeCalls != 0 || startCalls != 0 || records.IntentCount() != 0 {
		t.Fatalf("terminal replay created work: scope=%d start=%d intents=%d", scopeCalls, startCalls, records.IntentCount())
	}
	if owner.Releases() != 1 {
		t.Fatalf("owner releases = %d, want 1", owner.Releases())
	}
	return reconciles
}

// A replay whose earlier owner recorded a started worker's unbound Wait but
// stopped before termination is decided: it must start no scope or worker, yet
// reconcile the unfinished lifetime under its lease, as a scope collision
// would, instead of leaving the lifetime open (#249). A termination that cannot
// be read is reported, not hidden behind the refusal.
func TestLifetimeGuardianDecidedReplayReconcilesBeforeRefusing(t *testing.T) {
	reconcileErr := errors.New("owned recovery could not prove the scope empty")
	for _, tc := range []decidedReplayCase{
		{name: "reconciled", ownerKind: lifetimerecord.LifetimeOwnerTask, wantErr: task.ErrTerminalTask, wantReconciles: 1},
		// The lifetime stays open, so a failed recovery is reported as itself.
		{name: "reconcile-failure", ownerKind: lifetimerecord.LifetimeOwnerTask, reconcileErr: reconcileErr, wantErr: reconcileErr, wantReconciles: 1, wantNotTerminal: true},
		{name: "unreadable-termination", ownerKind: lifetimerecord.LifetimeOwnerTask, terminationErr: taskfault.ErrIdentityMismatch, wantErr: taskfault.ErrIdentityMismatch},
		// An auxiliary journal's unlaunched fence is validated before any
		// reconciliation, so a corrupt fence is reported, never closed over.
		{name: "corrupt-auxiliary-fence", ownerKind: lifetimerecord.LifetimeOwnerWorkspace, unlaunchedErr: task.ErrEvidenceFault, wantErr: task.ErrEvidenceFault},
		// A durable Wait and termination are terminal only when the canonical
		// resolver accepts the complete evidence. Here the Wait binds no
		// registration, so the contradiction is reported (#257).
		{name: "unresolvable-terminal-evidence", ownerKind: lifetimerecord.LifetimeOwnerTask, terminated: true, wantErr: task.ErrEvidenceFault, wantNotTerminal: true},
		// Owned recovery that finds contradictory evidence reports it as
		// itself, not as a terminal refusal.
		{name: "reconcile-evidence-fault", ownerKind: lifetimerecord.LifetimeOwnerTask, reconcileErr: fmt.Errorf("%w: intent mismatch", task.ErrEvidenceFault), wantErr: task.ErrEvidenceFault, wantReconciles: 1, wantNotTerminal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertLifetimeGuardianDecidedReplay(t, tc)
		})
	}
}

type decidedReplayCase struct {
	name            string
	ownerKind       string
	reconcileErr    error
	terminationErr  error
	unlaunchedErr   error
	terminated      bool
	wantErr         error
	wantReconciles  int
	wantNotTerminal bool
}

func assertLifetimeGuardianDecidedReplay(t *testing.T, tc decidedReplayCase) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		if closeErr := errors.Join(serverConn.Close(), clientConn.Close()); closeErr != nil {
			t.Errorf("close connections: %v", closeErr)
		}
	})
	timeline := &guardiantimeline.Timeline{}
	owner := ownerfixture.New(timeline)
	exitCode := 1
	records := guardianrecordfixture.New(guardianrecordfixture.Script{
		Timeline:           timeline,
		TerminationReadErr: tc.terminationErr,
		UnlaunchedReadErr:  tc.unlaunchedErr,
		ExistingCompletion: &lifetimerecord.LifetimeWorkerWaitRecord{ChildPID: 303, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode},
	})
	if tc.terminated {
		records.Configure(func(script *guardianrecordfixture.Script) {
			script.ExistingTermination = &lifetimerecord.LifetimeTerminationRecord{ScopeEmpty: true}
		})
	}
	reconciles, scopeCalls, startCalls := 0, 0, 0
	guardian, err := guardianrun.New(guardiansetup.Options{
		RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID,
		OwnerKind: tc.ownerKind, Deadline: time.Now().Add(time.Hour), Records: records,
		AcquireOwner: func(context.Context) (guardiansetup.Owner, error) { return owner, nil },
		ReconcileOwned: func(context.Context) error {
			reconciles++
			return tc.reconcileErr
		},
		Worker: exec.Command("unused-lifetime-worker"), Connection: serverConn,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeCalls++
			return nil, errors.New("scope must not be created")
		},
		StartWorker: func(*exec.Cmd) error {
			startCalls++
			return errors.New("worker must not start")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = guardian.Run(t.Context())
	if !errors.Is(err, tc.wantErr) || (tc.wantNotTerminal && errors.Is(err, task.ErrTerminalTask)) {
		t.Fatalf("Run error = %v, want %v", err, tc.wantErr)
	}
	if reconciles != tc.wantReconciles || scopeCalls != 0 || startCalls != 0 || owner.Releases() != 1 {
		t.Fatalf("decided replay: reconciles=%d scope=%d start=%d releases=%d, want %d/0/0/1", reconciles, scopeCalls, startCalls, owner.Releases(), tc.wantReconciles)
	}
}
