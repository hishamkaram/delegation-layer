package restorestream_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"testing/iotest"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restorestream"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestPrivateRestoreFaultClassificationPreservesOperationalCauses(t *testing.T) {
	readFault, closeFault := errors.New("read failed"), errors.New("close failed")
	_, inputFault := restorestream.ReadConfig(t.Context(), iotest.ErrReader(readFault))
	if !errors.Is(inputFault, readFault) {
		t.Fatalf("wrapped read fault missing: %v", inputFault)
	}
	for _, operational := range []error{context.Canceled, context.DeadlineExceeded, &os.PathError{Op: "read", Err: readFault}, inputFault} {
		cause := errors.Join(operational, closeFault)
		for _, kind := range []error{protocol.ErrPrivateRestoreLayout, protocol.ErrPrivateRestoreCorrupt, protocol.ErrPrivateRestorePartial} {
			got := restorestream.Fault(kind, cause)
			if errors.Is(got, kind) || !errors.Is(got, operational) || !errors.Is(got, closeFault) {
				t.Fatalf("operational cause lost or relabeled: %v", got)
			}
		}
	}
}
