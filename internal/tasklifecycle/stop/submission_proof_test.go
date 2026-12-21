package stop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

func TestStopProvesSubmissionLinkedAfterCancellationChecks(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	if _, err := td.InspectDurableContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := td.ReadSubmission(); !task.RecordAbsent(err) {
		t.Fatalf("expected no submission before stop: %v", err)
	}
	if err := os.WriteFile(filepath.Join(td.Dir, "submit.json"), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	request := func() error {
		_, err := Task(t.Context(), store.Root, td, strings.Repeat("7", 32), "user", pueue.Options{}, installation.ExecutableLookup{}, nil)
		return err
	}
	fault := &prooffixture.EveryDirectoryProofFault{}
	store.SetFaultInjector(fault)
	err := request()
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, controlrecord.ErrDuplicateKey) || fault.Proofs() != 1 {
		t.Errorf("late stop refusal after %d proofs: %v", fault.Proofs(), err)
	}
	if err = request(); !errors.Is(err, controlrecord.ErrDuplicateKey) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven stop refusal: %v", err)
	}
}
