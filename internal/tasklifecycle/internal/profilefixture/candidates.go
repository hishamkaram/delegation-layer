package profilefixture

import (
	"errors"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type Candidates struct {
	Prepare providercandidate.PrepareCandidate
}

func (source Candidates) Current(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return source.Prepare(request, environment)
}

func (Candidates) ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error) {
	return providercandidate.ProfileCandidate{}, false, errors.New("unexpected historical profile preparation")
}
