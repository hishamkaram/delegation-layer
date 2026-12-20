package upgrade_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestUpgradeClientFailureErrorClassifiesTypedCauses(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{{context.Canceled, "canceled"}, {context.DeadlineExceeded, "deadline"}, {infraorigin.ErrIdentity, "identity"}, {infraprotocol.ErrOwnerIncompatible, "protocol"}, {io.EOF, "transport"}, {io.ErrShortWrite, "transport"}, {&net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED}, "transport"}, {&os.PathError{Op: "lstat", Path: "/private/missing", Err: syscall.ENOENT}, "operational"}, {errors.New("deadline exceeded /private/path"), "operational"}} {
		err := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientOwnerProbe, false, tc.cause)
		var failure *infraupgrade.UpgradeClientFailureError
		if !errors.As(err, &failure) || failure.CauseCategory() != tc.want || !errors.Is(err, tc.cause) {
			t.Fatalf("classification: %s %v", tc.want, err)
		}
		if !errors.Is(infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientEstablishment, false, err), err) {
			t.Fatal("outer wrapper degraded edge")
		}
	}
}
