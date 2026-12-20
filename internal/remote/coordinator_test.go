package remote

import (
	"context"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func TestCorruptObservationCacheDoesNotBlockAuthoritativeOperations(t *testing.T) {
	for _, operation := range []protocol.Operation{protocol.Admit, protocol.Reconcile, protocol.Status, protocol.Cancel} {
		t.Run(string(operation), func(t *testing.T) {
			reference, _ := testReference(t)
			const corrupt = "observation-00000000000000000001.json"
			if _, err := reference.records.PutContext(t.Context(), corrupt, struct {
				Unknown bool `json:"unknown"`
			}{true}); err != nil {
				t.Fatal(err)
			}
			calls := 0
			coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
				calls++
				response := remotetest.ResponseFor(request)
				response.TaskRecord = "created"
				return response, nil
			})}
			for range 3 {
				response, err := runCacheFaultOperation(t.Context(), coordinator, reference, operation)
				assertCacheFaultPreservesRemoteResult(t, response, err)
			}
			if calls != 3 {
				t.Fatalf("authoritative exchange calls=%d", calls)
			}
			assertCorruptCachePreservesAuthority(t, reference, operation, corrupt)
		})
	}
}

func assertCacheFaultPreservesRemoteResult(t *testing.T, response protocol.Response, err error) {
	t.Helper()
	if err != nil || response.TaskRecord != "created" || !response.Existing {
		t.Fatalf("cache fault replaced destination result: %+v %v", response, err)
	}
	if len(response.Diagnostics) != 1 || response.Diagnostics[0] != "observation_cache_write_failed" {
		t.Fatalf("cache failure hidden: %v", response.Diagnostics)
	}
}

func assertCorruptCachePreservesAuthority(t *testing.T, reference *Reference, operation protocol.Operation, corrupt string) {
	t.Helper()
	names := observationCacheNames(t, reference)
	if len(names) != 1 || names[0] != corrupt {
		t.Fatalf("cache grew or corrupt evidence was deleted: %v", names)
	}
	if operation == protocol.Admit || operation == protocol.Reconcile {
		if _, err := recordedAcceptance(t, reference); err != nil {
			t.Fatalf("verified admission was not retained: %v", err)
		}
	}
}

func runCacheFaultOperation(ctx context.Context, coordinator Coordinator, reference *Reference, operation protocol.Operation) (protocol.Response, error) {
	if operation == protocol.Admit {
		return coordinator.Dispatch(ctx, reference)
	}
	if operation == protocol.Reconcile {
		return coordinator.Reconcile(ctx, reference)
	}
	if operation == protocol.Status {
		return coordinator.Observe(ctx, reference, operation, 0, 0)
	}
	return coordinator.Control(ctx, reference, operation, protocol.Control{ID: strings.Repeat("d", 32)})
}
