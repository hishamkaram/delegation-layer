package prepared

import (
	"crypto/sha256"
	"encoding/hex"
	"io"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// VerifyExecutionBrief proves that the exact execution descriptor holds the
// validated brief identity. It reads at most one byte beyond the validated
// length, enough to reject a grown brief without consuming the growth.
func VerifyExecutionBrief(r io.Reader, req *taskspec.TaskRecord) error {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, req.BriefLength+1))
	if err == nil && (n != req.BriefLength || hex.EncodeToString(h.Sum(nil)) != req.BriefSHA256) {
		err = taskfault.ErrIdentityMismatch
	}
	return err
}
