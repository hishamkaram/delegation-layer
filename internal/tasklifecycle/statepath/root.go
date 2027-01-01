package statepath

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

// ResolveRoot returns the canonical path of the selected state root, which may
// not exist yet. A path that cannot be followed is refused as the store refuses it.
func ResolveRoot(raw string) (string, error) {
	if raw == "" {
		var err error
		raw, err = config.ResolveDefaultRoot()
		if err != nil {
			return "", err
		}
	}
	root, err := config.CanonicalizePath(raw)
	if err != nil {
		return "", rootrefusal.Directory(err)
	}
	return root, nil
}
