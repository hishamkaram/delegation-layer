package preparation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scopefixture"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

// Preparation forwards its stage cleanup reporter to inspection admission:
// a preparation whose submission matched its queue row, with the receipt's
// staged file left behind, delivers that fault to the reporter it was given.
func TestPreparationForwardsItsStageCleanupReporterToInspectionAdmission(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	supervisor, _ := admissionterminalfixture.NewSupervisor(t, store)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, store, supervisor, ctx)
	runner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runner, err = filepath.EvalSymlinks(runner); err != nil {
		t.Fatal(err)
	}
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	candidate := scopefixture.Candidate(request)
	environment := []string{"PATH=" + os.Getenv("PATH")}

	fault := &queuefixture.ReceiptCleanupFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	var reported []error
	options := PreparationOptions{
		Profiles:   admissionprofile.NewProfiles(staticCandidateSource{candidate: candidate}, nil, environment),
		Supervisor: supervisorconfiguration.AdmissionOptions{Environment: environment},
		// The submission's report is all this test needs: the worker never
		// runs, so stop waiting for it once the report arrives.
		ReportStageCleanup: func(err error) {
			reported = append(reported, err)
			cancel()
		},
	}
	selection := supervisorconfiguration.AdmissionSelection{Runner: runner, RunnerOwnership: taskmeta.RunnerOwnershipCustom}
	_, _, err = finalizeInspection(ctx, selection, options, store, request, candidate, supervisor)
	store.SetFaultInjector(nil)
	if !fault.Failed {
		t.Fatalf("preparation never reached the receipt's staged cleanup: %v", err)
	}
	if len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) {
		t.Fatalf("preparation reported stage cleanup faults %v (admission %v); want one ErrStageCleanup through its own reporter", reported, err)
	}
}
