package guardianrun_test

import (
	"errors"
	"os"
	"testing"

	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestOptionalInspectionLifetimeRecordDoesNotIgnoreMarkedDependency(t *testing.T) {
	record, err := guardianrecovery.OptionalRegistration(nil, errors.Join(taskfault.ErrIdentityMismatch, os.ErrNotExist))
	if record != nil {
		t.Fatal("marked dependency fault returned a record")
	}
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("optional registration error = %v, want identity mismatch and os.ErrNotExist", err)
	}
}
