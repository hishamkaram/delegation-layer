package pueue

import (
	"fmt"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func (c *Client) observePrivateProcess(pid int) (processid.Observation, error) {
	if pid <= 0 {
		return processid.Observation{}, fmt.Errorf("%w: private supervisor PID is invalid", protocol.ErrBinding)
	}
	if c != nil && c.options.processObserver != nil {
		observation, err := c.options.processObserver(pid)
		return processid.Validate(observation, err)
	}
	observation, err := processid.ObserveNative(pid)
	return processid.Validate(observation, err)
}

func (c *Client) inspectProcessIdentity(pid int) (processid.Identity, bool, error) {
	observation, err := c.observePrivateProcess(pid)
	if err != nil {
		return processid.Identity{}, false, err
	}
	if !observation.Present {
		return processid.Identity{PID: pid}, false, nil
	}
	return processid.Identity{PID: pid, StartToken: observation.StartToken}, true, nil
}

func (c *Client) privateDaemonProcessIdentity() (processid.Identity, bool, error) {
	pid, present, err := c.privateDaemonPID()
	if err != nil || !present {
		return processid.Identity{}, false, err
	}
	return c.inspectProcessIdentity(pid)
}

func (c *Client) privateProcessUnavailable(identity processid.Identity) (bool, error) {
	if identity.PID <= 0 {
		return false, fmt.Errorf("%w: private supervisor process identity is incomplete", protocol.ErrBinding)
	}
	// An empty token is created only after a native observation has already
	// proved the recorded PID absent. It lets the same locked transition remove
	// a refused state-rooted socket without consulting a reusable numeric PID.
	if identity.StartToken == "" {
		return true, nil
	}
	persisted, err := processidentity.NewProcessRef(identity.PID, identity.StartToken)
	if err != nil {
		return false, prooferr.Classify(protocol.ErrBinding, err)
	}
	if c == nil || c.options.processObserver == nil {
		present, observeErr := processwatch.ProcessPresent(persisted)
		return !present, observeErr
	}
	observation, err := c.observePrivateProcess(identity.PID)
	if err != nil || !observation.Present {
		return !observation.Present, err
	}
	observed, err := processidentity.NewProcessRef(identity.PID, observation.StartToken)
	if err != nil {
		return false, prooferr.Classify(protocol.ErrBinding, err)
	}
	same, err := processidentity.SameProcess(observed, persisted)
	return !same, err
}
