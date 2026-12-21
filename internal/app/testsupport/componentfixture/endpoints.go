package componentfixture

import (
	"context"
	"errors"
	"net"
	"testing"
)

func (f *Owner) CloseEndpointForRefusal(t *testing.T, path string) {
	t.Helper()
	var endpoint *endpointOwner
	for _, candidate := range f.endpoints {
		if candidate.listener.Addr().String() == path {
			if endpoint != nil {
				t.Fatal("refused endpoint has multiple component-owned listeners")
			}
			endpoint = candidate
		}
	}
	if endpoint == nil {
		t.Fatal("refused endpoint has no component-owned listener")
	}
	listener, ok := endpoint.listener.(*net.UnixListener)
	if !ok {
		t.Fatalf("component endpoint listener type = %T, want *net.UnixListener", endpoint.listener)
	}
	// Keep path removal in the refusal transition. The owner's later cleanup
	// tolerates this closed listener and joins the same completed accept loop.
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	<-endpoint.done
}

func (owner *Owner) Retire(t *testing.T, ctx context.Context, path string) {
	t.Helper()
	for _, endpoint := range owner.endpoints {
		if endpoint.listener == nil || endpoint.listener.Addr().Network() != "unix" || endpoint.listener.Addr().String() != path {
			continue
		}
		closeErr := endpoint.listener.Close()
		var waitErr error
		select {
		case <-endpoint.done:
		case <-ctx.Done():
			waitErr = ctx.Err()
		}
		if err := errors.Join(closeErr, waitErr); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("active generation has no matching owned Unix listener")
}

func (owner *Owner) RetireAll(t *testing.T) {
	t.Helper()
	for _, endpoint := range owner.endpoints {
		if err := endpoint.listener.Close(); err != nil {
			t.Fatal(err)
		}
		<-endpoint.done
	}
}

func (f *Owner) ObserveEndpoint(t *testing.T, address string, after func()) {
	t.Helper()
	f.Listen(t, address)
	endpoint := f.endpoints[len(f.endpoints)-1]
	// Close this observation-only listener before the component verifies
	// daemon shutdown. The component's later close is explicitly idempotent.
	t.Cleanup(func() {
		if err := endpoint.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
		<-endpoint.done
		f.Cleanup(t)
		after()
	})
}
