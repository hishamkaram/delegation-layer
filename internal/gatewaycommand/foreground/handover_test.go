package foreground

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type reconnecting struct {
	fail     error
	closeErr error
	closed   bool
}

func (r *reconnecting) Serve(ctx context.Context) error {
	<-ctx.Done()
	// The SDK retains the preceding offline attempt on cancellation
	// during backoff. Configuration and cleanup faults are independent.
	return errors.Join(deviceclient.ErrTransport, ctx.Err(), r.fail)
}

func (r *reconnecting) Close() error {
	r.closed = true
	return r.closeErr
}

func TestPauseWhileReconnectingRequiresCleanRuntimeClose(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	root := filepath.Join(home, "state")
	change := activation.Change{
		Operation: "upgrade-v1:0123456789abcdef0123456789abcdef", Phase: activation.Preparing,
		Installation: activation.Installation{Bin: home, Channel: "shell"}, Roots: []string{root}, Target: home, Plan: []byte("{}"),
	}
	if err = activation.WithLease(t.Context(), func(l *activation.Lease) error {
		return l.Save(activation.State{Schema: 1, Change: &change})
	}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name           string
		fail, closeErr error
	}{
		{name: "offline"},
		{name: "configuration", fail: deviceclient.ErrConfiguration},
		{name: "close", closeErr: deviceclient.ErrPersistence},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			connector := &reconnecting{fail: test.fail, closeErr: test.closeErr}
			operation, runErr := run(ctx, root, filepath.Join(root, "gateway"), connector)
			if !connector.closed || operation != change.Operation {
				t.Fatalf("pending pause did not join runtime: %v", runErr)
			}
			if test.fail == nil && test.closeErr == nil {
				if runErr != nil {
					t.Fatalf("offline host would exit instead of awaiting selection: %v", runErr)
				}
				return
			}
			requireCauses(t, runErr, deviceclient.ErrTransport, test.fail, test.closeErr)
		})
	}
}

func requireCauses(t *testing.T, got error, causes ...error) {
	t.Helper()
	for _, cause := range causes {
		if cause != nil && !errors.Is(got, cause) {
			t.Fatalf("pause lost %v: %v", cause, got)
		}
	}
}
