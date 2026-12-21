package clistate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/testsupport/testchild"

	"modernc.org/sqlite"
)

// CLI compatibility fixtures. The hermetic ordinary-CLI acceptance case runs
// this test binary in these modes. Each acquires the real owner lease,
// prepares one scheduler state, reports ready only once that authority is
// held, holds it until its stdin barrier closes or its deadline ends, and then
// releases everything it took.
const (
	Missing = "cli-fixture-missing"
	Corrupt = "cli-fixture-corrupt"
	Newer   = "cli-fixture-newer"
	Locked  = "cli-fixture-locked"
	// Deadline bounds a hold across one complete ordinary CLI round.
	Deadline = 120 * time.Second
	// UnsupportedVersion is a user_version this build never writes.
	UnsupportedVersion = 3
)

// CorruptData is deliberately not a SQLite database.
const CorruptData = "scheduler compatibility fixture: not a SQLite database\n"

func Handles(mode string) bool {
	switch mode {
	case Missing, Corrupt, Newer, Locked:
		return true
	default:
		return false
	}
}

func Hold(ctx context.Context, mode string, migrate func(context.Context) error, root string) error {
	switch mode {
	case Corrupt:
		if err := WritePrivateFile(sqlitestore.DatabasePath(root), []byte(CorruptData)); err != nil {
			return err
		}
	case Newer:
		if err := migrate(ctx); err != nil {
			return err
		}
		if err := MarkNewer(ctx, root); err != nil {
			return err
		}
	case Locked:
		if err := migrate(ctx); err != nil {
			return err
		}
		return holdExclusive(ctx, root)
	}
	return testchild.AwaitRelease(ctx, "ready")
}

func WritePrivateFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	return errors.Join(writeErr, file.Sync(), file.Close())
}

// RawConnection is one independent physical connection that fails at once,
// instead of waiting, when another connection holds a conflicting lock.
func RawConnection(ctx context.Context, root string) (*sql.DB, *sql.Conn, error) {
	location := url.URL{Scheme: "file", Path: filepath.ToSlash(sqlitestore.DatabasePath(root)), RawQuery: "mode=rw&_pragma=busy_timeout%280%29"}
	connector, err := sqlite.NewConnector(location.String())
	if err != nil {
		return nil, nil, err
	}
	db := sql.OpenDB(connector)
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, errors.Join(err, db.Close())
	}
	return db, conn, nil
}

func RawStatements(ctx context.Context, root string, statements ...string) error {
	db, conn, err := RawConnection(ctx, root)
	if err != nil {
		return err
	}
	for _, statement := range statements {
		if _, err = conn.ExecContext(ctx, statement); err != nil {
			break
		}
	}
	return errors.Join(err, conn.Close(), db.Close())
}

// holdExclusive holds a real SQLite EXCLUSIVE transaction in this process
// until the barrier closes, then rolls it back.
func holdExclusive(ctx context.Context, root string) error {
	db, conn, err := RawConnection(ctx, root)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "BEGIN EXCLUSIVE")
	if err == nil {
		err = testchild.AwaitRelease(ctx, "ready")
		// The rollback keeps the hold's values but not its cancellation,
		// because the hold may have ended at its deadline.
		_, rollbackErr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		err = errors.Join(err, rollbackErr)
	}
	return errors.Join(err, conn.Close(), db.Close())
}

func MarkNewer(ctx context.Context, root string) error {
	return RawStatements(ctx, root, fmt.Sprintf("PRAGMA user_version = %d", UnsupportedVersion))
}
