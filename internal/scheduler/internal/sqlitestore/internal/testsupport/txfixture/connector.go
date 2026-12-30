package txfixture

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

var ErrInjected = errors.New("injected finalization fault")

type Fault uint8

const (
	faultNone Fault = iota
	// CommitBeforeReal returns an error without committing, leaving the
	// real transaction open.
	CommitBeforeReal
	// CommitAfterReal commits for real, then returns an error.
	CommitAfterReal
	// Rollback returns an error without rolling back.
	Rollback
)

// Connector wraps the real modernc connector. Its connections expose
// exactly the behavior-relevant optional interfaces of the real connection,
// so database/sql takes the production pool and transaction paths.
type Connector struct {
	Base driver.Connector
	// RolledBack, when set before use, receives after each real rollback. Its
	// buffer must hold every rollback the test can cause.
	RolledBack chan struct{}

	opens atomic.Int64
	mu    sync.Mutex
	fault Fault
}

func (c *Connector) Inject(fault Fault) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fault = fault
}

// take returns and clears the armed fault so it applies to one transaction.
func (c *Connector) take() Fault {
	c.mu.Lock()
	defer c.mu.Unlock()
	fault := c.fault
	c.fault = faultNone
	return fault
}

func (c *Connector) Opens() int64 { return c.opens.Load() }

func (c *Connector) Driver() driver.Driver { return c.Base.Driver() }

func (c *Connector) Connect(ctx context.Context) (driver.Conn, error) {
	real, err := c.Base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, err := wrapConn(real, c)
	if err != nil {
		return nil, errors.Join(err, real.Close())
	}
	c.opens.Add(1)
	return wrapped, nil
}

type faultConn struct {
	driver.Conn
	beginner  driver.ConnBeginTx
	preparer  driver.ConnPrepareContext
	execer    driver.ExecerContext
	queryer   driver.QueryerContext
	pinger    driver.Pinger
	resetter  driver.SessionResetter
	validator driver.Validator
	faults    *Connector
}

// wrapConn requires every optional interface the production path relies on,
// using checked assertions only.
func wrapConn(real driver.Conn, faults *Connector) (*faultConn, error) {
	beginner, beginOK := real.(driver.ConnBeginTx)
	preparer, prepareOK := real.(driver.ConnPrepareContext)
	execer, execOK := real.(driver.ExecerContext)
	queryer, queryOK := real.(driver.QueryerContext)
	pinger, pingOK := real.(driver.Pinger)
	resetter, resetOK := real.(driver.SessionResetter)
	validator, validOK := real.(driver.Validator)
	if !beginOK || !prepareOK || !execOK || !queryOK || !pingOK || !resetOK || !validOK {
		return nil, fmt.Errorf("driver connection %T lacks an expected optional interface", real)
	}
	return &faultConn{
		Conn: real, beginner: beginner, preparer: preparer, execer: execer, queryer: queryer,
		pinger: pinger, resetter: resetter, validator: validator, faults: faults,
	}, nil
}

func (c *faultConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.beginner.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &faultTx{real: tx, fault: c.faults.take(), rolledBack: c.faults.RolledBack}, nil
}

func (c *faultConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	return c.preparer.PrepareContext(ctx, query)
}

func (c *faultConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.execer.ExecContext(ctx, query, args)
}

func (c *faultConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.queryer.QueryContext(ctx, query, args)
}

func (c *faultConn) Ping(ctx context.Context) error { return c.pinger.Ping(ctx) }

func (c *faultConn) ResetSession(ctx context.Context) error { return c.resetter.ResetSession(ctx) }

func (c *faultConn) IsValid() bool { return c.validator.IsValid() }

type faultTx struct {
	real       driver.Tx
	fault      Fault
	rolledBack chan<- struct{}
}

func (t *faultTx) Commit() error {
	switch t.fault {
	case CommitBeforeReal:
		return ErrInjected
	case CommitAfterReal:
		return errors.Join(t.real.Commit(), ErrInjected)
	case faultNone, Rollback:
		return t.real.Commit()
	default:
		return t.real.Commit()
	}
}

func (t *faultTx) Rollback() error {
	switch t.fault {
	case Rollback:
		return ErrInjected
	case faultNone, CommitBeforeReal, CommitAfterReal:
		return t.rollback()
	default:
		return t.rollback()
	}
}

func (t *faultTx) rollback() error {
	err := t.real.Rollback()
	if t.rolledBack != nil {
		t.rolledBack <- struct{}{}
	}
	return err
}
