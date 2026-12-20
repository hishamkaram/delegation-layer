package task_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestTypedValidators(t *testing.T) {
	validHex32 := "0123456789abcdef0123456789abcdef"
	validHex64 := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testRootRecordValidator(t, validHex32)
	testTaskRecordValidator(t, validHex32, validHex64)
	testProviderExitRecordValidator(t, validHex32, validHex64)
	testOutcomeRecordValidator(t, validHex32, validHex64)
}

func testRootRecordValidator(t *testing.T, validHex32 string) {
	t.Helper()
	rootRec := &rootrecord.RootRecord{
		SchemaVersion: 1,
		RootID:        validHex32,
		CreatedAt:     "2026-09-13T00:00:00Z",
	}
	if err := rootrecord.ValidateRootRecord(rootRec); err != nil {
		t.Errorf("valid root record rejected: %v", err)
	}
	badRoot := *rootRec
	badRoot.SchemaVersion = 999
	if err := rootrecord.ValidateRootRecord(&badRoot); !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Errorf("expected ErrUnsupportedSchema, got: %v", err)
	}
}

func testTaskRecordValidator(t *testing.T, validHex32, validHex64 string) {
	t.Helper()
	taskRec := &taskspec.TaskRecord{
		SchemaVersion:   1,
		RootID:          validHex32,
		TaskID:          validHex32,
		Provider:        "antigravity:print",
		Mode:            "workspace-write",
		CanonicalCwd:    "/fixture/workspace",
		RequestedConfig: taskrequest.TaskConfig{Permission: "workspace-write", Budget: "1µs"},
		BudgetNanos:     1000,
		BriefSHA256:     validHex64,
		BriefLength:     42,
	}
	if err := taskspec.ValidateTaskRecord(taskRec); err != nil {
		t.Errorf("valid task record rejected: %v", err)
	}
	badTask := *taskRec
	badTask.BudgetNanos = 0
	if err := taskspec.ValidateTaskRecord(&badTask); err == nil {
		t.Errorf("expected error for zero budget, got nil")
	}
}

func testProviderExitRecordValidator(t *testing.T, validHex32, validHex64 string) {
	t.Helper()
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 10, SHA256: validHex64},
		{Path: "raw/stdout", Size: 20, SHA256: validHex64},
	}
	mBytes, mErr := controlrecord.MarshalCanonical(manifest)
	if mErr != nil {
		t.Fatal(mErr)
	}
	exitRec := &exitrecord.ProviderExitRecord{
		SchemaVersion:   1,
		RootID:          validHex32,
		TaskID:          validHex32,
		SpecSHA256:      validHex64,
		MetaSHA256:      validHex64,
		InvocationState: exitrecord.InvocationStarted,
		ExitCode:        0,
		Predicate:       predicateref.FixturePredicateRef(),
		ClosedAt:        "2026-09-13T00:00:00Z",
		RawManifest:     manifest,
		ManifestSHA256:  taskdigest.ComputeSHA256(mBytes),
	}
	if err := exitrecord.ValidateProviderExitRecord(exitRec); err != nil {
		t.Errorf("valid exit record rejected: %v", err)
	}

	// Unsorted manifest
	unsortedManifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stdout", Size: 20, SHA256: validHex64},
		{Path: "raw/stderr", Size: 10, SHA256: validHex64},
	}
	umBytes, umErr := controlrecord.MarshalCanonical(unsortedManifest)
	if umErr != nil {
		t.Fatal(umErr)
	}
	badExit := *exitRec
	badExit.RawManifest = unsortedManifest
	badExit.ManifestSHA256 = taskdigest.ComputeSHA256(umBytes)
	if err := exitrecord.ValidateProviderExitRecord(&badExit); !errors.Is(err, task.ErrEvidenceFault) {
		t.Errorf("expected ErrEvidenceFault for unsorted manifest, got: %v", err)
	}
}

func testOutcomeRecordValidator(t *testing.T, validHex32, validHex64 string) {
	t.Helper()
	outcomeRec := &taskoutcome.OutcomeRecord{
		SchemaVersion:  1,
		RootID:         validHex32,
		TaskID:         validHex32,
		SpecSHA256:     validHex64,
		MetaSHA256:     validHex64,
		Verdict:        task.VerdictCommitted,
		EvidenceSHA256: validHex64,
		Predicate:      predicateref.FixturePredicateRef(),
		Payload: taskpayload.PayloadDescriptor{
			Basename: "result.txt",
			Length:   10,
			SHA256:   validHex64,
		},
	}
	if err := taskoutcome.ValidateOutcomeRecord(outcomeRec); err != nil {
		t.Errorf("valid outcome rejected: %v", err)
	}
	badOutcome := *outcomeRec
	badOutcome.Payload.Basename = "wrong.txt"
	if err := taskoutcome.ValidateOutcomeRecord(&badOutcome); !errors.Is(err, task.ErrInvariantFault) {
		t.Errorf("expected ErrInvariantFault for mismatched basename, got: %v", err)
	}
}
