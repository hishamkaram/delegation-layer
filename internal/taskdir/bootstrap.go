package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfeatures"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/rootpath"
)

// InitializeConnectorStoreContext is create-only. It never adopts an existing
// directory or upgrades a concurrent initializer's winner, and starts no runtime.
// A failed publication retains its directory for explicit operator recovery.
func InitializeConnectorStoreContext(ctx context.Context, path string, registry predicate.Registry, workspace bool, devicePath ...bool) (_ *Store, resultErr error) {
	canonical, err := rootpath.Create(ctx, path)
	if err != nil {
		return nil, err
	}
	store, exists, err := openStoreForInitializationContext(ctx, canonical, registry)
	if err != nil {
		return nil, err
	}
	if exists {
		return store.finish(os.ErrExist)
	}
	if err = store.ProbeFilesystemSupportContext(ctx); err != nil {
		return store.finish(err)
	}
	return store.finish(store.publishInitialConnectorRoot(ctx, workspace, devicePath...))
}

func (s *Store) publishInitialConnectorRoot(ctx context.Context, workspace bool, devicePath ...bool) error {
	rootID, err := randomid.NewRootID()
	if err != nil {
		return err
	}
	record := rootrecord.RootRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if _, err = s.prepareConnectorFeaturesContext(ctx, &record); err != nil {
		return err
	}
	connectorfeatures.ActivateSelection(&record, workspace, devicePath)
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	committed, cleanupErr, writeErr := s.stageReaderContext(ctx, s.Root, "root.json", bytes.NewReader(data), nil)
	if err = errors.Join(cleanupErr, writeErr); err != nil {
		return err
	}
	if !committed {
		return fmt.Errorf("%w: root initialization not committed", prooferr.ErrUncertainDurability)
	}
	s.RootID = rootID
	if err = s.RequireConnectorEnabled(ctx); err != nil {
		return err
	}
	return nil
}
