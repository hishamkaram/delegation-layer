package turnresult

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/resultread"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
)

const Token = "DELEGATE_RUNTIME_RESTART_CODEX_OK"

func Validate(result resultread.Range, expected taskpayload.PayloadDescriptor) error {
	if result.Descriptor != expected || result.Offset != 0 || !result.EOF || result.NextOffset != expected.Length || int64(len(result.Data)) != expected.Length || taskdigest.ComputeSHA256(result.Data) != expected.SHA256 {
		return errors.New("live Codex result descriptor or complete bytes did not validate")
	}
	if strings.TrimSuffix(string(result.Data), "\n") != Token {
		return errors.New("live Codex did not return the requested harmless token")
	}
	return nil
}
