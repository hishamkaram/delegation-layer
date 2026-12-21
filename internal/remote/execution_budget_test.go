package remote

import (
	"context"
	"errors"
	"testing"

	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
)

func unlimitedReference(t *testing.T) (*Reference, protocol.Intent) {
	t.Helper()
	_, store := testReference(t)
	intent := remotetest.BriefIntent()
	intent.TaskID = "ffffffffffffffffffffffffffffffff"
	intent.Config.Budget = "unlimited"
	ref, err := OpenReference(t.Context(), store, intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := ref.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = ref.SaveIntent(t.Context(), intent, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	saved, err := ref.Intent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ref, saved
}

func TestUnlimitedRemoteRequiresCapabilityBeforeAdmission(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		for _, supported := range []bool{false, true} {
			t.Run(testBudgetCase(prepared, supported), func(t *testing.T) {
				checkUnlimitedRemoteAdmission(t, prepared, supported)
			})
		}
	}
}

func testBudgetCase(prepared, supported bool) string {
	name := "direct"
	if prepared {
		name = "prepared"
	}
	if supported {
		return name + "/supported"
	}
	return name + "/legacy"
}

func checkUnlimitedRemoteAdmission(t *testing.T, prepared, supported bool) {
	t.Helper()
	ref, intent := unlimitedReference(t)
	hello, admit := 0, 0
	coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		response := remotetest.ResponseFor(request)
		switch request.Operation {
		case protocol.Hello:
			hello++
			if supported {
				response.Capabilities = []string{connectorfeature.ExecutionBudgetFeature}
			}
		case protocol.Admit:
			admit++
			if request.Intent.Config.Budget != "unlimited" {
				t.Error("unlimited budget lost")
			}
		case protocol.Prepare, protocol.Reconcile, protocol.Status, protocol.Collect, protocol.Cancel, protocol.Events, protocol.Reply, protocol.Steer, protocol.StageBegin, protocol.StageChunk, protocol.StageCommit, protocol.Download, protocol.Usage, protocol.Retire:
			t.Fatalf("unexpected operation: %s", request.Operation)
		}
		return response, nil
	})}
	var err error
	if prepared {
		coordinator, err = coordinator.PrepareDispatch(t.Context(), ref)
	}
	if err == nil {
		_, err = coordinator.Dispatch(t.Context(), ref)
	}
	if supported {
		if err != nil || hello != 1 || admit != 1 {
			t.Fatalf("err=%v hello=%d admit=%d", err, hello, admit)
		}
	} else {
		if !errors.Is(err, peercheck.ErrCapabilityUnsupported) || admit != 0 {
			t.Fatalf("err=%v admit=%d", err, admit)
		}
		requireSilenceUnsent(t, ref, intent)
	}
}

func TestUnlimitedRemoteRecordedSendReconcilesWithoutCapability(t *testing.T) {
	ref, intent := unlimitedReference(t)
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ref.beginSend(t.Context(), digest); err != nil {
		t.Fatal(err)
	}
	coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		if request.Operation != protocol.Reconcile {
			t.Fatalf("unexpected operation: %s", request.Operation)
		}
		return remotetest.ResponseFor(request), nil
	})}
	if _, err := coordinator.Dispatch(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
}
