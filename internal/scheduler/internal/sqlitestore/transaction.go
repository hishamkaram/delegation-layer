package sqlitestore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// txStep is one step of an operation transaction. It must close every Rows it
// opens before returning.
type txStep func(ctx context.Context, tx *sql.Tx) error

// transact runs exactly one operation: it reserves one connection, begins one
// immediate transaction, runs guard then body, and owns the finalization.
// Only this call's own successful Commit or explicit Rollback, with the
// operation context still live, proves the physical connection is clean;
// any other outcome retires that connection so a possibly open transaction
// or held lock never returns to the pool.
func (s *Store) transact(ctx context.Context, guard, body txStep) (resultErr error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return classify(err)
	}
	var tx *sql.Tx
	ended, clean := false, false
	defer func() {
		if tx != nil && !ended {
			resultErr = errors.Join(resultErr, tx.Rollback())
		}
		resultErr = errors.Join(resultErr, releaseConnection(conn, clean && ctx.Err() == nil))
	}()
	tx, err = conn.BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	stepErr := guard(ctx, tx)
	if stepErr == nil {
		stepErr = body(ctx, tx)
	}
	if stepErr != nil {
		stepErr = stepFailure(ctx, stepErr)
		ended = true
		rollbackErr := tx.Rollback()
		clean = rollbackErr == nil
		if ctx.Err() != nil && alreadyRolledBack(rollbackErr) {
			// database/sql or SQLite already rolled back for the done context;
			// the connection is still retired because clean is false.
			rollbackErr = nil
		}
		return errors.Join(stepErr, classify(rollbackErr))
	}
	ended = true
	if commitErr := tx.Commit(); commitErr != nil {
		return commitFailure(ctx, commitErr)
	}
	clean = true
	return nil
}

// stepFailure reports a step that only its ended context stopped as that
// context's error. The transaction is rolled back, so nothing was stored.
func stepFailure(ctx context.Context, err error) error {
	if endedByContext(ctx, err, func(cause error) bool { return errors.Is(cause, sql.ErrTxDone) || interrupted(cause) }) {
		return ctx.Err()
	}
	return err
}

// commitFailure separates a commit that was never sent from one whose outcome
// is unknown. database/sql refuses to send COMMIT once the operation context
// has ended, so nothing was stored and that is only a cancellation. The driver
// commits outside the operation context, so every error of its own is unknown.
func commitFailure(ctx context.Context, err error) error {
	if endedByContext(ctx, err, func(cause error) bool { return errors.Is(cause, sql.ErrTxDone) }) {
		return ctx.Err()
	}
	return fmt.Errorf("%w: %w", errCommitOutcomeUnknown, classify(err))
}

// endedByContext reports whether every cause of err is the operation context's
// own error or a consequence of its end. ErrTxDone is one: transact alone ends
// its transaction, so only database/sql's rollback for that context can precede
// it. Any other cause keeps the whole error.
func endedByContext(ctx context.Context, err error, consequence func(error) bool) bool {
	ctxErr := ctx.Err()
	return ctxErr != nil && prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.ExactCause(cause, ctxErr) || consequence(cause)
	})
}

// releaseConnection returns a clean connection to the pool or retires it.
func releaseConnection(conn *sql.Conn, clean bool) error {
	if clean {
		return conn.Close()
	}
	// database/sql exposes the driver connection to Raw only as any. The
	// callback never reads it; returning ErrBadConn makes database/sql close
	// that physical connection instead of pooling it.
	rawErr := conn.Raw(func(any) error { return driver.ErrBadConn })
	closeErr := conn.Close()
	var faults []error
	if !errors.Is(rawErr, driver.ErrBadConn) {
		faults = append(faults, fmt.Errorf("retiring scheduler connection: %w", rawErr))
	}
	if closeErr != nil && !errors.Is(closeErr, sql.ErrConnDone) {
		faults = append(faults, fmt.Errorf("closing retired scheduler connection: %w", closeErr))
	}
	return errors.Join(faults...)
}
