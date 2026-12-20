package recordfault_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestControlLockFailureNamesFactWithoutChangingAbsence(t *testing.T) {
	for _, unsafeMode := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "unsafe mode"}[unsafeMode], func(t *testing.T) {
			store := storefixture.Open(t, taskdir.InitStore)
			id := strings.Repeat("b", 32)
			dir := filepath.Join(store.Root, "inspections", id)
			testassert.Must(t, os.MkdirAll(dir, 0o700))
			if unsafeMode {
				testassert.Must(t, os.WriteFile(filepath.Join(dir, ".operation.lock"), nil, 0o600))
				testassert.Must(t, os.Chmod(filepath.Join(dir, ".operation.lock"), 0o644))
			}
			control, err := store.OpenInspectionContext(t.Context(), id, false)
			if control != nil {
				testassert.Must(t, control.Close())
				t.Fatal("invalid existing lock was opened")
			}
			var fact *controlfact.ControlFactError
			if !errors.As(err, &fact) || fact.ResourceKind != "inspection" || fact.ResourceID != id || fact.Name != ".operation.lock" {
				t.Fatalf("missing lock fact: %v", err)
			}
			if task.RecordAbsent(err) == unsafeMode {
				t.Fatalf("lock fault changed absence authority: %v", err)
			}
			if unsafeMode && (!errors.Is(err, task.ErrEvidenceFault) || fact.ReasonCode != "evidence_unreadable") {
				t.Fatalf("private-mode violation was not retained: %v", err)
			}
		})
	}
}

func TestControlFactJoinedMissingAndFaultIsUnreadable(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	cause := errors.Join(os.ErrNotExist, os.ErrPermission)
	err := recordfault.Fact(store.Root, store.RootID, filepath.Join(store.Root, "root.json"), cause)
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || fact.ReasonCode != "evidence_unreadable" || task.RecordAbsent(err) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("mixed missing/storage fault was misclassified: %v", err)
	}
}
