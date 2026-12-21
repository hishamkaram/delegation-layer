package taskdir

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/treefixture"
)

func TestNativeTaskReadUsesRootGuardWithoutGatewayOrigin(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	root := connectorfixture.Enable(t, store)
	td := executionfixture.WithAnswer(t, store.RootID, store.CreateTask, "native local output")
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	before := treefixture.Snapshot(t, store.Root)
	guard, err := reader.BorrowNativeReadContext(t.Context(), root)
	testassert.Must(t, err)
	records, err := reader.ReadTaskReadRecords(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if records.Request.Origin != nil || records.Request.TaskID != td.TaskID || records.Meta.TaskID != td.TaskID || records.SpecSHA256 == "" || records.MetaSHA256 == "" {
		t.Fatalf("local task read forged attribution or lost validated identity: %+v", records)
	}
	_, err = reader.ReadTaskOutputActivity(t.Context(), td.TaskID)
	testassert.Must(t, err)
	interaction, err := reader.ReadTaskInteractionState(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if interaction != nil {
		t.Fatal("noninteractive task acquired interaction state")
	}
	testassert.Must(t, guard.Validate(t.Context()))
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("local read created task or origin records")
	}
	_, err = reader.BorrowNativeReadContext(t.Context(), strings.Repeat("a", 64))
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong root guard accepted: %v", err)
	}
}
