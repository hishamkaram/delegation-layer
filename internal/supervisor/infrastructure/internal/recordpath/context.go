package recordpath

import (
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func ContextName(reference infralaunch.LaunchContextReference) (string, error) {
	if err := reference.Validate(); err != nil {
		return "", err
	}
	return "context-" + reference.SHA256[:32] + ".json", nil
}

func ContextChunkName(digest string) (string, error) {
	if taskdigest.ValidateSHA256(digest) != nil {
		return "", infraorigin.ErrIdentity
	}
	return "envchunk-" + digest[:32] + ".json", nil
}
