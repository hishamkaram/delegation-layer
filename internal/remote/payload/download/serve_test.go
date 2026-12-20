package download

import (
	"context"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestDownloadInterruptedRequestReadIsNotAnIdentityMismatch(t *testing.T) {
	store, _, record := lifecyclefixture.NewAppTestTask(t, false)
	reader := taskfixture.Reader(t, store)
	request := remoteprotocol.Request{
		Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Download, Root: store.Root,
		TaskID: record.TaskID, IntentSHA256: taskdigest.ComputeSHA256([]byte("other intent")), Transfer: &remoteprotocol.TransferRequest{Selector: "payload"},
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := Download(ctx, reader, request, remoteprotocol.Response{})
	if result.Failure == nil || result.Failure.Code != "evidence_unavailable" || !strings.Contains(result.Failure.Message, context.Canceled.Error()) || result.Transfer != nil || len(result.Data) != 0 {
		t.Fatalf("interrupted binding read = %+v; want cancellation without identity or bytes", result.Failure)
	}
	result = Download(t.Context(), reader, request, remoteprotocol.Response{})
	if result.Failure == nil || result.Failure.Code != "identity_mismatch" {
		t.Fatalf("local task without remote binding = %+v; want identity mismatch", result.Failure)
	}
}
