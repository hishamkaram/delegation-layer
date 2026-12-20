package migration

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func (history History) Matches(binding supervisorref.SupervisorRef) bool {
	for _, entry := range history.Migrations {
		if LogicalMatches(entry.Legacy, binding) || LogicalMatches(entry.Successor, binding) {
			return true
		}
	}
	return false
}

func (history History) EdgeFound(ctx context.Context, wantPredecessor, wantSuccessor DaemonIdentity) (bool, error) {
	edgeFound := false
	for _, migration := range history.Migrations {
		if migration.sameGenerationUpgrade() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if migration.Legacy != wantPredecessor || migration.Successor != wantSuccessor {
			continue
		}
		if edgeFound {
			return false, protocol.ErrBinding
		}
		edgeFound = true
	}
	return edgeFound, nil
}

func (history History) Connected(ctx context.Context, saved, current supervisorref.SupervisorRef) (bool, error) {
	cursor := ForBinding(saved)
	for _, migration := range history.Migrations {
		if migration.sameGenerationUpgrade() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if LogicalMatches(migration.Legacy, supervisorref.SupervisorRef{ConfigPath: cursor.ConfigPath, ConfigDigest: cursor.ConfigDigest, ResolvedConfigSHA256: cursor.ResolvedConfigSHA256, Endpoint: cursor.Endpoint}) {
			cursor = migration.Successor
		}
	}
	// Logical identity connects predecessor edges, but the completed endpoint
	// must match the final history successor's complete daemon and logical
	// provenance. A same-logical successor with different launch provenance is
	// a different generation and cannot authorize recovery alias retirement.
	return cursor == ForBinding(current), ctx.Err()
}

func (history History) ContainsSuccessor(ctx context.Context, current supervisorref.SupervisorRef) (bool, error) {
	want := ForBinding(current)
	for _, migration := range history.Migrations {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if migration.Successor == want {
			return true, nil
		}
	}
	return false, ctx.Err()
}

func (record Record) sameGenerationUpgrade() bool {
	return record.UpgradeGeneration.OperationID != "" && record.Legacy == record.Successor
}
