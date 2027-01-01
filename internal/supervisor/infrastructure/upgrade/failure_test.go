package upgrade_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

// The report refuses a fact of another kind, so such a fact must not enter it.
func TestFailureFactLeavesOutWhatTheReportCannotCarry(t *testing.T) {
	fact := controlfact.ControlFactError{ResourceKind: "root", ResourceID: "0123456789abcdef0123456789abcdef", FactKind: "evidence_record", Name: ".admission.lock", ReasonCode: "evidence_missing", NextAction: "inspect_evidence"}
	if got := infraupgrade.FailureFact(&fact); got.ReasonCode != "evidence_missing" || got.Validate() != nil {
		t.Fatalf("fact %+v", got)
	}
	refused := controlfact.ControlFactError{ResourceKind: "root", FactKind: "state_root", Name: "root.json", ReasonCode: "state_root_invalid", NextAction: "check_root"}
	if got := infraupgrade.FailureFact(&refused); got != (infraupgrade.UpgradeFailureFact{}) {
		t.Fatalf("fact %+v", got)
	}
}

// A refused state root entry reaches the client, with the longest name that it
// can have, unless another fault stands beside it.
func TestFailureFactCarriesARefusedEntry(t *testing.T) {
	entry := entryrefusal.Entry{RootID: "0123456789abcdef0123456789abcdef", Folder: "workspace-operations", Kind: "workspace operation", Name: strings.Repeat("\x01", 255)}
	refused := entry.Unexpected(nil)
	got := infraupgrade.FailureFact(fmt.Errorf("upgrade: %w", refused))
	if got.Validate() != nil || got.ReasonCode != entryrefusal.Unexpected || !strings.HasPrefix(got.Name, `workspace-operations/\x01`) {
		t.Fatalf("fact %+v", got)
	}
	if got = infraupgrade.FailureFact(errors.Join(refused, io.ErrClosedPipe)); got != (infraupgrade.UpgradeFailureFact{}) {
		t.Fatalf("fact beside another fault %+v", got)
	}
}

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
