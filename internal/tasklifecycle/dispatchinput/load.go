package dispatchinput

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

// Content retains the validated input used for this admission. A file-backed
// repair must reopen the path and compare its digest against the request.
type Content struct {
	data   []byte
	inline bool
}

// Bytes borrows the request snapshot for the current admission.
func (c Content) Bytes() []byte { return c.data }

func (c Content) Inline() []byte {
	if !c.inline {
		return nil
	}
	return c.data
}

func Load(a dispatchrequest.DispatchRequest) (root, cwd string, brief Content, err error) {
	if _, err = policy.ResolveExecutionBudget("", a.Config.Budget, a.BudgetIntent); err != nil {
		return "", "", Content{}, err
	}
	return LoadContent(a)
}

// Existing-only reconciliation reads content before recovering the saved
// request's budget. Fresh dispatch must use Load instead.
func LoadContent(a dispatchrequest.DispatchRequest) (root, cwd string, brief Content, err error) {
	root, err = statepath.ResolveRoot(a.Root)
	if err != nil {
		return "", "", Content{}, err
	}
	if a.WorkspaceID == "" {
		_, cwd, err = config.ValidateDirectories(root, a.Cwd)
		if err != nil {
			return "", "", Content{}, err
		}
	} else {
		cwd = a.Cwd
	}
	briefPath := a.BriefPath
	if a.BriefBytes == nil {
		var pathErr error
		briefPath, pathErr = filepath.Abs(briefPath)
		if pathErr != nil {
			return "", "", Content{}, pathErr
		}
	}
	brief.data, err = briefinput.ReadBriefInput(briefPath, a.BriefBytes)
	brief.inline = a.BriefBytes != nil
	return root, cwd, brief, err
}
