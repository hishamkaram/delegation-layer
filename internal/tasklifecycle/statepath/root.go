package statepath

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func ResolveRoot(raw string) (string, error) {
	if raw == "" {
		var err error
		raw, err = config.ResolveDefaultRoot()
		if err != nil {
			return "", err
		}
	}
	return config.CanonicalizePath(raw)
}
