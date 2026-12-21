package generationguard

import (
	"context"
)

// This component port supplies only publication within the fixture's owned root.
type Commit func(context.Context, string, func() error) error

func (g Commit) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	return g(ctx, root, commit)
}
