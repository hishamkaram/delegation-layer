package inventory

import (
	"fmt"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	providerpolicysource "github.com/hishamkaram/delegation-layer/internal/provider/policysource"
)

func readPolicySource(path string) (providerpolicysource.SourceBytes, error) {
	source, err := providerpolicysource.ReadPolicySource(path)
	if err != nil {
		return source, fmt.Errorf("%w: %w", agycontract.ErrUnsupportedProfile, err)
	}
	return source, nil
}
