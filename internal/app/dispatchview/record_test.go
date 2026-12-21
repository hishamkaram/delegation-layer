package dispatchview

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
)

func TestDispatchTaskRecordLookupIsConservativeForExplicitIDs(t *testing.T) {
	tests := []struct {
		name       string
		taskID     string
		exists     bool
		lookupErr  error
		wantRecord string
	}{
		{name: "generated id absent", wantRecord: "not_created"},
		{name: "explicit id absent", taskID: "task-id", wantRecord: "unknown"},
		{name: "lookup failed", lookupErr: errors.New("lookup failed"), wantRecord: "unknown"},
		{name: "record exists", taskID: "task-id", exists: true, wantRecord: "created"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Record(dispatchresult.DispatchRecordLookup(test.taskID, test.exists, test.lookupErr)); got != test.wantRecord {
				t.Fatalf("task record state=%q, want %q", got, test.wantRecord)
			}
		})
	}
}
