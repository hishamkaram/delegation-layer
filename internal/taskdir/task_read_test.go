package taskdir

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestNativeTaskReadUsesRootGuardWithoutGatewayOrigin(t *testing.T) {
	store := testStore(t)
	root := enableConnectorFixture(t, store)
	td := sealedTask(t, store, "native local output")
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	must(t, err)
	t.Cleanup(func() { must(t, reader.Close()) })
	before := existingControlTree(t, store.Root)
	guard, err := reader.BorrowNativeReadContext(t.Context(), root)
	must(t, err)
	records, err := reader.ReadTaskReadRecords(t.Context(), td.TaskID)
	must(t, err)
	if records.Request.Origin != nil || records.Request.TaskID != td.TaskID || records.Meta.TaskID != td.TaskID || records.SpecSHA256 == "" || records.MetaSHA256 == "" {
		t.Fatalf("local task read forged attribution or lost validated identity: %+v", records)
	}
	_, err = reader.ReadTaskOutputActivity(t.Context(), td.TaskID)
	must(t, err)
	interaction, err := reader.ReadTaskInteractionState(t.Context(), td.TaskID)
	must(t, err)
	if interaction != nil {
		t.Fatal("noninteractive task acquired interaction state")
	}
	must(t, guard.Validate(t.Context()))
	if after := existingControlTree(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("local read created task or origin records")
	}
	_, err = reader.BorrowNativeReadContext(t.Context(), strings.Repeat("a", 64))
	if !errors.Is(err, task.ErrIdentityMismatch) {
		t.Fatalf("wrong root guard accepted: %v", err)
	}
}
