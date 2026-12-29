package startupfixture

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	t.Cleanup(cancel)
	return ctx
}

func NoAdmission(t *testing.T) ([]string, providercandidate.PrepareCandidate, pueue.Options) {
	t.Helper()
	var providerCalls, supervisorCalls atomic.Int64
	t.Cleanup(func() {
		if providerCalls.Load() != 0 || supervisorCalls.Load() != 0 {
			t.Errorf("startup probed providers or supervisor: provider=%d supervisor=%d", providerCalls.Load(), supervisorCalls.Load())
		}
	})
	return []string{"HOME=" + t.TempDir(), "PATH=" + t.TempDir()},
		func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			providerCalls.Add(1)
			return providercandidate.ProfileCandidate{}, errors.New("unexpected provider preparation during scheduler startup")
		},
		pueue.Options{Observer: func(queueprotocol.CommandEvent) { supervisorCalls.Add(1) }}
}

func RejectStore(t *testing.T, registry func() predicate.Registry) func() predicate.Registry {
	t.Helper()

	var storeCalls atomic.Int64
	observe := func() predicate.Registry {
		storeCalls.Add(1)
		return registry()
	}
	t.Cleanup(func() {
		if calls := storeCalls.Load(); calls != 0 {
			t.Errorf("custom runner rejection reached task-store initialization/open: calls=%d", calls)
		}
	})
	return observe
}

func RequireGuidance(t *testing.T, message string) {
	t.Helper()
	for _, guidance := range []string{"managed worker", "omit --runner", "matching colocated", "delegate/delegate-run"} {
		if !strings.Contains(message, guidance) {
			t.Errorf("scheduler custom runner error %q lacks recovery guidance %q", message, guidance)
		}
	}
}
