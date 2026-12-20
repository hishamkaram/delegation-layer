package prooffixture

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

func AssertEvents(t *testing.T, fault *VerificationFault, want []string) {
	t.Helper()
	if fault.Stages != 0 || !slices.Equal(fault.Barriers, want) {
		t.Fatalf("verification persistence events: stages=%d barriers=%v; want stages=0 barriers=%v", fault.Stages, fault.Barriers, want)
	}
}

type VerificationFault struct {
	faultfixture.BaseFaultInjector
	Stages     int
	Barriers   []string
	FailAt     string
	Failure    error
	CleanupErr error
}

func (f *VerificationFault) OnBeforeStageCreate(_, _ string) error {
	f.Stages++
	return nil
}

func (f *VerificationFault) OnDirBarrier(path string) error {
	return f.barrier("directory", path)
}

func (f *VerificationFault) OnParentDirBarrier(path string) error {
	return f.barrier("parent", path)
}

func (f *VerificationFault) barrier(kind, path string) error {
	f.Barriers = append(f.Barriers, kind+":"+path)
	if f.FailAt == kind {
		return f.Failure
	}
	return nil
}

func (f *VerificationFault) OnCleanupUnlink(_ string) error {
	return f.CleanupErr
}
