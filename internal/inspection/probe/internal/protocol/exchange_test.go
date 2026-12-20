package protocol

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
)

type testModelExchange struct {
	received int
	fail     bool
}

func (e *testModelExchange) Start() ([][]byte, error) {
	return [][]byte{[]byte(`{"method":"initialize"}`)}, nil
}

func (e *testModelExchange) Accept(line []byte) ([][]byte, bool, error) {
	e.received++
	if e.fail {
		return nil, false, errors.New("sensitive native details")
	}
	if string(line) == "ready" {
		return [][]byte{[]byte(`{"method":"model/list"}`)}, false, nil
	}
	return nil, string(line) == "models", nil
}

func TestModelExchangeOnlySendsMetadataRequests(t *testing.T) {
	var input bytes.Buffer
	exchange := &testModelExchange{}
	if err := Run(exchange, strings.NewReader("ready\nmodels\nignored\n"), &input); err != nil {
		t.Fatal(err)
	}
	if exchange.received != 2 || input.String() != "{\"method\":\"initialize\"}\n{\"method\":\"model/list\"}\n" {
		t.Fatalf("unexpected exchange: %d %q", exchange.received, input.String())
	}
}

func TestModelExchangeSanitizesProtocolFailure(t *testing.T) {
	err := Run(&testModelExchange{fail: true}, strings.NewReader("secret\n"), io.Discard)
	if !errors.Is(err, probefault.ErrNative) || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("unsafe error: %v", err)
	}
}
