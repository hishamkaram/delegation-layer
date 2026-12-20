package contextread

import (
	"context"

	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
)

type Reader interface {
	Manifest(context.Context, string) (infralaunch.Manifest, error)
	Chunk(context.Context, string) (infralaunch.Chunk, error)
}
