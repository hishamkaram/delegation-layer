package priorresolution

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/submissionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

func TestPredecessorResolutionProvesEarlyRefusals(t *testing.T) {
	for _, reason := range []string{"submit.json", "provider.ref.json", "provider mismatch", "successor cwd", "missing registration", "absent"} {
		t.Run(reason, func(t *testing.T) { checkPredecessorRefusal(t, reason) })
	}
}

func predecessorRefusalFixture(t *testing.T, store *taskdir.Store, reason string) (string, taskspec.TaskRecord, error) {
	t.Helper()
	var prior *taskspec.PriorSession
	if reason == "provider mismatch" || reason == "successor cwd" || reason == "missing registration" {
		prior = &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "recorded-session", PredecessorTaskID: strings.Repeat("d", 32)}
	}
	td, req := testsupport.NewAppTaskInStore(t, store, strings.Repeat("c", 32), false, prior)
	next := *req
	next.TaskID = strings.Repeat("b", 32)
	want := controlrecord.ErrDuplicateKey
	switch reason {
	case "provider mismatch":
		next.Provider = "codex:exec"
		want = taskfault.ErrIdentityMismatch
	case "successor cwd":
		next.ConnectorContext = &taskconnector.ConnectorContext{
			RootToken:           strings.Repeat("a", 64),
			Project:             taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: filepath.Join(t.TempDir(), "project")},
			WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: "approved-workspace", RelativeProject: "project"},
		}
		want = taskfault.ErrIdentityMismatch
	case "missing registration":
		want = config.ErrUnsupportedProvider
	case "absent":
		want = sessionref.ErrPredecessorSessionAbsent
	default:
		if err := os.WriteFile(filepath.Join(td.Dir, reason), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return td.TaskID, next, want
}

func checkPredecessorRefusal(t *testing.T, reason string) {
	t.Helper()
	store := storefixture.NewStore(t)
	id, next, want := predecessorRefusalFixture(t, store, reason)
	resolve := func() error {
		got, err := ResolvePredecessorContext(t.Context(), store, PredecessorOptions{}, next, id)
		if got != nil {
			t.Fatalf("resolved disputed predecessor: %+v", got)
		}
		return err
	}
	fault := &prooffixture.EveryDirectoryProofFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := resolve()
	if reason == "absent" || reason == "successor cwd" || reason == "missing registration" {
		if !errors.Is(err, want) || fault.Proofs() != 0 {
			t.Fatalf("independent refusal = %v with %d proofs", err, fault.Proofs())
		}
	} else if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) || fault.Proofs() != 1 {
		t.Errorf("unproven refusal = %v with %d proofs", err, fault.Proofs())
	}
	store.SetFaultInjector(nil)
	if err = resolve(); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven refusal = %v, want %v", err, want)
	}
}

// A successor is admitted on a predecessor submission only when the proof of
// the predecessor directory covers it. A submission linked after the records
// were read is not acted on by this pass: no queue repair runs on it and the
// predecessor is reported as unsubmitted.
func TestPredecessorResolutionActsOnlyOnASubmissionItsProofCovers(t *testing.T) {
	store, td, request := testsupport.NewAppTestTask(t, false)
	t.Cleanup(func() { testsupport.CloseAppTestTask(t, store, td) })
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := store.OpenTask(td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	permit, err := publisher.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(td.Dir, "submit.json")
	record, err := os.ReadFile(path)
	if err = errors.Join(err, permit.Release(), publisher.Close()); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}

	late := submissionfixture.DuringProof(td.Dir, record)
	store.SetFaultInjector(late)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	handedOff, submitted, err := preparePredecessorResolution(t.Context(), store, td, request, meta, supervisorconfiguration.AdmissionOptions{})
	if !late.Linked() || late.Err() != nil {
		t.Fatalf("the late submission was not linked during the proof: linked=%t err=%v", late.Linked(), late.Err())
	}
	if err != nil || handedOff || submitted {
		t.Fatalf("resolution acted on a submission its proof did not cover: handedOff=%t submitted=%t err=%v", handedOff, submitted, err)
	}
}
