package sqlitestore

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/schema"
)

// migrateV1 preserves the referenced schedules parent and reconstructs only
// skip_spans, which has no incoming foreign keys. Canonical DDL is the guard's
// authority; ALTER-generated spelling is not a compatible schema.
func (s *Store) migrateV1(ctx context.Context, tx *sql.Tx) error {
	if err := verifyObjectSet(ctx, tx, schema.Legacy()); err != nil {
		return err
	}
	var root string
	if err := tx.QueryRowContext(ctx, "SELECT root_id FROM scheduler_metadata WHERE singleton = 1").Scan(&root); err != nil {
		return classify(err)
	}
	if root != s.rootID {
		return errRootMismatch
	}
	if err := rebuildSkipSpans(ctx, tx); err != nil {
		return err
	}

	for _, object := range schema.Reliability() {
		if _, err := tx.ExecContext(ctx, object.SQL); err != nil {
			return classify(err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schema.Version)); err != nil {
		return classify(err)
	}
	return s.verifySchemaAndRoot(ctx, tx)
}

func rebuildSkipSpans(ctx context.Context, tx *sql.Tx) error {
	for _, query := range []string{
		"CREATE TEMP TABLE saved_skip_spans AS SELECT * FROM skip_spans",
		"DROP TRIGGER skip_spans_immutable", "DROP TRIGGER skip_spans_permanent", "DROP TABLE skip_spans",
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return classify(err)
		}
	}
	for _, object := range schema.Current() {
		if object.Name == "skip_spans" || object.Name == "skip_spans_immutable" || object.Name == "skip_spans_permanent" {
			if _, err := tx.ExecContext(ctx, object.SQL); err != nil {
				return classify(err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO skip_spans SELECT * FROM saved_skip_spans"); err != nil {
		return classify(err)
	}
	if _, err := tx.ExecContext(ctx, "DROP TABLE saved_skip_spans"); err != nil {
		return classify(err)
	}
	return nil
}
