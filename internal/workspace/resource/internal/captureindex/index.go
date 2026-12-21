package captureindex

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitbinding"
)

func IDs(candidates map[string]capturecontract.CaptureCandidate, receipts map[string]bool) []string {
	var ids []string
	for id := range candidates {
		ids = append(ids, id)
	}
	for id := range receipts {
		if _, present := candidates[id]; !present {
			ids = append(ids, id)
		}
	}
	return ids
}

func MatchSource(candidates map[string]capturecontract.CaptureCandidate, source gitrepocontract.Source) error {
	for _, candidate := range candidates {
		if err := gitbinding.MatchBase(candidate.BaseOID, candidate.ObjectFormat, source); err != nil {
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
	}
	return nil
}
