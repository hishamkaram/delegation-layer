// Package retired checks an active successor against its retired intent.
package retired

import (
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

func AfterResult(request, active guiupgrade.Request, result guiupgrade.Result) error {
	if result.ExitCode == 0 && !result.Pending {
		if active.SavedSource.Executable != request.Executable {
			return guiupgrade.ErrRecord
		}
		return nil
	}
	if active.RuntimePATH != request.RuntimePATH {
		return guiupgrade.ErrRecord
	}
	if allowed, err := guiupgrade.InitialRetainedCurrentTransition(request, active, result); allowed || err != nil {
		return err
	}
	expected := active
	if err := expected.RetainRetryIntent(request, result); err != nil {
		return err
	}
	if expected.ExpectedOperation != active.ExpectedOperation || expected.NoNewNativeOperation != active.NoNewNativeOperation {
		return guiupgrade.ErrRecord
	}
	return nil
}

func AfterNoStart(previous, active guiupgrade.Request) error {
	if active.RuntimePATH != previous.RuntimePATH {
		return guiupgrade.ErrRecord
	}
	expected := active
	if err := expected.RetainNoStartIntent(previous); err != nil {
		return err
	}
	if expected.ExpectedOperation != active.ExpectedOperation || expected.NoNewNativeOperation != active.NoNewNativeOperation {
		return guiupgrade.ErrRecord
	}
	return nil
}
