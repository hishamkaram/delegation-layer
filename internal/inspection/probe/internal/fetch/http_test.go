package fetch

import (
	"net/http"
	"testing"
)

func TestProjectionHTTPClientDisablesAmbientProxyAndKeepAlive(t *testing.T) {
	client := newProjectionHTTPClient(nil)
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected production transport type %T", client.Transport)
	}
	if transport.Proxy != nil || !transport.DisableKeepAlives || transport.TLSClientConfig != nil || transport.TLSNextProto == nil || len(transport.TLSNextProto) != 0 {
		t.Fatalf("production transport is not bounded and verified: proxy=%t keepalives=%t tls=%t h2=%d", transport.Proxy != nil, transport.DisableKeepAlives, transport.TLSClientConfig != nil, len(transport.TLSNextProto))
	}
	client.CloseIdleConnections()
}
