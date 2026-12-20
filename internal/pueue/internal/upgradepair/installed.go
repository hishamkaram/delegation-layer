package upgradepair

import (
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Missing(pair drainrecord.Pair) (bool, error) {
	missing := false
	for _, path := range []string{pair.ClientExecutable, pair.DaemonExecutable} {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			missing = true
			continue
		} else if err != nil {
			return false, err
		}
		canonical, err := installedpath.Canonical(path)
		if err != nil || canonical != path {
			return false, prooferr.Classify(protocol.ErrBinding, err)
		}
	}
	return missing, nil
}

func Validate(pair drainrecord.Pair) error {
	for _, selected := range []struct{ role, path string }{{"selected_client", pair.ClientExecutable}, {"selected_daemon", pair.DaemonExecutable}} {
		canonical, err := installedpath.CanonicalRole(selected.role, selected.path)
		if err != nil || canonical != selected.path {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
	}
	return nil
}

func Observe(pair drainrecord.Pair) (upgradediagnostic.PairState, error) {
	if pair == (drainrecord.Pair{}) {
		return upgradediagnostic.PairUnselected, nil
	}
	missing, err := Missing(pair)
	switch {
	case err != nil:
		return upgradediagnostic.PairUnknown, err
	case missing:
		return upgradediagnostic.PairMissingFromDisk, nil
	default:
		return upgradediagnostic.PairPresent, nil
	}
}
