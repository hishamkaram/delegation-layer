package queuecleanup_test

import (
	"context"
	"errors"
	"os"
	"testing"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPrivateInspectionAuthorizationCannotPublishItsOwnExitProof(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	plan, err := queuecleanup.AuthorizeSuccessful(t.Context(), store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	if err != nil || len(plan.RemoveIDs) != 0 {
		t.Fatalf("authorization accepted an unprepared inspection: plan=%+v err=%v", plan, err)
	}
	if _, _, err = operation.ReadWorkerResultContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("authorization published its own worker observation: %v", err)
	}
}

func TestPrivateInspectionPreparationDoesNotWaitForLiveLifetimeOwner(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(t, inspectioncontract.ResultUnavailable, false, false, metarecord.RunnerOwnershipManaged)
	admissionlifetimefixture.RecordInspectionLifetimeRegistration(t, operation, admissionlifetimefixture.InspectionRecoveryBootID(t), lifetimerecord.LifetimeAssuranceCooperative)
	_, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err = queuecleanup.PrepareTerminal(ctx, store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job}); err != nil {
		t.Fatalf("preparation waited on a live guardian: %v", err)
	}
	if _, err = operation.ReadLifetimeWorkerWaitContext(ctx); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("live guardian received a fabricated completion: %v", err)
	}
	plan, err := queuecleanup.AuthorizeSuccessful(ctx, store.Root, operation.Request().Binding.Supervisor, []queuestatus.Job{job})
	if err != nil || len(plan.RemoveIDs) != 0 {
		t.Fatalf("live guardian row authorized: %+v, %v", plan, err)
	}
}

func TestPrivateInspectionPreparationRejectsDuplicateAndReusedRows(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(map[bool]string{false: "reused-numeric-id", true: "duplicate-label"}[duplicate], func(t *testing.T) {
			store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
			changed := job
			changed.ID++
			jobs := []queuestatus.Job{changed}
			if duplicate {
				jobs = append(jobs, job)
			}
			if err := queuecleanup.PrepareTerminal(t.Context(), store.Root, operation.Request().Binding.Supervisor, jobs); err != nil {
				t.Fatal(err)
			}
			if _, _, err := operation.ReadWorkerResultContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ambiguous snapshot published exit authority: %v", err)
			}
		})
	}
}
