package processid

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Identity struct {
	PID        int
	StartToken string
}

type Observation struct {
	Present    bool
	StartToken string
}

func Validate(observation Observation, err error) (Observation, error) {
	if err != nil {
		return Observation{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	if observation.Present && observation.StartToken == "" {
		return Observation{}, fmt.Errorf("%w: private supervisor process identity is incomplete", protocol.ErrBinding)
	}
	if !observation.Present {
		observation.StartToken = ""
	}
	return observation, nil
}
