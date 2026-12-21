package waitfixture

import (
	"context"
	"errors"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// Registry keeps actual Wait completions and the before-reap identity
// observations for all daemon starts in one isolated supervisor root.
type Registry struct {
	starts []start
}
type start struct {
	done  <-chan struct{}
	birth func() (processidentity.ProcessRef, bool, error)
}

func (owner *Registry) Record(done <-chan struct{}, birth func() (processidentity.ProcessRef, bool, error)) {
	owner.starts = append(owner.starts, start{done: done, birth: birth})
}
func (owner *Registry) Count() int                 { return len(owner.starts) }
func (owner *Registry) Done(i int) <-chan struct{} { return owner.starts[i].done }
func (owner *Registry) Birth(i int) func() (processidentity.ProcessRef, bool, error) {
	return owner.starts[i].birth
}

func (owner *Registry) Require(expected processidentity.ProcessRef, missing error) error {
	for _, started := range owner.starts {
		birth, ready, err := started.birth()
		if err != nil || !ready {
			return errors.Join(missing, err)
		}
		same, err := processidentity.SameProcess(birth, expected)
		if err != nil {
			return err
		}
		if same {
			select {
			case <-started.done:
				return missing
			default:
				return nil
			}
		}
	}
	return missing
}

// Observe reports the same exact Wait as Require. An upgrade can hold
// the first registration open to exercise the predecessor settlement gate.
func (owner *Registry) Observe(ctx context.Context, expected processidentity.ProcessRef, holdPredecessor bool) (bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	for index, started := range owner.starts {
		birth, ready, err := started.birth()
		if err != nil || !ready {
			return false, false, errors.Join(protocol.ErrUnknown, err)
		}
		same, err := processidentity.SameProcess(birth, expected)
		if err != nil {
			return false, false, err
		}
		if !same {
			continue
		}
		if index == 0 && holdPredecessor {
			return true, false, nil
		}
		select {
		case <-started.done:
			return true, true, nil
		default:
			return true, false, nil
		}
	}
	return false, false, nil
}
