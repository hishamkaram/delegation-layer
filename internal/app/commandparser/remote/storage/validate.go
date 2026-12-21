package storage

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Validate(a commandinput.Values, scopeSet bool) error {
	if a.RemoteAction != "retire" && a.RemoteAction != "usage" && (a.RemoteApply || a.RemoteDryRun || scopeSet) {
		return errors.New("storage options require remote usage or retire")
	}
	if a.RemoteApply && a.RemoteDryRun {
		return errors.New("apply conflicts with dry-run")
	}
	if a.RemoteScope != "both" && a.RemoteScope != "origin" && a.RemoteScope != "destination" {
		return errors.New("scope must be origin, destination or both")
	}
	if a.RemoteAction == "usage" && (a.RemoteApply || a.RemoteDryRun) {
		return errors.New("usage is read-only")
	}
	return nil
}
