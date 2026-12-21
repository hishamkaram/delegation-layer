package absence

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

func Observe(pid int, start, host string, observe func(int) (bool, string, error)) (bool, error) {
	ref, err := processidentity.NewProcessRef(pid, start)
	if err != nil {
		return false, err
	}
	if err = incarnation.ValidateHost(ref.StartToken(), host); err != nil {
		return false, err
	}
	present, token, err := observe(pid)
	if err != nil || !present {
		return !present && err == nil, err
	}
	observed, err := processidentity.NewProcessRef(pid, token)
	if err != nil {
		return false, err
	}
	if err = incarnation.ValidateHost(observed.StartToken(), host); err != nil {
		return false, err
	}
	same, err := processidentity.SameProcess(observed, ref)
	return !same && err == nil, err
}
