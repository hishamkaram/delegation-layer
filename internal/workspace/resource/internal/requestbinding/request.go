package requestbinding

import (
	"bytes"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
)

const Name = "request.json"

func Validate(request registrationcontract.ResourceRequest, rootID string) error {
	if request.SchemaVersion != task.SchemaVersion || request.RootID != rootID || request.BudgetNanos <= 0 {
		return taskfault.ErrIdentityMismatch
	}
	if err := errors.Join(recordid.ValidateRootID(rootID), recordid.ValidateTaskID(request.WorkspaceID), recordid.ValidateTaskID(request.TaskID), taskdigest.ValidateSHA256(request.RequestSHA256)); err != nil {
		return err
	}
	for _, path := range []string{request.SourceCwd, request.Container} {
		if err := locationcontract.ValidateAbsoluteCleanPath(path); err != nil {
			return err
		}
	}
	if request.BaseRef != "" {
		if err := gitrepocontract.ValidateRevision(request.BaseRef); err != nil {
			return taskfault.ErrIdentityMismatch
		}
	}
	return nil
}

func Match(request registrationcontract.ResourceRequest, id string) error {
	if request.WorkspaceID != id {
		return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
	}
	return nil
}

func ValidateEncoding(request registrationcontract.ResourceRequest, data []byte) error {
	canonical, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, canonical) {
		return task.ErrEvidenceFault
	}
	return nil
}
