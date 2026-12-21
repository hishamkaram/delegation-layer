package teamfixture

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
)

type Backend struct {
	Response  teamcommand.Response
	Requested []app.Arguments
	Inputs    []string
	Failure   error
}

func (b *Backend) Teams(_ context.Context, a app.Arguments, input io.Reader) (teamcommand.Response, error) {
	b.Requested = append(b.Requested, a)
	if input != nil {
		data, err := io.ReadAll(input)
		if err != nil {
			return teamcommand.Response{}, err
		}
		b.Inputs = append(b.Inputs, string(data))
	}
	return b.Response, b.Failure
}
