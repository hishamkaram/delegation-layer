package harnesscli

import (
	"path/filepath"
	"testing"

	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/evaluation"
)

func TestNewMainKeepsRecoveryIndependentFromMissingConfig(t *testing.T) {
	m := NewMain(filepath.Join(t.TempDir(), "missing-delegate"))
	if !filepath.IsAbs(m.Dependencies().InitialSupervisorExecutable) {
		t.Fatalf("initial supervisor path=%q", m.Dependencies().InitialSupervisorExecutable)
	}
	if _, err := m.Dependencies().PredicateRegistry().Resolve(evaluation.Predicate().Reference()); err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{TaskID: "0123456789abcdef0123456789abcdef", Provider: fakeprovider.Provider, Mode: fakeprovider.Mode}
	if _, err := m.Dependencies().PrepareProfile(request); err == nil {
		t.Fatal("missing sibling config unexpectedly prepared a profile")
	}
	predecessor := taskspec.TaskRecord{Provider: fakeprovider.Provider, Mode: fakeprovider.Mode}
	successor := taskspec.TaskRecord{Provider: fakeprovider.Provider, Mode: fakeprovider.Mode}
	if err := m.Dependencies().Catalog.ValidateContinuation(predecessor, taskmeta.MetaRecord{}, successor); err != nil {
		t.Fatalf("fixture continuation disappeared from acceptance catalog: %v", err)
	}
}
