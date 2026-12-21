package policyfixture

import (
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

const Digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func Details() *effectivepolicy.PolicyDetails {
	return &effectivepolicy.PolicyDetails{
		ProfileRevision: "agy-baseline-v1",
		RuntimeSHA256:   Digest,
		Workspace:       "/workspace",
		WritableRoots:   []string{"/workspace/cache", "/workspace/tmp"},
		Sources: []effectivepolicy.PolicySourceDigest{
			{Path: "/config/agy.yaml", Kind: "directory:membership", Present: true, SHA256: Digest},
			{Path: "/config/agy.yaml", Kind: "file:settings", Present: true, SHA256: Digest},
			{Path: "/config/missing.yaml", Kind: "file:settings", Present: false},
		},
	}
}
