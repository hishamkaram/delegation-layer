package txfixture

import (
	"context"
	"database/sql/driver"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

// Gate holds one operation at the driver's transaction boundary,
// before BEGIN IMMEDIATE, so another Store can commit the competing write.
type Gate struct {
	armed   atomic.Bool
	entered chan struct{}
	proceed chan struct{}
}

func HoldBegin(base *Connector) (driver.Connector, *Gate) {
	gate := &Gate{entered: make(chan struct{}), proceed: make(chan struct{})}
	return &skipGateConnector{Connector: base, gate: gate}, gate
}

type skipGateConnector struct {
	*Connector
	gate *Gate
}

func (c *skipGateConnector) Connect(ctx context.Context) (driver.Conn, error) {
	real, err := c.Base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, err := wrapConn(real, c.Connector)
	if err != nil {
		return nil, errors.Join(err, real.Close())
	}
	return &skipGateConn{faultConn: wrapped, gate: c.gate}, nil
}

type skipGateConn struct {
	*faultConn
	gate *Gate
}

func (c *skipGateConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.gate.armed.CompareAndSwap(true, false) {
		close(c.gate.entered)
		select {
		case <-c.gate.proceed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.faultConn.BeginTx(ctx, opts)
}

// SkipBeforeBegin owns the pending RecordSkip goroutine and releases and joins
// it on every path. It returns only once the driver's BeginTx has been entered.
func SkipBeforeBegin(t *testing.T, parent context.Context, store interface {
	RecordSkip(context.Context, contract.Skip) error
}, gate *Gate, skip contract.Skip,
) func() error {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	release := sync.OnceFunc(func() { close(gate.proceed) })
	done := make(chan struct{})
	var result error
	gate.armed.Store(true)
	go func() {
		defer close(done)
		result = store.RecordSkip(ctx, skip)
	}()
	t.Cleanup(func() {
		cancel()
		release()
		<-done
	})
	select {
	case <-gate.entered:
	case <-done:
		t.Fatalf("skip ended before BeginTx: %v", result)
	case <-ctx.Done():
		t.Fatalf("waiting for skip BeginTx: %v", ctx.Err())
	}
	return func() error {
		release()
		<-done
		return result
	}
}
