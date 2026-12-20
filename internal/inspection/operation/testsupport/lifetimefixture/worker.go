package lifetimefixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func WorkerDigest(t *testing.T, record *lifetimerecord.LifetimeWorkerRecord) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	opfixture.Must(t, err)
	return taskdigest.ComputeSHA256(data)
}

func ExitCode(value int) *int {
	return &value
}
