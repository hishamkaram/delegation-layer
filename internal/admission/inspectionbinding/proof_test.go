package inspectionbinding

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func runtimeOnlyCandidate(t *testing.T, record inspectioncontract.RequestRecord) (taskspec.TaskRecord, providerinspection.InspectionDefinition) {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{CanonicalCwd: directory}
	digest := taskdigest.ComputeSHA256([]byte("runtime provider"))
	// The journal binds no provider environment; a definition declares its
	// empty environment explicitly.
	environment := append([]string{}, record.Binding.Environment...)
	definition := providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: "/fake/provider", ExecutableSHA256: digest,
		Directory: request.CanonicalCwd, Environment: environment, OutputLimit: providerinspection.MaxInspectionOutput,
		Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/fake/provider", ExecutableSHA256: digest, Directory: request.CanonicalCwd, Environment: environment, RequiredFlags: []string{"--fixture"}},
	}
	if !definition.RuntimeOnly() {
		t.Fatal("fixture definition is not runtime-only")
	}
	return request, definition
}

// The same holds where an admission check consumes a missing completion: a
// runtime candidate and a worker success observation.
func TestInspectionAdmissionChecksKeepAnUnprovenAbsenceUncertain(t *testing.T) {
	t.Run("runtime candidate", func(t *testing.T) {
		store, operation, _ := prooffixture.Incomplete(t)
		record := operation.Request()
		request, definition := runtimeOnlyCandidate(t, record)
		changed := taskdigest.ComputeSHA256([]byte("changed definition"))
		// Only the completion read's proof fails: a later historical read
		// that proves must not turn the unproven absence into a refusal.
		store.SetFaultInjector(&prooffixture.DirectoryFault{Fail: 1})
		err := validateRuntimeInspectionCandidate(t.Context(), operation, record, request, definition, changed)
		store.SetFaultInjector(nil)
		prooffixture.RequireUncertainOnly(t, err)
		if err := validateRuntimeInspectionCandidate(t.Context(), operation, record, request, definition, changed); err != nil {
			t.Fatalf("runtime candidate retry = %v; want the proven markerless journal accepted", err)
		}
	})
}

// A runtime definition changed under an older journal is checked against the
// sealed proof's provider identity. A failed proof of that history is the
// uncertainty a retry resolves, never a definition mismatch.
func TestHistoricalRuntimeDefinitionKeepsAFailedProofUncertain(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultEligible, true)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	record := operation.Request()
	request, definition := runtimeOnlyCandidate(t, record)
	changed := taskdigest.ComputeSHA256([]byte("changed definition"))
	allow := prooffixture.ProofsOf(t, store, func() error {
		_, _, err := operation.ReadCompletedContext(t.Context())
		return err
	})
	clear := prooffixture.FailProofs(t, store, allow)
	prooffixture.RequireUncertainOnly(t, validateRuntimeInspectionCandidate(t.Context(), operation, record, request, definition, changed))
	clear()
	if err := validateRuntimeInspectionCandidate(t.Context(), operation, record, request, definition, changed); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("runtime candidate retry = %v; want the proven history refused as an evidence fault", err)
	}
}
