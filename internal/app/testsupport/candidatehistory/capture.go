package candidatehistory

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/selectorproof"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Hook kinds name the production preparation hook that produced a capture.
const (
	hookExisting  = "existing"
	hookSuccessor = "successor"
)

// candidateCapture is one candidate returned by a wrapped production hook,
// with the hook kind and the task the hook was asked to prepare.
type candidateCapture struct {
	hook      string
	taskID    string
	candidate providercandidate.ProfileCandidate
}

type Log struct {
	captures []candidateCapture
	// successorHook records whether the production registration declares its
	// own PrepareSuccessor; a fallback-only registration is never given one.
	successorHook bool
}

// Catalog wraps the production registration so the test sees every
// candidate the continuation prepares, without replacing its behavior. It
// observes the registration's own PrepareExisting and, only when the
// registration already declares one, its own PrepareSuccessor.
func (f *Log) Catalog(t *testing.T, testCase recordedcase.Case) commonprovider.Catalog {
	t.Helper()
	registration, err := testCase.Catalog(t).Lookup(testCase.Provider)
	if err != nil {
		t.Fatal(err)
	}
	registration.PrepareExisting = f.capture(hookExisting, registration.PrepareExisting)
	if registration.PrepareSuccessor != nil {
		f.successorHook = true
		registration.PrepareSuccessor = f.capture(hookSuccessor, registration.PrepareSuccessor)
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

// capture returns prepare unchanged in behavior and records what it returns.
func (f *Log) capture(hook string, prepare providercandidate.PrepareExistingCandidate) providercandidate.PrepareExistingCandidate {
	return func(request taskspec.TaskRecord, meta metarecord.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		candidate, err := prepare(request, meta, environment)
		if err == nil {
			f.captures = append(f.captures, candidateCapture{hook: hook, taskID: request.TaskID, candidate: candidate})
		}
		return candidate, err
	}
}

// Admission freezes the command's own captures before the worker reconstruction.
type Admission struct {
	captures      []candidateCapture
	successorHook bool
}

func (f *Log) Admission() Admission {
	return Admission{captures: slices.Clone(f.captures), successorHook: f.successorHook}
}

// RequireHook requires the command's own admission of the new
// successor to have reached the real hook that prepares it: the registration's
// PrepareSuccessor when it declares one, otherwise the PrepareExisting hook its
// fallback reconstructs through. A fallback-only registration never sees a
// successor-kind capture.
func (f Admission) RequireHook(t *testing.T, successorID string) {
	t.Helper()
	want := hookExisting
	if f.successorHook {
		want = hookSuccessor
	}
	reached, wrongKind := 0, 0
	for _, capture := range f.captures {
		switch {
		case capture.taskID == successorID && capture.hook == want:
			reached++
		case capture.hook == hookSuccessor && !f.successorHook:
			wrongKind++
		}
	}
	if reached == 0 || wrongKind != 0 {
		t.Fatalf("admission of the new successor reached its %s hook %d times (successor hook declared: %t, %d captures, %d unexpected successor-kind)",
			want, reached, f.successorHook, len(f.captures), wrongKind)
	}
}

// RequireReconstructed requires every prepared candidate to carry
// the launch scope recorded by the task it was prepared for: the new
// successor's static validation, creation, and rebuild share its own caller
// scope, and any predecessor reconstruction keeps the predecessor's.
func (f *Log) RequireReconstructed(t *testing.T, records map[string]*metarecord.MetaRecord) {
	t.Helper()
	if len(f.captures) == 0 {
		t.Fatal("the continuation never prepared the provider candidate")
	}
	executables := map[string]string{}
	for index, capture := range f.captures {
		meta, ok := records[capture.taskID]
		if !ok {
			t.Fatalf("%s candidate %d prepared an unexpected task", capture.hook, index)
		}
		inspection := capture.candidate.Inspection
		if !slices.Equal(inspection.Environment, meta.Environment) {
			t.Fatalf("%s candidate %d inspection environment %s want its task's recorded %s", capture.hook, index, selectorproof.Count(inspection.Environment), selectorproof.Count(meta.Environment))
		}
		if !slices.Equal(capture.candidate.WritableRoots, meta.EffectiveConfig.Policy.WritableRoots) {
			t.Fatalf("%s candidate %d writable roots %s want its task's recorded %s", capture.hook, index, selectorproof.Count(capture.candidate.WritableRoots), selectorproof.Count(meta.EffectiveConfig.Policy.WritableRoots))
		}
		if previous, seen := executables[capture.taskID]; seen && previous != inspection.Executable {
			t.Fatalf("%s candidate %d executable differs from an earlier candidate of the same task", capture.hook, index)
		}
		executables[capture.taskID] = inspection.Executable
	}
}
