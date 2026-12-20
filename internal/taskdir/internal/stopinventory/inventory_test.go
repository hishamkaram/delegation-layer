package stopinventory

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func TestStopInspectionBoundsEntriesAndEncodedBytes(t *testing.T) {
	ids := New()
	for i := 0; i < MaxStopRecords; i++ {
		id := fmt.Sprintf("%032x", i)
		if err := ids.Add(id + RequestSuffix); err != nil {
			t.Fatalf("request %d rejected before cap: %v", i, err)
		}
	}
	if err := ids.Add(fmt.Sprintf("%032x", MaxStopRecords) + RequestSuffix); !errors.Is(err, ErrStopInspectionLimit) {
		t.Fatalf("request cap not enforced: %v", err)
	}

	budget := Budget{}
	data := make([]byte, controlrecord.MaxControlRecordSize)
	for i := 0; i < MaxStopInspectionBytes/controlrecord.MaxControlRecordSize; i++ {
		if err := budget.Reserve(data); err != nil {
			t.Fatalf("encoded-byte budget rejected boundary record %d: %v", i, err)
		}
	}
	if err := budget.Reserve(data); !errors.Is(err, ErrStopInspectionLimit) {
		t.Fatalf("encoded-byte budget not enforced: %v", err)
	}
}
