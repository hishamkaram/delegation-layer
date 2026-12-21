package source

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/description"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

// ManifestSource borrows the caller's root. MarkFault, when supplied, wraps
// only individual source I/O or cancellation errors before joining them
// with a file validation error. It must preserve the original cause.
type ManifestSource struct {
	Root      *os.Root
	MarkFault func(error) error
}

func (s ManifestSource) BuildManifest(ctx context.Context, names []string) (manifest.Manifest, error) {
	result := manifest.Manifest{Entries: make([]manifest.Entry, 0, len(names))}
	if err := manifest.ValidateCount(len(names)); err != nil {
		return manifest.Manifest{}, err
	}
	for _, name := range names {
		entry, err := description.Describe(ctx, s.Root, name, manifest.MaxFileBytes, s.MarkFault)
		if err != nil {
			return manifest.Manifest{}, err
		}
		result.Entries = append(result.Entries, entry)
	}
	manifest.SortEntries(result.Entries)
	return result, manifest.ValidateManifest(result)
}
