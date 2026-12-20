package cacheview

import (
	"context"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func readRemoteCachedObservation(ctx context.Context, reference *remote.Reference) (*obscache.Record, error) {
	cached, err := reference.LastObservation(ctx)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cached, nil
}

// The dated cache is optional evidence. Its availability never gates an
// authoritative remote operation or changes a validated remote result.
func Refresh(ctx context.Context, reference *remote.Reference, prior *obscache.Record, diagnostics []string) (*obscache.Record, []string) {
	cached, err := readRemoteCachedObservation(ctx, reference)
	if err != nil {
		const diagnostic = "observation_cache_unavailable"
		if !slices.Contains(diagnostics, diagnostic) {
			diagnostics = append(diagnostics, diagnostic)
		}
		return prior, diagnostics
	}
	return cached, diagnostics
}
